package server

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"agentdesk/internal/agents"
	"agentdesk/internal/projects"
)

// Moving a chat into a project: dragging a chat onto a project in the
// sidebar records it as one of that project's threads. It is already
// running, so nothing new is launched and no task is typed into it. Dropping
// a project thread onto another project moves it there.

var errNotAdoptable = errors.New("only a running agent chat can join a project")

// AdoptChat makes the chat with this key a thread of the project.
func (e *Engine) AdoptChat(projectID, key string) (*projects.Thread, error) {
	block, ok := strings.CutPrefix(key, "agent:")
	if !ok {
		return nil, errNotAdoptable
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	p := e.projectLocked(projectID)
	if p == nil {
		return nil, errors.New("no such project")
	}
	a := e.agentByBlockLocked(block)
	if a == nil {
		return nil, errNotAdoptable
	}
	if a.FrontDesk {
		return nil, errors.New("the Front Desk stays on its own")
	}
	if m, ok := e.membershipsLocked()[key]; ok {
		return e.moveThreadLocked(m, p)
	}
	now := time.Now().UTC()
	t := &projects.Thread{
		ID: projects.NewID(), Title: e.adoptTitleLocked(a, key), Agent: a.Agent,
		Ref:       projects.Ref{BlockID: a.BlockID, AgentSessionID: a.AgentSessionID},
		CreatedAt: now, StartedAt: now, Delivered: true, Ran: true,
		Adopted: true, Dir: a.Cwd,
	}
	p.Threads = append(p.Threads, t)
	e.saveProjectsLocked()
	e.Poke() // non-blocking; safe under e.mu
	return t, nil
}

// moveThreadLocked moves a project member to another project.
func (e *Engine) moveThreadLocked(m [3]string, to *projects.Project) (*projects.Thread, error) {
	if m[2] == "orchestrator" {
		return nil, errors.New("an orchestrator stays with its project")
	}
	from := e.projectLocked(m[0])
	if from == nil {
		return nil, errors.New("no such project")
	}
	if from == to {
		return from.Thread(m[1]), nil
	}
	t := from.Remove(m[1])
	if t == nil {
		return nil, errors.New("no such thread")
	}
	t.Dir = t.WorkDir(from)
	to.Threads = append(to.Threads, t)
	e.saveProjectsLocked()
	e.Poke() // non-blocking; safe under e.mu
	return t, nil
}

// DetachThread takes a thread out of its project; its agent keeps running
// and shows with the other chats again.
func (e *Engine) DetachThread(projectID, threadID string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	p := e.projectLocked(projectID)
	if p == nil {
		return errors.New("no such project")
	}
	if p.Remove(threadID) == nil {
		return errors.New("no such thread")
	}
	e.saveProjectsLocked()
	e.Poke() // non-blocking; safe under e.mu
	return nil
}

func (e *Engine) agentByBlockLocked(block string) *agents.Agent {
	for i := range e.agents {
		if e.agents[i].BlockID == block {
			return &e.agents[i]
		}
	}
	return nil
}

// adoptTitleLocked is the sidebar's name for the chat, so it keeps it.
func (e *Engine) adoptTitleLocked(a *agents.Agent, key string) string {
	if t := strings.TrimSpace(e.chatTitleLocked(*a, key, e.scripts[key])); t != "" {
		return t
	}
	return "Chat"
}

// Only the app moves chats: an orchestrator (bearer token) cannot pull in
// or let go of chats it was not given.
func (s *Server) adoptChat(r *http.Request, q projectRequest) (any, error) {
	if s.bearer(r) {
		return nil, fail(http.StatusForbidden, "move chats into projects from the Agent Desk app")
	}
	t, err := s.engine.AdoptChat(q.Project, q.Key)
	if err != nil {
		return nil, fail(http.StatusBadRequest, err.Error())
	}
	return map[string]string{"thread": t.ID}, nil
}

func (s *Server) detachThread(r *http.Request, q projectRequest) (any, error) {
	if s.bearer(r) {
		return nil, fail(http.StatusForbidden, "remove threads from projects in the Agent Desk app")
	}
	if err := s.engine.DetachThread(q.Project, q.Thread); err != nil {
		return nil, fail(http.StatusBadRequest, err.Error())
	}
	return map[string]bool{"ok": true}, nil
}
