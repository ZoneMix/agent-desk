package server

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"agentdesk/internal/agents"
	"agentdesk/internal/projects"
	"agentdesk/internal/worktree"
)

const (
	defaultWait = 10 * time.Minute
	maxWait     = time.Hour
)

type projectRequest struct {
	Project  string   `json:"project"`
	Thread   string   `json:"thread"`
	Name     string   `json:"name"`
	Dir      string   `json:"dir"`
	Title    string   `json:"title"`
	Prompt   string   `json:"prompt"`
	Agent    string   `json:"agent"`
	Model    string   `json:"model"`
	Effort   string   `json:"effort"`
	Parent   string   `json:"parent"`
	After    []string `json:"after"`
	Text     string   `json:"text"`
	Resolved bool     `json:"resolved"`
	Bypass   bool     `json:"bypass"`
	Confirm  string   `json:"confirm"`
	Dormant  bool     `json:"dormant"`
	Brief    string   `json:"brief"`
	Worktree bool     `json:"worktree"`
	Key      string   `json:"key"` // a chat's key, for /api/projects/adopt
	// Project settings and memory (projsettings_api.go).
	Settings *projects.Patch `json:"settings"`
	File     string          `json:"file"`
	Content  string          `json:"content"`
}

func (s *Server) projectRoutes() map[string]func(*http.Request, projectRequest) (any, error) {
	return map[string]func(*http.Request, projectRequest) (any, error){
		"GET /api/projects":                func(*http.Request, projectRequest) (any, error) { return s.projectList(), nil },
		"POST /api/projects/new":           s.newProject,
		"POST /api/projects/start":         s.startProject,
		"POST /api/projects/trust":         s.trustProject,
		"POST /api/projects/cancel-start":  s.cancelStartProject,
		"POST /api/threads/new":            s.newThread,
		"POST /api/threads/resolve":        s.resolveThread,
		"POST /api/threads/stop":           s.stopThread,
		"POST /api/projects/adopt":         s.adoptChat,
		"POST /api/threads/detach":         s.detachThread,
		"POST /api/threads/send":           s.sendThread,
		"GET /api/threads/wait":            s.waitThreads,
		"GET /api/projects/settings":       s.projectSettings,
		"POST /api/projects/settings":      s.saveProjectSettings,
		"GET /api/projects/memory":         s.projectMemory,
		"GET /api/projects/memory/file":    s.memoryFile,
		"POST /api/projects/memory/file":   s.saveMemoryFile,
		"POST /api/projects/memory/delete": s.deleteMemoryFile,
		"POST /api/projects/memory/note":   s.addMemoryNote,
	}
}

func (s *Server) projectList() map[string]any {
	s.engine.mu.Lock()
	defer s.engine.mu.Unlock()
	return map[string]any{"projects": s.engine.projectViewsLocked()}
}

func (s *Server) newProject(_ *http.Request, q projectRequest) (any, error) {
	p, err := s.engine.CreateProject(q.Name, q.Dir, !q.Dormant)
	if err != nil {
		return nil, fail(http.StatusBadRequest, err.Error())
	}
	if strings.TrimSpace(q.Brief) != "" {
		if err := s.engine.SetBrief(p.ID, q.Brief); err != nil {
			return nil, fail(http.StatusInternalServerError, "saved the project, but not its brief: "+err.Error())
		}
	}
	return map[string]string{"project": p.ID}, nil
}

func (s *Server) startProject(_ *http.Request, q projectRequest) (any, error) {
	if err := s.engine.StartOrchestrator(q.Project); err != nil {
		return nil, fail(http.StatusConflict, err.Error())
	}
	return map[string]bool{"ok": true}, nil
}

func (s *Server) trustProject(r *http.Request, q projectRequest) (any, error) {
	if s.bearer(r) {
		return nil, fail(http.StatusForbidden, "folder trust is confirmed only from the Agent Desk app")
	}
	logAction(r, "trusted project folder", "project:"+q.Project, "")
	if err := s.engine.TrustOrchestrator(r.Context(), q.Project); err != nil {
		return nil, fail(http.StatusConflict, err.Error())
	}
	return map[string]bool{"ok": true}, nil
}

func (s *Server) cancelStartProject(r *http.Request, q projectRequest) (any, error) {
	if s.bearer(r) {
		return nil, fail(http.StatusForbidden, "cancelling a start is only from the Agent Desk app")
	}
	if err := s.engine.CancelOrchestratorStart(q.Project); err != nil {
		return nil, fail(http.StatusConflict, err.Error())
	}
	return map[string]bool{"ok": true}, nil
}

