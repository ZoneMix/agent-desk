package server

import (
	"time"

	"agentdesk/internal/agents"
	"agentdesk/internal/screen"
)

// Claude Code suggests a next prompt a moment after a turn ends. Agent Desk
// reads it off the screen a few times after each turn, only while a GUI is
// connected, and stops once it finds one or gives up.
const (
	suggestEvery     = 3 * time.Second
	suggestMaxChecks = 8
)

type suggestState struct {
	turn   string // the agent's UpdatedAt for this turn; a new turn starts over
	text   string
	checks int
	last   time.Time
}

func (e *Engine) captureSuggestions() {
	e.mu.Lock()
	if len(e.subs) == 0 {
		e.mu.Unlock()
		return
	}
	var watch []agents.Agent
	live := map[string]bool{}
	for _, a := range e.agents {
		key := "agent:" + a.BlockID
		if a.Agent != "claude" || !a.InPane || (a.State != "idle" && a.State != "done") || e.prompts[key] != nil {
			continue
		}
		live[key] = true
		s := e.suggests[key]
		if s.turn != a.UpdatedAt {
			s = suggestState{turn: a.UpdatedAt}
		}
		e.suggests[key] = s
		if s.text == "" && s.checks < suggestMaxChecks && time.Since(s.last) >= suggestEvery {
			watch = append(watch, a)
		}
	}
	for key := range e.suggests {
		if !live[key] {
			delete(e.suggests, key) // working, waiting on a prompt, or gone
		}
	}
	e.mu.Unlock()
	changed := false
	for _, a := range watch {
		text := ""
		if capture, err := agents.CaptureHTML(a); err == nil {
			text = screen.ParseSuggestion(capture)
		}
		key := "agent:" + a.BlockID
		e.mu.Lock()
		if s, ok := e.suggests[key]; ok && s.turn == a.UpdatedAt {
			s.checks, s.last = s.checks+1, time.Now()
			if text != "" && text != s.text {
				s.text, changed = text, true
			}
			e.suggests[key] = s
		}
		e.mu.Unlock()
	}
	if changed {
		e.publish()
	}
}
