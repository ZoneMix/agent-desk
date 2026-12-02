package server

import (
	"net/http"
	"sync"
	"time"

	"agentdesk/internal/agents"
	"agentdesk/internal/screen"
)

// Each terminal's palette (the user's Rex theme colours) is read once a
// minute, not on every frame, and invalidated immediately on a Rex theme event.
const (
	paletteTTL = time.Minute
	minCols    = 20
	maxCols    = 400
	minRows    = 5
	maxRows    = 200
)

type cachedPalette struct {
	p  screen.Palette
	at time.Time
}

var palettes = struct {
	sync.Mutex
	m map[string]cachedPalette
}{m: map[string]cachedPalette{}}

func cachedPaletteFor(blockID string) (screen.Palette, bool) {
	palettes.Lock()
	c, ok := palettes.m[blockID]
	forgetStalePalettesLocked()
	palettes.Unlock()
	if ok && time.Since(c.at) < paletteTTL {
		return c.p, true
	}
	return nil, false
}

func lastPaletteFor(blockID string) screen.Palette {
	palettes.Lock()
	c := palettes.m[blockID]
	palettes.Unlock()
	return c.p
}

func storePaletteFor(blockID string, p screen.Palette) screen.Palette {
	palettes.Lock()
	palettes.m[blockID] = cachedPalette{p: p, at: time.Now()}
	palettes.Unlock()
	return p
}

func invalidatePalette(blockID string) {
	palettes.Lock()
	delete(palettes.m, blockID)
	palettes.Unlock()
}

func paletteFor(a agents.Agent) screen.Palette {
	if p, ok := cachedPaletteFor(a.BlockID); ok {
		return p
	}
	vt, err := agents.FormatVT(a, true)
	if err != nil {
		return lastPaletteFor(a.BlockID) // keep the last one; unknown colours fall back to xterm
	}
	return storePaletteFor(a.BlockID, screen.ParsePalette(vt))
}

// forgetStalePalettesLocked drops palettes past their TTL: a stale one is
// reread anyway, and those of closed panes never are.
func forgetStalePalettesLocked() {
	for block, old := range palettes.m {
		if time.Since(old.at) >= paletteTTL {
			delete(palettes.m, block)
		}
	}
}

// termResize fits a shell or live agent Rex pane to the active panel width and height.
func (s *Server) termResize(r *http.Request, q request) (any, error) {
	if s.bearer(r) {
		return nil, fail(http.StatusForbidden, "terminals are sized only from the Agent Desk app")
	}
	a, err := s.termTarget(q.Key, q.Shell)
	if err != nil {
		return nil, err
	}
	cols, rows := min(max(q.Cols, minCols), maxCols), min(max(q.Rows, minRows), maxRows)
	takeOwn := q.Shell != "" || q.Own
	owned, err := s.engine.resizeTerm(r.Context(), a, cols, rows, takeOwn)
	if err != nil {
		return nil, fail(http.StatusConflict, err.Error())
	}
	return map[string]any{"ok": true, "cols": cols, "rows": rows, "owned": owned}, nil
}

// termDisown releases Agent Desk's size ownership of a terminal block so Rex.app
// immediately restores its own window size for the screen the user is active on.
func (s *Server) termDisown(r *http.Request, q request) (any, error) {
	if s.bearer(r) {
		return nil, fail(http.StatusForbidden, "terminals are sized only from the Agent Desk app")
	}
	a, err := s.termTarget(q.Key, q.Shell)
	if err != nil {
		return nil, err
	}
	return ok(s.engine.disownTerm(r.Context(), a))
}
