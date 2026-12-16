package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"agentdesk/internal/agents"
)

const (
	maxTyped           = 8 << 10
	maxLiveLines       = 250
	termFallbackPollMS = 250 * time.Millisecond
)

// liveTerm is a styled snapshot of an agent's terminal for the live view.
// Pass since=<hash> from the last reply to get {same: true} when nothing changed.
func (s *Server) liveTerm(r *http.Request, _ request) (any, error) {
	a, err := s.termTarget(r.URL.Query().Get("key"), r.URL.Query().Get("shell"))
	if err != nil {
		return nil, err
	}
	frame, err := s.engine.captureTermFrame(r.Context(), a)
	if err != nil {
		return nil, fail(http.StatusConflict, "could not read the terminal: "+err.Error())
	}
	if r.URL.Query().Get("since") == frame.Hash {
		return map[string]any{"same": true, "hash": frame.Hash}, nil
	}
	return frame, nil
}

// termStream pushes live terminal frames over SSE as Rex streams output,
// resize, and theme changes over the direct rexstream socket.
func (s *Server) termStream(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	key, shell := r.URL.Query().Get("key"), r.URL.Query().Get("shell")
	a, err := s.termTarget(key, shell)
	if err != nil {
		status := http.StatusNotFound
		var he httpError
		if errors.As(err, &he) {
			status = he.status
		}
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}

	headers(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")

	writeEvent := func(ev termEvent) bool {
		if ev.Ended {
			data, _ := json.Marshal(map[string]string{"reason": ev.Reason})
			_, _ = fmt.Fprintf(w, "event: ended\ndata: %s\n\n", data)
			flusher.Flush()
			return false
		}
		if ev.Frame != nil {
			data, err := json.Marshal(ev.Frame)
			if err == nil {
				_, _ = fmt.Fprintf(w, "event: frame\ndata: %s\n\n", data)
				flusher.Flush()
			}
		}
		return true
	}

	ch, done, unsub, err := s.engine.subscribeTerm(r.Context(), a, shell != "")
	if err != nil {
		if errors.Is(err, errBlockGone) {
			_ = writeEvent(termEvent{Ended: true, Reason: "block closed"})
			return
		}
		if errors.Is(err, errRexUnavailable) {
			s.streamTermFallback(w, r, flusher, a, writeEvent)
			return
		}
		_ = writeEvent(termEvent{Ended: true, Reason: err.Error()})
		return
	}
	defer unsub()

	tick := time.NewTicker(keepalive)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case ev := <-ch:
			if !writeEvent(ev) {
				return
			}
		case <-done:
			for {
				select {
				case ev := <-ch:
					if !writeEvent(ev) {
						return
					}
				default:
					return
				}
			}
		case <-tick.C:
			_, _ = fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}

// streamTermFallback serves /api/term/stream via CLI capture when the direct
// Rex socket is unavailable (such as in fakeCLI unit tests).
func (s *Server) streamTermFallback(w http.ResponseWriter, r *http.Request, flusher http.Flusher, a agents.Agent, writeEvent func(termEvent) bool) {
	lastHash := ""
	push := func() bool {
		frame, err := captureTermCLI(a)
		if err != nil {
			_ = writeEvent(termEvent{Ended: true, Reason: err.Error()})
			return false
		}
		if frame.Hash != lastHash {
			lastHash = frame.Hash
			return writeEvent(termEvent{Frame: &frame})
		}
		return true
	}
	if !push() {
		return
	}
	poll := time.NewTicker(termFallbackPollMS)
	defer poll.Stop()
	ping := time.NewTicker(keepalive)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-poll.C:
			if !push() {
				return
			}
		case <-ping.C:
			_, _ = fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		}
	}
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
	target := q.Key
	if target == "" {
		target = "shell:" + a.BlockID
	}
	logAction(r, "typed in terminal", target, fmt.Sprintf("%d bytes", len(q.Text)))
	return ok(s.engine.typeTerm(r.Context(), a, q.Text))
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

func captureTermCLI(a agents.Agent) (termFrame, error) {
	capture, err := agents.CaptureHTML(a)
	if err != nil {
		return termFrame{}, err
	}
	vt, _ := agents.FormatVT(a, false)
	cols, rows, err := agents.Size(a)
	if err != nil {
		cols, rows = 0, 0 // the view sizes itself from the lines instead
	}
	p := paletteFor(a)
	return buildTermFrame(capture, vt, cols, rows, "", "", p), nil
}

func (e *Engine) captureTermFrame(ctx context.Context, a agents.Agent) (termFrame, error) {
	if e.rex != nil {
		frame, err := e.rex.CaptureFrame(ctx, a)
		if err == nil {
			return frame, nil
		}
		if !errors.Is(err, errRexUnavailable) {
			return termFrame{}, err
		}
	}
	return captureTermCLI(a)
}

func (e *Engine) typeTerm(ctx context.Context, a agents.Agent, text string) error {
	if e.rex != nil {
		err := e.rex.Type(ctx, a, text)
		if err == nil {
			return nil
		}
		if !errors.Is(err, errRexUnavailable) {
			return err
		}
	}
	return agents.Type(a, text)
}

func (e *Engine) resizeTerm(ctx context.Context, a agents.Agent, cols, rows int, takeOwn bool) (bool, error) {
	if e.rex != nil {
		owned, err := e.rex.Resize(ctx, a, cols, rows, takeOwn)
		if err == nil {
			return owned, nil
		}
		if !errors.Is(err, errRexUnavailable) {
			return false, err
		}
	}
	return false, agents.Resize(a, cols, rows)
}

func (e *Engine) disownTerm(ctx context.Context, a agents.Agent) error {
	if e.rex != nil {
		return e.rex.Disown(ctx, a)
	}
	return nil
}

func (e *Engine) subscribeTerm(ctx context.Context, a agents.Agent, isShell bool) (<-chan termEvent, <-chan struct{}, func(), error) {
	if e.rex != nil {
		return e.rex.Subscribe(ctx, a, isShell)
	}
	return nil, nil, nil, errRexUnavailable
}

func (e *Engine) termAlive(ctx context.Context, a agents.Agent) bool {
	if e.rex != nil {
		c, _, err := e.rex.client(ctx)
		if err == nil {
			sid, rerr := e.rex.resolveSession(ctx, c, a.SessionID)
			if rerr == nil {
				callCtx, cancel := context.WithTimeout(ctx, rexCallTimeout)
				_, serr := c.TermSize(callCtx, sid, a.BlockID)
				cancel()
				if serr == nil {
					return true
				}
				if isRexGone(serr) {
					return false
				}
			}
		}
	}
	_, _, err := agents.Size(a)
	return err == nil
}
