package server

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"agentdesk/internal/agents"
	"agentdesk/internal/projects"
	"agentdesk/internal/transcript"
)

const (
	startGrace  = 90 * time.Second
	windowChars = 24
	maxEvents   = 200
)

// ThreadEvent tells an orchestrator that a thread finished or needs the user.
type ThreadEvent struct {
	Seq     int    `json:"seq"`
	Project string `json:"project"`
	Thread  string `json:"thread"`
	Title   string `json:"title"`
	State   string `json:"state"`
	Summary string `json:"summary"`
}

type ThreadView struct {
	ID           string   `json:"id"`
	Title        string   `json:"title"`
	Agent        string   `json:"agent"`
	Model        string   `json:"model"`
	Effort       string   `json:"effort"`
	Parent       string   `json:"parent"`
	After        []string `json:"after"`
	Key          string   `json:"key"`
	State        string   `json:"state"`
	Summary      string   `json:"summary"`
	Prompt       string   `json:"prompt"`
	CreatedAt    string   `json:"createdAt"`
	LastActivity string   `json:"lastActivity"`
	Unblocks     int      `json:"unblocks"`
	DepsDone     int      `json:"depsDone"`
	DepsTotal    int      `json:"depsTotal"`
	Failed       string   `json:"failed,omitempty"`
	Bypass       bool     `json:"bypass"`
	Closed       bool     `json:"closed,omitempty"` // resolved and its agent closed; Key reads its transcript
	// Subagents and background tasks running now.
	Helpers int `json:"helpers,omitempty"`
	Tasks   int `json:"tasks,omitempty"`
}

type ProjectView struct {
	ID           string       `json:"id"`
	Name         string       `json:"name"`
	Dir          string       `json:"dir"`
	Orchestrator string       `json:"orchestrator"`
	OrchState    string       `json:"orchestratorState"`
	OrchError    string       `json:"orchestratorError,omitempty"`
	OrchTrustDir string       `json:"orchestratorTrustDir,omitempty"`
	Icon         string       `json:"icon,omitempty"` // its chosen icon; empty is a folder
	Threads      []ThreadView `json:"threads"`
	Helpers      int          `json:"helpers,omitempty"` // running across the orchestrator and its threads
	Tasks        int          `json:"tasks,omitempty"`
}

func (e *Engine) loadProjects() {
	list, err := projects.Load()
	if err != nil {
		e.agentErr = err.Error()
		return
	}
	e.projects = list
}

func (e *Engine) saveProjectsLocked() {
	if err := projects.Save(e.projects); err != nil {
		e.agentErr = "Saving projects: " + err.Error()
	}
}

func (e *Engine) projectLocked(id string) *projects.Project {
	for _, p := range e.projects {
		if p.ID == id {
			return p
		}
	}
	return nil
}

// agentForRef finds the running agent behind a project member.
func (e *Engine) agentForRef(r projects.Ref) *agents.Agent {
	for i := range e.agents {
		a := &e.agents[i]
		if (r.BlockID != "" && a.BlockID == r.BlockID) || (r.AgentSessionID != "" && a.AgentSessionID == r.AgentSessionID) {
			return a
		}
	}
	return nil
}

func insideHome(dir string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", errors.New("your home folder is unknown: " + err.Error())
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil || !(real == home || strings.HasPrefix(real, home+"/")) {
		return "", errors.New("choose a folder inside your home folder")
	}
	if st, err := os.Stat(real); err != nil || !st.IsDir() {
		return "", errors.New("not a folder: " + dir)
	}
	return real, nil
}

// CreateProject records a project and starts its orchestrator.
// With start false the project is added dormant: its orchestrator starts the
// first time someone presses Start, so importing many projects launches nothing.
func (e *Engine) CreateProject(name, dir string, start bool) (*projects.Project, error) {
	real, err := insideHome(dir)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(name) == "" {
		name = filepath.Base(real)
	}
	p := &projects.Project{ID: projects.NewID(), Name: strings.TrimSpace(name), Dir: real, MaxThreads: projects.DefaultMaxThreads, CreatedAt: time.Now().UTC()}
	e.mu.Lock()
	e.projects = append(e.projects, p)
	e.saveProjectsLocked()
	e.mu.Unlock()
	if !start {
		e.Poke()
		return p, nil
	}
	return p, e.StartOrchestrator(p.ID)
}

