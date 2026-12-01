package naming

import (
	"sync"
	"time"

	"agentdesk/internal/projects"
)

// Project agents are named by the project: a thread by its title (which
// rename changes in projects.json), an orchestrator as "<project>
// orchestrator". Reread at most every 5 s, like the saved names.
var (
	memberMu  sync.Mutex
	members   map[string]string // Rex block ID or Claude session ID -> name
	membersAt time.Time
)

func loadMembers() map[string]string {
	out := map[string]string{}
	list, err := projects.Load()
	if err != nil {
		return members // keep the last good copy; an unreadable file just means no new names
	}
	add := func(r projects.Ref, name string) {
		for _, id := range []string{r.BlockID, r.AgentSessionID} {
			if id != "" {
				out[id] = name
			}
		}
	}
	for _, p := range list {
		add(p.Orchestrator, p.Name+" orchestrator")
		for _, t := range p.Threads {
			add(t.Ref, t.Title)
		}
	}
	return out
}

// ProjectName is a project agent's name, found by its Rex block ID or its
// Claude session ID, or "" when the agent isn't part of a project.
func ProjectName(blockID, sessionID string) string {
	memberMu.Lock()
	defer memberMu.Unlock()
	if members == nil || time.Since(membersAt) > renamesRefresh {
		members, membersAt = loadMembers(), time.Now()
	}
	if n := members[blockID]; n != "" {
		return n
	}
	return members[sessionID]
}

func forgetMembers() {
	memberMu.Lock()
	defer memberMu.Unlock()
	members, membersAt = nil, time.Time{}
}
