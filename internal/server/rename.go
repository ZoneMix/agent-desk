package server

import (
	"net/http"
	"strings"

	"agentdesk/internal/store"
)

// rename names a chat in Agent Desk. A project thread's title changes in the
// project itself; any other chat gets a saved name that wins over the
// automatic one. An empty title goes back to the automatic name.
func (s *Server) rename(_ *http.Request, q request) (any, error) {
	title := store.CleanTitle(q.Title)
	e := s.engine
	acpExists := false
	if isACPKey(q.Key) {
		if m := e.acpManager(); m != nil {
			_, acpExists = m.Snapshot(q.Key)
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	stable := ""
	switch {
	case isACPKey(q.Key):
		if acpExists {
			stable = q.Key
		}
	case strings.HasPrefix(q.Key, "desktop:"):
		// Only a session the sidebar lists: any other key would add a
		// name for nothing to titles.json.
		for _, d := range e.sessions {
			if "desktop:"+d.ID == q.Key {
				stable = q.Key
			}
		}
	case strings.HasPrefix(q.Key, "agent:"):
		for _, a := range e.agents {
			if "agent:"+a.BlockID == q.Key {
				stable = a.ArchiveKey()
			}
		}
	}
	if stable == "" {
		return nil, fail(http.StatusNotFound, "no such chat")
	}
	if m, ok := e.membershipsLocked()[q.Key]; ok && m[2] == "thread" && title != "" {
		if p := e.projectLocked(m[0]); p != nil {
			if t := p.Thread(m[1]); t != nil {
				t.Title = title
				e.saveProjectsLocked()
				go e.publish()
				return map[string]bool{"ok": true}, nil
			}
		}
	}
	next := e.titles.With(stable, title)
	if err := next.Save(); err != nil {
		return nil, fail(http.StatusInternalServerError, "could not save the name: "+err.Error())
	}
	e.titles = next
	go e.publish()
	return map[string]bool{"ok": true}, nil
}