// StartOrchestrator starts (or resumes) a project's orchestrator unless it
// is already running or starting.
func (e *Engine) StartOrchestrator(id string) error {
	e.mu.Lock()
	p := e.projectLocked(id)
	if p == nil {
		e.mu.Unlock()
		return errors.New("no such project")
	}
	if e.agentForRef(p.Orchestrator) != nil || e.startingOrch[id] || e.orchLaunches[id].active() {
		e.mu.Unlock()
		return nil
	}
	pending := "" // the pane of a start this engine does not know about
	if e.orchLaunches[id] == nil {
		pending = p.Orchestrator.BlockID
	}
	e.startingOrch[id] = true
	delete(e.orchLaunches, id)
	argv := orchestratorArgv(p)
	if p.Orchestrator.AgentSessionID != "" {
		if hasSavedTranscript("claude", p.Dir, p.Orchestrator.AgentSessionID) {
			argv = append(argv, "--resume", p.Orchestrator.AgentSessionID)
		} else {
			p.Orchestrator.AgentSessionID = ""
			e.saveProjectsLocked()
		}
	}
	name, dir := p.Session(), p.Dir
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		delete(e.startingOrch, id)
		e.mu.Unlock()
	}()
	var err error
	sid, block := e.openBlockSession(name, pending), pending
	if sid == "" {
		sid, block, err = agents.LaunchBlock(name, "orchestrator", dir, argv)
	}
	if err != nil {
		e.mu.Lock()
		e.orchLaunches[id] = &orchLaunch{done: true, err: err.Error()}
		e.mu.Unlock()
		e.publish()
		return err
	}
	e.mu.Lock()
	if cur := e.projectLocked(id); cur != nil {
		cur.Orchestrator.BlockID = block
		e.orchLaunches[id] = &orchLaunch{blockID: block, sessionID: sid, dir: dir, startedAt: time.Now()}
		e.saveProjectsLocked()
	}
	e.mu.Unlock()
	e.publish()
	e.Poke()
	if sid != "" {
		e.spawn(func() { e.watchOrchLaunch(id, sid, block, dir) })
	}
	return nil
}

// CreateThread records a thread; it starts when its dependencies are done
// and the project has room.
func (e *Engine) CreateThread(projectID string, t *projects.Thread) (*projects.Thread, error) {
	if err := projects.Validate(t); err != nil {
		return nil, err
	}
	e.mu.Lock()
	p := e.projectLocked(projectID)
	if p == nil {
		e.mu.Unlock()
		return nil, errors.New("no such project")
	}
	for _, dep := range append(append([]string{}, t.After...), t.Parent) {
		if dep != "" && p.Thread(dep) == nil {
			e.mu.Unlock()
			return nil, errors.New("unknown thread " + dep)
		}
	}
	t.ID, t.CreatedAt = projects.NewID(), time.Now().UTC()
	p.Threads = append(p.Threads, t)
	e.saveProjectsLocked()
	e.mu.Unlock()
	e.schedule()
	return t, nil
}

func (e *Engine) threadStateLocked(p *projects.Project, t *projects.Thread) string {
	switch {
	case t.Resolved:
		return "resolved"
	case t.Failed != "":
		return "failed"
	case t.StartedAt.IsZero():
		return "waiting"
	}
	a := e.agentForRef(t.Ref)
	if a == nil {
		if time.Since(t.StartedAt) < startGrace {
			return "starting"
		}
		return "stopped"
	}
	key := "agent:" + a.BlockID
	if e.prompts[key] != nil {
		return "blocked"
	}
	st := effectiveState(*a, e.scripts[key])
	if !t.Delivered || (!t.Ran && !ranStates[st]) {
		return "starting"
	}
	return st
}

