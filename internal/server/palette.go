package server

import (
	"net/http"
	"sync"
	"time"

	"agentdesk/internal/agents"
	"agentdesk/internal/screen"
)

// Each terminal's palette (the user's Rex theme colours) is read once a
// minute, not on every frame.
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

func paletteFor(a agents.Agent) screen.Palette {
	palettes.Lock()
	c, ok := palettes.m[a.BlockID]
	forgetStalePalettesLocked()
	palettes.Unlock()
	if ok && time.Since(c.at) < paletteTTL {
		return c.p
	}
	vt, err := agents.FormatVT(a, true)
	if err != nil {
		return c.p // keep the last one; unknown colours fall back to xterm
	}
	p := screen.ParsePalette(vt)
	palettes.Lock()
	palettes.m[a.BlockID] = cachedPalette{p: p, at: time.Now()}
	palettes.Unlock()
	return p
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

// termResize fits a shell to the panel: cols and rows from the view.
func (s *Server) termResize(r *http.Request, q request) (any, error) {
	if s.bearer(r) {
		return nil, fail(http.StatusForbidden, "terminals are sized only from the Agent Desk app")
	}
	a, found := s.engine.shellFor(q.Shell)
	if !found {
		return nil, fail(http.StatusNotFound, "that terminal is closed")
	}
	cols, rows := min(max(q.Cols, minCols), maxCols), min(max(q.Rows, minRows), maxRows)
	return ok(agents.Resize(a, cols, rows))
}
