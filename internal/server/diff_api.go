package server

import (
	"errors"
	"net/http"
	"strings"

	"agentdesk/internal/worktree"
)

const (
	worktreeAppOnly = "git worktree actions are allowed only from the Agent Desk app"
	worktreeBusy    = "an agent is still working in this worktree; stop it, or try again when it is free"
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

func (s *Server) worktreeDir(key string) (string, error) {
	k := strings.TrimSpace(key)
	if k == "" {
		return "", fail(http.StatusBadRequest, "key is required")
	}
	dir, ok := s.engine.diffDirForKey(k)
	if !ok {
		return "", fail(http.StatusNotFound, "no such chat")
	}
	return dir, nil
}

// workingIn reports whether any agent is in the middle of a turn in dir.
func (e *Engine) workingIn(dir string) bool {
	busy := func(cwd, state string) bool {
		return (state == "working" || state == "blocked") && (cwd == dir || strings.HasPrefix(cwd, dir+"/"))
	}
	if m := e.acpManager(); m != nil {
		for _, snap := range m.List() {
			if busy(snap.Cwd, snap.State) {
				return true
			}
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, a := range e.agents {
		if busy(a.Cwd, a.State) {
			return true
		}
	}
	return false
}

func (s *Server) worktreeCommit(r *http.Request, q request) (any, error) {
	if s.bearer(r) {
		return nil, fail(http.StatusForbidden, worktreeAppOnly)
	}
	dir, err := s.worktreeDir(q.Key)
	if err != nil {
		return nil, err
	}
	res, err := worktree.Commit(dir, q.Message)
	if err != nil {
		return nil, fail(http.StatusConflict, err.Error())
	}
	logAction(r, "committed", q.Key, res.ShortSHA+" "+res.Summary)
	return res, nil
}

func (s *Server) worktreeMerge(r *http.Request, q request) (any, error) {
	if s.bearer(r) {
		return nil, fail(http.StatusForbidden, worktreeAppOnly)
	}
	dir, err := s.worktreeDir(q.Key)
	if err != nil {
		return nil, err
	}
	if q.Remove && s.engine.workingIn(dir) {
		return nil, fail(http.StatusConflict, worktreeBusy)
	}
	res, err := worktree.Merge(dir, q.Target, q.Remove)
	if err != nil {
		return nil, fail(http.StatusConflict, err.Error())
	}
	logAction(r, "merged worktree", q.Key, res.MergedBranch+" -> "+res.TargetBranch)
	return res, nil
}

func (s *Server) worktreePR(r *http.Request, q request) (any, error) {
	if s.bearer(r) {
		return nil, fail(http.StatusForbidden, worktreeAppOnly)
	}
	dir, err := s.worktreeDir(q.Key)
	if err != nil {
		return nil, err
	}
	res, err := worktree.OpenPR(dir, q.Title, q.Body, q.Base)
	if err != nil {
		return nil, fail(http.StatusConflict, err.Error())
	}
	logAction(r, "opened PR", q.Key, res.URL)
	return res, nil
}

func (s *Server) worktreeRemove(r *http.Request, q request) (any, error) {
	if s.bearer(r) {
		return nil, fail(http.StatusForbidden, worktreeAppOnly)
	}
	dir, err := s.worktreeDir(q.Key)
	if err != nil {
		return nil, err
	}
	if s.engine.workingIn(dir) {
		return nil, fail(http.StatusConflict, worktreeBusy)
	}
	if err := worktree.SafeRemove(dir, q.Force); err != nil {
		if errors.Is(err, worktree.ErrDirtyWorktree) {
			return nil, fail(http.StatusConflict, err.Error())
		}
		return nil, fail(http.StatusConflict, err.Error())
	}
	logAction(r, "removed worktree", q.Key, dir)
	return map[string]bool{"ok": true}, nil
}