// ranStates show an agent has picked up its task.
var ranStates = map[string]bool{"working": true, "blocked": true, "done": true}

func (e *Engine) depsDoneLocked(p *projects.Project, t *projects.Thread) (done, total int) {
	for _, id := range t.After {
		total++
		if d := p.Thread(id); d != nil {
			if s := e.threadStateLocked(p, d); s == "resolved" || s == "done" || s == "idle" {
				done++
			}
		}
	}
	return done, total
}

func (e *Engine) activeLocked(p *projects.Project) int {
	n := 0
	for _, t := range p.Threads {
		switch e.threadStateLocked(p, t) {
		case "starting", "working", "blocked":
			n++
		}
	}
	return n
}

// threadLaunch is an immutable snapshot of everything needed to launch a
// thread off e.mu, avoiding unlocked reads of mutable Project/Thread structs.
type threadLaunch struct {
	projectID, threadID, session, window, dir string
	argv                                      []string
}

// schedule starts waiting threads that can start, and delivers each started
// thread's task once its agent is at its prompt.
func (e *Engine) schedule() {
	var starts []threadLaunch
	var deliveries []func()
	changed := false
	e.mu.Lock()
	for _, p := range e.projects {
		room := p.MaxThreads - e.activeLocked(p)
		for _, t := range p.Threads {
			a := e.agentForRef(t.Ref)
			if a != nil && a.AgentSessionID != "" && (t.Ref.AgentSessionID == "" || (t.Ref.BlockID == a.BlockID && t.Ref.AgentSessionID != a.AgentSessionID)) {
				t.Ref.AgentSessionID, changed = a.AgentSessionID, true
			}
			if a != nil && t.Delivered && !t.Ran && ranStates[effectiveState(*a, e.scripts["agent:"+a.BlockID])] {
				t.Ran, changed = true, true
			}
			if t.StartedAt.IsZero() && !t.Resolved && t.Failed == "" && room > 0 {
				if done, total := e.depsDoneLocked(p, t); done == total {
					t.StartedAt, changed = time.Now().UTC(), true
					starts = append(starts, threadLaunch{
						projectID: p.ID, threadID: t.ID, session: p.Session(),
						window: threadWindow(t), dir: t.WorkDir(p), argv: threadArgv(p, t),
					})
					room--
				}
				continue
			}
			if a != nil && !t.Delivered && a.Sendable() {
				t.Delivered, changed = true, true
				agent, prompt, pid, tid := *a, t.Prompt, p.ID, t.ID
				deliveries = append(deliveries, func() {
					if err := agents.Send(agent, prompt); err != nil {
						e.mu.Lock()
						if proj := e.projectLocked(pid); proj != nil {
							if th := proj.Thread(tid); th != nil {
								th.Failed = "could not deliver the task: " + err.Error()
								e.saveProjectsLocked()
							}
						}
						e.mu.Unlock()
					}
				})
			}
		}
		if a := e.agentForRef(p.Orchestrator); a != nil {
			delete(e.orchLaunches, p.ID)
			if a.AgentSessionID != "" && (p.Orchestrator.AgentSessionID == "" || (p.Orchestrator.BlockID == a.BlockID && p.Orchestrator.AgentSessionID != a.AgentSessionID)) {
				p.Orchestrator.AgentSessionID, changed = a.AgentSessionID, true
			}
		}
	}
	if changed {
		e.saveProjectsLocked()
	}
	toStop := e.closeResolvedLocked()
	e.mu.Unlock()
	if len(toStop) > 0 {
		e.spawn(func() { e.stopResolved(toStop) })
	}
	for _, l := range starts {
		l := l
		e.spawn(func() { e.startThread(l) })
	}
	for _, d := range deliveries {
		d := d
		e.spawn(d)
	}
}

// todoTools lets an agent update its own requests (adesk todo) without asking.
const todoTools = "Bash(adesk todo:*)"

