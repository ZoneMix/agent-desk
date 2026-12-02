package server

import (
	"net/http"
	"strings"

	"agentdesk/internal/worktree"
)

func (e *Engine) projectDir(id string) (string, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	p := e.projectLocked(id)
	if p == nil {
		return "", false
	}
	return p.Dir, true
}

func (e *Engine) diffDirForKey(key string) (string, bool) {
	switch {
	case isACPKey(key):
		if m := e.acpManager(); m != nil {
			if snap, ok := m.Snapshot(key); ok {
				return snap.Cwd, true
			}
		}
		return "", false
	case isAgentKey(key):
		if a, ok := e.Agent(key); ok {
			return a.Cwd, true
		}
		return "", false
	case strings.HasPrefix(key, "desktop:"):
		if d, ok := e.Desktop(key); ok {
			return d.Cwd, true
		}
		return "", false
	case strings.HasPrefix(key, closedKeyPrefix):
		return e.closedThreadDir(key)
	default:
		return "", false
	}
}

func (e *Engine) closedThreadDir(key string) (string, bool) {
	ids, ok := strings.CutPrefix(key, closedKeyPrefix)
	if !ok {
		return "", false
	}
	projectID, threadID, ok := strings.Cut(ids, "/")
	if !ok {
		return "", false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	p := e.projectLocked(projectID)
	if p == nil {
		return "", false
	}
	t := p.Thread(threadID)
	if t == nil {
		return "", false
	}
	return t.WorkDir(p), true
}

// diffFor returns the live structured git diff for a chat (?key=...) or project (?project=...).
func (s *Server) diffFor(r *http.Request, _ request) (any, error) {
	q := r.URL.Query()
	key, projID := strings.TrimSpace(q.Get("key")), strings.TrimSpace(q.Get("project"))
	var dir string
	var found bool
	switch {
	case key != "":
		dir, found = s.engine.diffDirForKey(key)
		if !found {
			return nil, fail(http.StatusNotFound, "no such chat")
		}
	case projID != "":
		dir, found = s.engine.projectDir(projID)
		if !found {
			return nil, fail(http.StatusNotFound, "no such project")
		}
	default:
		return nil, fail(http.StatusBadRequest, "key or project is required")
	}
	snap, err := worktree.Diff(dir)
	if err != nil {
		return nil, fail(http.StatusInternalServerError, err.Error())
	}
	return snap, nil
}
