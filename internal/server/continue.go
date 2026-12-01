package server

import (
	"net/http"
	"path/filepath"
	"time"

	"agentdesk/internal/agents"
)

// A Claude Desktop chat continues in Rex as a fork, in a new tab of the Rex
// session named after its folder. Claude may ask something there before its
// prompt (whether to trust the folder, or to allow its CLAUDE.md imports),
// and until that is answered the fork is not an agent Agent Desk can list.
// So a second Continue soon after the first opens nothing: it says where the
// first one is instead of piling up tabs.
const continueHold = 5 * time.Minute

type continueResult struct {
	OK      bool   `json:"ok"`
	Session string `json:"session"`           // the Rex session the fork opens in
	Since   string `json:"since"`             // when it was started
	Already bool   `json:"already,omitempty"` // started moments ago, so not again
}

func (s *Server) continueDesktop(r *http.Request, q request) (any, error) {
	d, found := s.engine.Desktop(q.Key)
	if !found {
		return nil, fail(http.StatusNotFound, "that Claude Desktop session was not found")
	}
	session := filepath.Base(d.Cwd) // the session label agentdesk open gives it
	now := time.Now()
	s.mu.Lock()
	at, held := s.continued[q.Key]
	if held && now.Sub(at) < continueHold {
		s.mu.Unlock()
		return continueResult{OK: true, Session: session, Since: at.UTC().Format(time.RFC3339), Already: true}, nil
	}
	s.continued[q.Key] = now // before the slow start, so a quick second click finds it
	s.mu.Unlock()
	if err := agents.Open(d.Cwd, "claude", d.ID); err != nil {
		s.mu.Lock()
		delete(s.continued, q.Key) // nothing started, so it can be tried again
		s.mu.Unlock()
		return nil, fail(http.StatusConflict, err.Error())
	}
	logAction(r, "continued in Rex", q.Key, session)
	s.engine.Poke()
	return continueResult{OK: true, Session: session, Since: now.UTC().Format(time.RFC3339)}, nil
}
