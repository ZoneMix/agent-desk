package server

import (
	"net/http"

	"agentdesk/internal/memory"
	"agentdesk/internal/projects"
)

// SettingsView is what the Project settings dialog shows.
type SettingsView struct {
	ID                  string `json:"id"`
	Name                string `json:"name"`
	Dir                 string `json:"dir"`
	Brief               string `json:"brief"`
	BriefMax            int    `json:"briefMax"`
	Instructions        string `json:"instructions"`
	InstructionsMax     int    `json:"instructionsMax"`
	NameMax             int    `json:"nameMax"`
	OrchestratorModel   string `json:"orchestratorModel"`
	OrchestratorEffort  string `json:"orchestratorEffort"`
	ThreadModel         string `json:"threadModel"`
	ThreadEffort        string `json:"threadEffort"`
	OrchestratorRunning bool   `json:"orchestratorRunning"`
	Icon                string `json:"icon"`
}

// MemoryView is a project folder's auto memory as the dialog lists it.
type MemoryView struct {
	memory.Listing
	Dir     string `json:"dir"`
	Enabled bool   `json:"enabled"`
	NoteMax int    `json:"noteMax"`
	FileMax int    `json:"fileMax"`
}

// projectCopy is a copy of a project, and whether its orchestrator runs.
func (e *Engine) projectCopy(id string) (projects.Project, bool, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	p := e.projectLocked(id)
	if p == nil {
		return projects.Project{}, false, false
	}
	return *p, true, e.agentForRef(p.Orchestrator) != nil
}

var errNoProject = fail(http.StatusNotFound, "no such project")

func (e *Engine) settingsView(id string) (SettingsView, error) {
	p, found, running := e.projectCopy(id)
	if !found {
		return SettingsView{}, errNoProject
	}
	return SettingsView{
		ID: p.ID, Name: p.Name, Dir: p.Dir,
		Brief: projects.Brief(&p), BriefMax: projects.MaxBriefChars,
		Instructions: projects.Instructions(&p), InstructionsMax: projects.MaxInstructionsChars, NameMax: projects.MaxNameChars,
		OrchestratorModel: p.OrchestratorModel, OrchestratorEffort: p.OrchestratorEffort,
		ThreadModel: p.ThreadModel, ThreadEffort: p.ThreadEffort, OrchestratorRunning: running, Icon: p.Icon,
	}, nil
}

// UpdateSettings checks a patch, saves the brief and instructions files,
// then the project's own fields, and returns what changed. Agents started
// from now on use the new settings.
func (e *Engine) UpdateSettings(id string, c projects.Patch) ([]string, error) {
	if err := c.Check(); err != nil {
		return nil, fail(http.StatusBadRequest, err.Error())
	}
	if _, found, _ := e.projectCopy(id); !found {
		return nil, errNoProject
	}
	var changed []string
	if c.Brief != nil {
		if err := e.SetBrief(id, *c.Brief); err != nil {
			return changed, err
		}
		changed = append(changed, "brief")
	}
	if c.Instructions != nil {
		if err := projects.SaveInstructions(id, *c.Instructions); err != nil {
			return changed, err
		}
		changed = append(changed, "instructions")
	}
	e.mu.Lock()
	p := e.projectLocked(id)
	if p == nil {
		e.mu.Unlock()
		return changed, errNoProject
	}
	next, fields := c.Apply(*p)
	*p = next
	if len(fields) > 0 {
		e.saveProjectsLocked()
	}
	e.mu.Unlock()
	e.Poke()
	return append(changed, fields...), nil
}

// memoryDir is where a project's folder keeps Claude Code's auto memory.
func (e *Engine) memoryDir(id string) (memory.Location, error) {
	p, found, _ := e.projectCopy(id)
	if !found {
		return memory.Location{}, errNoProject
	}
	loc, err := memory.Locate(p.Dir)
	if err != nil {
		return loc, fail(http.StatusConflict, err.Error())
	}
	return loc, nil
}

func (e *Engine) memoryView(id string) (MemoryView, error) {
	loc, err := e.memoryDir(id)
	if err != nil {
		return MemoryView{}, err
	}
	list, err := memory.List(loc.Dir)
	if err != nil {
		return MemoryView{}, memoryErr(err)
	}
	return MemoryView{Listing: list, Dir: loc.Dir, Enabled: loc.Enabled, NoteMax: memory.MaxNoteChars, FileMax: memory.MaxFileBytes}, nil
}
