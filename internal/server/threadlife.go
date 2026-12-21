package server

import (
	"errors"
	"strings"

	"agentdesk/internal/agents"
	"agentdesk/internal/transcript"
)

// A resolved thread's agent is closed once it is at rest, so finished work
// doesn't pile up as tabs in the project's Rex session. Its conversation
// stays readable from its transcript, and reopening it resumes the same
// conversation in a new pane.

const closedKeyPrefix = "thread:" // thread:<project>/<thread>, a closed thread's transcript

// closeResolvedLocked lists resolved threads whose agents are at rest; the
// caller stops them outside the lock.
func (e *Engine) closeResolvedLocked() []agents.Agent {
	var out []agents.Agent
	for _, p := range e.projects {
		for _, t := range p.Threads {
			if !t.Resolved {
				continue
			}
			a := e.agentForRef(t.Ref)
			if a == nil || !a.Sendable() || e.prompts["agent:"+a.BlockID] != nil || e.closing[a.BlockID] {
				continue
			}
			e.closing[a.BlockID] = true
			out = append(out, *a)
		}
	}
	return out
}

func (e *Engine) stopResolved(list []agents.Agent) {
	for _, a := range list {
		if err := agents.Stop(a); err != nil {
			e.mu.Lock()
			delete(e.closing, a.BlockID) // try again on the next pass
			e.agentErr = "Closing a resolved thread: " + err.Error()
			e.mu.Unlock()
		}
	}
	if len(list) > 0 {
		e.Poke()
	}
}

// closedThreadLocked finds a thread's transcript and agent by its closed key.
func (e *Engine) closedThreadLocked(key string) (path, agent string, found bool) {
	ids, ok := strings.CutPrefix(key, closedKeyPrefix)
	if !ok {
		return "", "", false
	}
	projectID, threadID, ok := strings.Cut(ids, "/")
	if !ok {
		return "", "", false
	}
	p := e.projectLocked(projectID)
	if p == nil {
		return "", "", false
	}
	t := p.Thread(threadID)
	if t == nil || t.Ref.AgentSessionID == "" {
		return "", "", false
	}
	return transcript.PathFor(t.Agent, t.WorkDir(p), t.Ref.AgentSessionID, ""), t.Agent, true
}

// closedMessages reads a closed thread's conversation, read only.
func (e *Engine) closedMessages(key string) (map[string]any, bool) {
	e.mu.Lock()
	path, agent, ok := e.closedThreadLocked(key)
	e.mu.Unlock()
	if !ok {
		return nil, false
	}
	t, err := e.reader.Read(path, agent)
	if err != nil || t.Missing {
		return nil, false
	}
	return map[string]any{"messages": messagesView(t.Messages), "size": t.Size, "closed": true}, true
}

// reopenThread starts a closed thread again, resuming its conversation.
func (e *Engine) reopenThread(projectID, threadID string) error {
	e.mu.Lock()
	p := e.projectLocked(projectID)
	if p == nil {
		e.mu.Unlock()
		return errors.New("no such project")
	}
	t := p.Thread(threadID)
	if t == nil {
		e.mu.Unlock()
		return errors.New("no such thread")
	}
	running := e.agentForRef(t.Ref) != nil
	t.Resolved = false
	e.saveProjectsLocked()
	if running || t.Ref.AgentSessionID == "" {
		e.mu.Unlock()
		return nil
	}
	argv := threadArgv(p, t)
	if hasSavedTranscript(t.Agent, t.WorkDir(p), t.Ref.AgentSessionID) {
		argv = append(argv, "--resume", t.Ref.AgentSessionID)
	} else {
		t.Ref.AgentSessionID = ""
		if t.Prompt != "" { // empty for a chat moved into the project
			t.Delivered, t.Ran = false, false // the new agent has not seen the task
		}
		e.saveProjectsLocked()
	}
	name, dir := p.Session(), t.WorkDir(p)
	window := threadWindow(t)
	e.mu.Unlock()
	block, err := agents.Launch(name, window, dir, argv)
	if err != nil {
		return err
	}
	e.recordReopened(p.ID, t.ID, block)
	e.Poke()
	return nil
}

func (e *Engine) recordReopened(projectID, threadID, block string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if p := e.projectLocked(projectID); p != nil {
		if t := p.Thread(threadID); t != nil {
			t.Ref.BlockID = block
			e.saveProjectsLocked()
		}
	}
}
