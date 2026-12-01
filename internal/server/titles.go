package server

import (
	"agentdesk/internal/naming"
	"agentdesk/internal/projects"
	"agentdesk/internal/transcript"
)

// titleForLocked names a chat; see naming.Pick for the order of sources.
func (e *Engine) titleForLocked(agent, sessionID, key string, t transcript.Transcript, fallback string) string {
	return naming.Pick(t.Meta, e.desktopTitles[sessionID], e.firstPrompts.Get(e.paths[key], agent), fallback)
}

// memberTitleLocked names a project agent: a thread by its title, an
// orchestrator by its project.
func (e *Engine) memberTitleLocked(projectID, threadID, fallback string) string {
	p := e.projectLocked(projectID)
	if p == nil {
		return fallback
	}
	if threadID == "" {
		return p.Name + " orchestrator"
	}
	if t := p.Thread(threadID); t != nil {
		return t.Title
	}
	return fallback
}

// peerNamesLocked maps project agents' session names (which their messages
// to the orchestrator are signed with) to the names people know them by.
func (e *Engine) peerNamesLocked() map[string]string {
	out := map[string]string{}
	for _, p := range e.projects {
		out[projects.OrchestratorName(p)] = p.Name + " orchestrator"
		for _, t := range p.Threads {
			out[projects.ThreadName(p, t)] = t.Title
		}
	}
	return out
}
