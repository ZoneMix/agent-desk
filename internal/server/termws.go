package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"agentdesk/internal/agents"
)

type wsClientMsg struct {
	Type string `json:"type"`
	Data string `json:"data,omitempty"`
	Cols int    `json:"cols,omitempty"`
	Rows int    `json:"rows,omitempty"`
	Own  *bool  `json:"own,omitempty"`
}

// termWS upgrades GET /api/term/ws?key=... or ?shell=... to a bidirectional
// raw VT WebSocket used by both the native SwiftTerm view in Agent Desk.app
// and the Ghostty WASM terminal in web browsers.
func (s *Server) termWS(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// Block Cross-Site WebSocket Hijacking for cookie-authenticated upgrades.
	if !s.bearer(r) && !s.originOK(r) {
		http.Error(w, "cross-origin WebSocket refused", http.StatusForbidden)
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

	ws, err := upgradeWS(w, r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	defer ws.Close()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	ch, done, unsub, err := s.engine.subscribeTermVT(ctx, a, shell != "")
	if err != nil {
		if errors.Is(err, errBlockGone) {
			_ = ws.WriteJSON(map[string]any{"type": "ended", "reason": "block closed"})
		} else {
			_ = ws.WriteJSON(map[string]any{"type": "error", "error": err.Error()})
		}
		return
	}
	defer unsub()

	canWrite := !s.bearer(r)
	isShell := shell != ""

	// Read client frames (keystrokes, resize, disown) concurrently.
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		defer cancel()
		s.readTermWS(ctx, ws, a, canWrite, isShell)
	}()

	writeEvent := func(ev vtEvent) bool {
		switch {
		case ev.Ended:
			_ = ws.WriteJSON(map[string]any{"type": "ended", "reason": ev.Reason})
			return false
		case ev.Init:
			msg := map[string]any{"type": "init", "cols": ev.Cols, "rows": ev.Rows, "owned": ev.Owned}
			if ev.Theme != nil {
				msg["bg"] = ev.Theme.BG
				msg["fg"] = ev.Theme.FG
				msg["palette"] = ev.Theme.Palette
			}
			if ws.WriteJSON(msg) != nil {
				return false
			}
			if len(ev.Output) > 0 && ws.WriteBinary(ev.Output) != nil {
				return false
			}
		case ev.Resized:
			if ws.WriteJSON(map[string]any{"type": "resize", "cols": ev.Cols, "rows": ev.Rows, "owned": ev.Owned}) != nil {
				return false
			}
		case ev.Theme != nil:
			if ws.WriteJSON(map[string]any{"type": "theme", "bg": ev.Theme.BG, "fg": ev.Theme.FG, "palette": ev.Theme.Palette}) != nil {
				return false
			}
		case len(ev.Output) > 0:
			if ws.WriteBinary(ev.Output) != nil {
				return false
			}
		}
		return true
	}

	ping := time.NewTicker(wsPingPeriod)
	defer ping.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-readDone:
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
		case <-ping.C:
			if ws.WritePing() != nil {
				return
			}
		}
	}
}

func (s *Server) readTermWS(ctx context.Context, ws *wsConn, a agents.Agent, canWrite, isShell bool) {
	for {
		op, payload, err := ws.ReadMessage()
		if err != nil {
			return
		}
		if !canWrite {
			_ = ws.WriteJSON(map[string]any{"type": "error", "error": "terminal writes are only for the Agent Desk app"})
			continue
		}
		if op == wsOpBinary {
			if len(payload) > 0 && len(payload) <= maxTyped {
				if err := s.engine.typeTerm(ctx, a, string(payload)); err != nil {
					_ = ws.WriteJSON(map[string]any{"type": "error", "error": err.Error()})
				}
			}
			continue
		}
		var msg wsClientMsg
		if json.Unmarshal(payload, &msg) != nil {
			continue
		}
		switch msg.Type {
		case "input":
			if msg.Data != "" && len(msg.Data) <= maxTyped {
				if err := s.engine.typeTerm(ctx, a, msg.Data); err != nil {
					_ = ws.WriteJSON(map[string]any{"type": "error", "error": err.Error()})
				}
			}
		case "resize":
			cols := min(max(msg.Cols, minCols), maxCols)
			rows := min(max(msg.Rows, minRows), maxRows)
			takeOwn := isShell || msg.Own == nil || *msg.Own
			owned, err := s.engine.resizeTerm(ctx, a, cols, rows, takeOwn)
			if err != nil {
				_ = ws.WriteJSON(map[string]any{"type": "error", "error": err.Error()})
			} else {
				_ = ws.WriteJSON(map[string]any{"type": "resize", "cols": cols, "rows": rows, "owned": owned})
			}
		case "disown":
			if err := s.engine.disownTerm(ctx, a); err != nil {
				_ = ws.WriteJSON(map[string]any{"type": "error", "error": err.Error()})
			}
		}
	}
}

func (e *Engine) subscribeTermVT(ctx context.Context, a agents.Agent, isShell bool) (<-chan vtEvent, <-chan struct{}, func(), error) {
	if e.rex != nil {
		return e.rex.SubscribeVT(ctx, a, isShell)
	}
	return nil, nil, nil, errRexUnavailable
}