func threadArgv(p *projects.Project, t *projects.Thread) []string {
	if t.Adopted {
		// A chat moved into the project resumes as the plain CLI it was.
		return []string{t.Agent}
	}
	if t.Agent == "grok" {
		// Not -m or --reasoning-effort: Grok saves those as the person's defaults.
		return append(agents.GrokOverlay(t.Model, t.Effort), "grok", "--rules", projects.ThreadPrompt(p, t))
	}
	model, effort := claudeThreadChoices(p, t)
	// adesk todo touches only the thread's own requests; without asking, the
	// keep-working check never leaves a thread waiting at a permission prompt.
	argv := append([]string{"claude", "-n", projects.ThreadName(p, t), "--append-system-prompt", projects.ThreadPrompt(p, t), "--allowedTools", todoTools}, claudeChoiceFlags(model, effort)...)
	if t.Bypass {
		argv = append(argv, bypassFlags...)
	}
	return argv
}

// claudeThreadChoices is a Claude thread's model and effort: its own, else
// the project's defaults.
func claudeThreadChoices(p *projects.Project, t *projects.Thread) (model, effort string) {
	model, effort = t.Model, t.Effort
	if model == "" {
		model = p.ThreadModel
	}
	if effort == "" {
		effort = p.ThreadEffort
	}
	return model, effort
}

// claudeChoiceFlags are Claude Code's model and effort flags. Values are
// checked again here: projects.json can be edited by hand, and only known
// ids ever become flags. None means Claude Code's own default.
func claudeChoiceFlags(model, effort string) []string {
	var out []string
	if projects.ClaudeModels[model] {
		out = append(out, "--model", model)
	}
	if projects.Efforts[effort] {
		out = append(out, "--effort", effort)
	}
	return out
}

// orchestratorArgv starts a project's orchestrator; only adesk runs without asking.
func orchestratorArgv(p *projects.Project) []string {
	argv := []string{"claude", "-n", projects.OrchestratorName(p), "--append-system-prompt", projects.OrchestratorPrompt(p), "--allowedTools", "Bash(adesk:*)"}
	argv = append(argv, claudeChoiceFlags(p.OrchestratorModel, p.OrchestratorEffort)...)
	if p.OrchestratorBypass {
		argv = append(argv, bypassFlags...)
	}
	return argv
}

func (e *Engine) startThread(l threadLaunch) {
	block, err := agents.Launch(l.session, l.window, l.dir, l.argv)
	e.mu.Lock()
	if p := e.projectLocked(l.projectID); p != nil {
		if t := p.Thread(l.threadID); t != nil {
			if err != nil {
				t.Failed = "could not start: " + err.Error()
			} else {
				t.Ref.BlockID = block
			}
			e.saveProjectsLocked()
		}
	}
	e.mu.Unlock()
	e.Poke()
}

// UpdateThread resolves, reopens, or forgets a thread.
func (e *Engine) UpdateThread(projectID, threadID string, fn func(*projects.Thread)) (agents.Agent, bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	p := e.projectLocked(projectID)
	if p == nil {
		return agents.Agent{}, false, errors.New("no such project")
	}
	t := p.Thread(threadID)
	if t == nil {
		return agents.Agent{}, false, errors.New("no such thread")
	}
	if fn != nil {
		fn(t)
		e.saveProjectsLocked()
	}
	if a := e.agentForRef(t.Ref); a != nil {
		return *a, true, nil
	}
	return agents.Agent{}, false, nil
}

func lastSummary(t transcript.Transcript) string {
	for i := len(t.Messages) - 1; i >= 0; i-- {
		if t.Messages[i].Kind == transcript.KindAssistant {
			return t.Messages[i].Text
		}
	}
	return ""
}

// SetBrief saves a project's brief; agents started after this follow it.
func (e *Engine) SetBrief(projectID, text string) error {
	path, err := projects.SaveBrief(projectID, text)
	if err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if p := e.projectLocked(projectID); p != nil {
		p.BriefFile = path
		e.saveProjectsLocked()
	}
	return nil
}
