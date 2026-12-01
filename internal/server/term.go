package server

import (
	"fmt"
	"hash/fnv"
	"net/http"
	"strconv"

	"agentdesk/internal/agents"
	"agentdesk/internal/screen"
)

const (
	maxTyped     = 8 << 10
	maxLiveLines = 250
)

// liveTerm is a styled snapshot of an agent's terminal for the live view.
// Pass since=<hash> from the last reply to get {same: true} when nothing changed.
func (s *Server) liveTerm(r *http.Request, _ request) (any, error) {
	a, err := s.termTarget(r.URL.Query().Get("key"), r.URL.Query().Get("shell"))
	if err != nil {
		return nil, err
	}
	capture, err := agents.CaptureHTML(a)
	if err != nil {
		return nil, fail(http.StatusConflict, "could not read the terminal: "+err.Error())
	}
	cur := screen.Cursor{}
	if vt, err := agents.FormatVT(a, false); err == nil {
		cur = screen.ParseCursor(vt)
	}
	h := fnv.New64a()
	_, _ = fmt.Fprintf(h, "%s|%d,%d,%t", capture, cur.Row, cur.Col, cur.Visible) // hashing into memory cannot fail
	hash := strconv.FormatUint(h.Sum64(), 36)
	if r.URL.Query().Get("since") == hash {
		return map[string]any{"same": true, "hash": hash}, nil
	}
	cols, rows, err := agents.Size(a)
	if err != nil {
		cols, rows = 0, 0 // the view sizes itself from the lines instead
	}
	p := paletteFor(a)
	lines := screen.HTMLRuns(capture, p)
	keep := maxLiveLines
	if rows > keep {
		keep = rows
	}
	if len(lines) > keep {
		lines = lines[len(lines)-keep:]
	}
	if rows > 0 && len(lines) > rows {
		cur.Row += len(lines) - rows
	}
	// Rex reports no default colours; the theme's palette 0 and 7 stand in for its background and text.
	return map[string]any{"hash": hash, "cols": cols, "rows": rows, "bg": p.Color(0), "fg": p.Color(7), "cursor": cur, "lines": lines}, nil
}

// termType types into an agent's terminal. Only from the app (cookie), never
// over the bearer token agents use, and the log records the size, not the text.
func (s *Server) termType(r *http.Request, q request) (any, error) {
	if s.bearer(r) {
		return nil, fail(http.StatusForbidden, "typing into terminals is only for the Agent Desk app")
	}
	if q.Text == "" || len(q.Text) > maxTyped {
		return nil, fail(http.StatusBadRequest, "nothing to type")
	}
	a, err := s.termTarget(q.Key, q.Shell)
	if err != nil {
		return nil, err
	}
	logAction(r, "typed in terminal", q.Key, fmt.Sprintf("%d bytes", len(q.Text)))
	return ok(agents.Type(a, q.Text))
}

// termTarget is the terminal a live view or typing goes to: a shell Agent
// Desk opened (by its block), or else the chat's own agent.
func (s *Server) termTarget(key, shell string) (agents.Agent, error) {
	if shell != "" {
		if a, found := s.engine.shellFor(shell); found {
			return a, nil
		}
		return agents.Agent{}, fail(http.StatusNotFound, "that terminal is closed")
	}
	return s.agent(key)
}
