package server

import (
	"net/http"
	"time"

	"agentdesk/internal/transcript"
)

// Helpers are the subagents a Claude session starts. The sidebar and header
// show how many are running; the list and each helper's conversation are
// fetched on demand.
const helpersShown = 12

type helperView struct {
	ID          string `json:"id"`
	Description string `json:"description"`
	Type        string `json:"type"`
	State       string `json:"state"`
	Background  bool   `json:"background"`
	Started     string `json:"started"`
	Active      string `json:"active"`
}

// loadHelpers refreshes each Claude agent's helper list.
func (e *Engine) loadHelpers() {
	e.mu.Lock()
	paths := map[string]string{}
	for _, a := range e.agents {
		if a.Agent == "claude" {
			key := "agent:" + a.BlockID
			paths[key] = e.paths[key]
		}
	}
	e.mu.Unlock()
	next := map[string][]transcript.Helper{}
	for key, p := range paths {
		if list := e.helperReader.List(p); len(list) > 0 {
			next[key] = list
		}
	}
	e.mu.Lock()
	e.helpers = next
	e.mu.Unlock()
}

// runningHelpersLocked counts a chat's helpers that are working now.
func (e *Engine) runningHelpersLocked(key string) int {
	n := 0
	for _, h := range e.helpers[key] {
		if h.State == "running" {
			n++
		}
	}
	return n
}

func viewHelper(h transcript.Helper) helperView {
	return helperView{ID: h.ID, Description: h.Description, Type: h.Type, State: h.State, Background: h.Background,
		Started: h.Started.UTC().Format(time.RFC3339), Active: h.Active.UTC().Format(time.RFC3339)}
}

// helpersFor lists a chat's helpers (GET /api/helpers?key=K), or, with
// &id=ID, that helper's conversation.
func (s *Server) helpersFor(r *http.Request, _ request) (any, error) {
	q := r.URL.Query()
	e := s.engine
	e.mu.Lock()
	list := append([]transcript.Helper(nil), e.helpers[q.Get("key")]...)
	e.mu.Unlock()
	if id := q.Get("id"); id != "" {
		for _, h := range list {
			if h.ID == id {
				t, err := e.reader.Read(h.Path, transcript.HelperAgent)
				if err != nil {
					return nil, fail(http.StatusInternalServerError, err.Error())
				}
				return map[string]any{"helper": viewHelper(h), "messages": messagesView(t.Messages)}, nil
			}
		}
		return nil, fail(http.StatusNotFound, "no such helper")
	}
	out := []helperView{}
	for i, h := range list {
		if i >= helpersShown && h.State != "running" {
			break
		}
		out = append(out, viewHelper(h))
	}
	return map[string]any{"helpers": out}, nil
}