func (s *Server) newThread(r *http.Request, q projectRequest) (any, error) {
	// Orchestrators use adesk, which signs in with the bearer token: they cannot start bypass threads.
	if q.Bypass && (q.Confirm != bypassConfirm || s.bearer(r)) {
		return nil, fail(http.StatusForbidden, "bypass threads start only from the Agent Desk app, confirmed")
	}
	// The task is typed into the new thread's prompt once it starts.
	if err := s.refuseCommand(r, nil, "project:"+q.Project, q.Prompt); err != nil {
		return nil, err
	}
	agent := q.Agent
	if agent == "" {
		agent = "claude"
	}
	var after []string
	for _, a := range q.After {
		if a = strings.TrimSpace(a); a != "" {
			after = append(after, a)
		}
	}
	t := &projects.Thread{Title: strings.TrimSpace(q.Title), Prompt: q.Prompt, Agent: agent, Model: q.Model, Effort: q.Effort, Parent: q.Parent, After: after, Bypass: q.Bypass}
	wtPath := ""
	if q.Worktree {
		if err := projects.Validate(t); err != nil {
			return nil, fail(http.StatusBadRequest, err.Error())
		}
		projDir, ok := s.engine.projectDir(q.Project)
		if !ok {
			return nil, fail(http.StatusBadRequest, "no such project")
		}
		wt, err := worktree.Create(projDir, t.Title)
		if err != nil {
			return nil, fail(http.StatusBadRequest, err.Error())
		}
		wtPath = wt.Path
		t.Dir = wtPath
	}
	t, err := s.engine.CreateThread(q.Project, t)
	if err != nil {
		if wtPath != "" {
			_ = worktree.Remove(wtPath)
		}
		return nil, fail(http.StatusBadRequest, err.Error())
	}
	return map[string]string{"thread": t.ID}, nil
}

func (s *Server) resolveThread(_ *http.Request, q projectRequest) (any, error) {
	if !q.Resolved {
		if err := s.engine.reopenThread(q.Project, q.Thread); err != nil {
			return nil, fail(http.StatusConflict, err.Error())
		}
		return map[string]bool{"ok": true}, nil
	}
	_, _, err := s.engine.UpdateThread(q.Project, q.Thread, func(t *projects.Thread) { t.Resolved = q.Resolved })
	if err != nil {
		return nil, fail(http.StatusBadRequest, err.Error())
	}
	s.engine.Poke()
	return map[string]bool{"ok": true}, nil
}

func (s *Server) stopThread(_ *http.Request, q projectRequest) (any, error) {
	a, running, err := s.engine.UpdateThread(q.Project, q.Thread, nil)
	if err != nil {
		return nil, fail(http.StatusBadRequest, err.Error())
	}
	if running {
		if err := agents.Stop(a); err != nil {
			return nil, fail(http.StatusConflict, err.Error())
		}
	}
	s.engine.Poke()
	return map[string]bool{"ok": true}, nil
}

// sendThread steers a thread; like any send, only when it is at its prompt.
func (s *Server) sendThread(r *http.Request, q projectRequest) (any, error) {
	a, running, err := s.engine.UpdateThread(q.Project, q.Thread, nil)
	if err != nil {
		return nil, fail(http.StatusBadRequest, err.Error())
	}
	if !running || !a.Sendable() {
		return nil, fail(http.StatusConflict, errBusy.Error())
	}
	if strings.TrimSpace(q.Text) == "" || len(q.Text) > maxMessage {
		return nil, fail(http.StatusBadRequest, "type a message first")
	}
	if err := s.refuseCommand(r, &a, "agent:"+a.BlockID, q.Text); err != nil {
		return nil, err
	}
	s.engine.Poke()
	return ok(s.engine.sendDirect("agent:"+a.BlockID, a, q.Text, pickupWait))
}

func (s *Server) waitThreads(r *http.Request, _ projectRequest) (any, error) {
	q := r.URL.Query()
	since, _ := strconv.Atoi(q.Get("since"))
	timeout := defaultWait
	if secs, err := strconv.Atoi(q.Get("timeout")); err == nil && secs > 0 {
		timeout = min(time.Duration(secs)*time.Second, maxWait)
	}
	events, seq := s.engine.Wait(q.Get("project"), since, timeout)
	if events == nil {
		events = []ThreadEvent{}
	}
	return map[string]any{"events": events, "seq": seq}, nil
}
