package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"agentdesk/internal/agents"
	"agentdesk/internal/rexstream"
	"agentdesk/internal/screen"
)

const (
	rexDialTimeout    = 3 * time.Second
	rexCallTimeout    = 5 * time.Second
	rexFailBackoff    = 500 * time.Millisecond
	rexMaxFormatBytes = 16 << 20
	rexFrameInterval  = 16 * time.Millisecond // ~60fps ceiling for live push
	rexFrameCoalesce  = 4 * time.Millisecond  // coalesce multi-chunk bursts without perceptible lag
	rexIdleRefresh    = 5 * time.Second       // safety refresh for external cursor/style changes
	rexDisownGrace    = 400 * time.Millisecond
)

var (
	errRexUnavailable = errors.New("rex stream bridge unavailable")
	errBlockGone      = errors.New("terminal block is closed")
	errBridgeClosed   = errors.New("rex bridge closed")
)

// termFrame is a rendered snapshot of a Rex terminal pane sent over /api/term
// and pushed incrementally over /api/term/stream.
type termFrame struct {
	Hash   string         `json:"hash"`
	Cols   int            `json:"cols"`
	Rows   int            `json:"rows"`
	Owned  bool           `json:"owned"`
	Owner  string         `json:"owner,omitempty"`
	BG     string         `json:"bg,omitempty"`
	FG     string         `json:"fg,omitempty"`
	Cursor screen.Cursor  `json:"cursor"`
	Lines  [][]screen.Run `json:"lines"`
}

type termEvent struct {
	Frame  *termFrame
	Ended  bool
	Reason string
}

// rexBridge keeps one persistent rexstream control connection, per-block input
// pipelines, pane ownership state, and fanned-out terminal data watchers so
// every live Rex view runs over the Rex socket instead of spawning CLI processes.
type rexBridge struct {
	mu            sync.Mutex
	closed        bool
	addr          rexstream.Address
	hasAddr       bool
	c             *rexstream.Client
	sc            *rexstream.Client // dedicated read-only stream client for raw VT WebSockets
	scAttached    map[string]bool
	lastFail      time.Time
	attached      map[string]bool
	sessions      map[string]string // session label -> session_id
	inputs        map[string]*blockInput
	owned         map[string]string // blockID -> sessionID
	watchers      map[string]*blockWatcher
	closing       map[string]chan struct{}
	vtWatchers    map[string]*vtWatcher
	vtClosing     map[string]chan struct{}
	pendingDisown map[string]*time.Timer
}

func newRexBridge() *rexBridge {
	return &rexBridge{
		scAttached:    map[string]bool{},
		attached:      map[string]bool{},
		sessions:      map[string]string{},
		inputs:        map[string]*blockInput{},
		owned:         map[string]string{},
		watchers:      map[string]*blockWatcher{},
		closing:       map[string]chan struct{}{},
		vtWatchers:    map[string]*vtWatcher{},
		vtClosing:     map[string]chan struct{}{},
		pendingDisown: map[string]*time.Timer{},
	}
}

// Close stops all live watchers, releases any blocks Agent Desk still owns so
// Rex.app immediately regains its native sizes, and closes the control socket.
func (b *rexBridge) Close() {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.closed = true
	for block, t := range b.pendingDisown {
		t.Stop()
		delete(b.pendingDisown, block)
	}
	watchers := make([]*blockWatcher, 0, len(b.watchers))
	for block, w := range b.watchers {
		watchers = append(watchers, w)
		delete(b.watchers, block)
	}
	vtWatchers := make([]*vtWatcher, 0, len(b.vtWatchers))
	for block, w := range b.vtWatchers {
		vtWatchers = append(vtWatchers, w)
		delete(b.vtWatchers, block)
	}
	c := b.c
	sc := b.sc
	owned := make(map[string]string, len(b.owned))
	for block, sid := range b.owned {
		owned[block] = sid
		delete(b.owned, block)
	}
	b.c = nil
	b.sc = nil
	b.mu.Unlock()

	for _, w := range watchers {
		w.stop()
	}
	for _, w := range vtWatchers {
		w.stop()
	}
	if sc != nil {
		_ = sc.Close()
	}
	if c != nil {
		if len(owned) > 0 {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			for block, sid := range owned {
				_, _ = c.Disown(ctx, sid, []string{block})
			}
			cancel()
		}
		_ = c.Close()
	}
}

func (b *rexBridge) client(ctx context.Context) (*rexstream.Client, rexstream.Address, error) {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil, rexstream.Address{}, errBridgeClosed
	}
	if b.c != nil {
		select {
		case <-b.c.Done():
			b.resetClientLocked(b.c)
		default:
			c, addr := b.c, b.addr
			b.mu.Unlock()
			return c, addr, nil
		}
	}
	if !b.lastFail.IsZero() && time.Since(b.lastFail) < rexFailBackoff {
		b.mu.Unlock()
		return nil, rexstream.Address{}, errRexUnavailable
	}
	cachedAddr, hasAddr := b.addr, b.hasAddr
	b.mu.Unlock()

	addr := cachedAddr
	if !hasAddr {
		var err error
		addr, err = discoverRexAddress(ctx)
		if err != nil {
			b.noteFail()
			return nil, rexstream.Address{}, errRexUnavailable
		}
	}
	c, err := dialRexClient(ctx, addr)
	if err != nil && hasAddr {
		if nextAddr, derr := discoverRexAddress(ctx); derr == nil && nextAddr != addr {
			addr = nextAddr
			c, err = dialRexClient(ctx, addr)
		}
	}
	if err != nil {
		b.noteFail()
		return nil, rexstream.Address{}, errRexUnavailable
	}

	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		_ = c.Close()
		return nil, rexstream.Address{}, errBridgeClosed
	}
	if b.c != nil {
		select {
		case <-b.c.Done():
			b.resetClientLocked(b.c)
		default:
			existing, existingAddr := b.c, b.addr
			b.mu.Unlock()
			_ = c.Close()
			return existing, existingAddr, nil
		}
	}
	b.c = c
	b.addr = addr
	b.hasAddr = true
	b.lastFail = time.Time{}
	b.mu.Unlock()

	go drainClientEvents(c)
	return c, addr, nil
}

func (b *rexBridge) noteFail() {
	b.mu.Lock()
	b.lastFail = time.Now()
	b.hasAddr = false
	b.mu.Unlock()
}

func (b *rexBridge) invalidateClient(c *rexstream.Client) {
	b.mu.Lock()
	if b.c == c {
		b.resetClientLocked(c)
	}
	b.mu.Unlock()
}

func (b *rexBridge) resetClientLocked(c *rexstream.Client) {
	if b.c != c {
		return
	}
	b.c = nil
	b.attached = map[string]bool{}
	b.sessions = map[string]string{}
	b.inputs = map[string]*blockInput{}
	b.owned = map[string]string{}
}

func dialRexClient(ctx context.Context, addr rexstream.Address) (*rexstream.Client, error) {
	dialCtx, cancel := context.WithTimeout(ctx, rexDialTimeout)
	defer cancel()
	return rexstream.Dial(dialCtx, addr, rexstream.ClientInfo{Kind: "other", Name: "agent-desk"})
}

func drainClientEvents(c *rexstream.Client) {
	for range c.Events() {
	}
}

func discoverRexAddress(ctx context.Context) (rexstream.Address, error) {
	if addr, err := rexstream.AddressFromEnv(); err == nil {
		return addr, nil
	}
	cmdCtx, cancel := context.WithTimeout(ctx, rexDialTimeout)
	defer cancel()
	cmd := exec.CommandContext(cmdCtx, agents.RexBin(), "server", "status", "--json")
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return rexstream.Address{}, err
	}
	var status struct {
		Endpoint string `json:"endpoint"`
	}
	if err := json.Unmarshal(out.Bytes(), &status); err != nil || strings.TrimSpace(status.Endpoint) == "" {
		return rexstream.Address{}, errors.New("missing rex endpoint")
	}
	return rexstream.ParseAddress(status.Endpoint)
}

func (b *rexBridge) resolveSession(ctx context.Context, c *rexstream.Client, sessionRef string) (string, error) {
	if strings.HasPrefix(sessionRef, "session:") {
		return sessionRef, nil
	}
	if sessionRef == "" {
		return "", errors.New("missing rex session")
	}
	b.mu.Lock()
	if sid, ok := b.sessions[sessionRef]; ok && b.c == c {
		b.mu.Unlock()
		return sid, nil
	}
	b.mu.Unlock()

	callCtx, cancel := context.WithTimeout(ctx, rexCallTimeout)
	defer cancel()
	var res struct {
		Sessions []struct {
			SessionID string `json:"session_id"`
			Label     string `json:"label"`
		} `json:"sessions"`
	}
	if err := c.Call(callCtx, "session.list", map[string]any{}, &res); err != nil {
		return "", err
	}
	b.mu.Lock()
	if b.c == c {
		for _, s := range res.Sessions {
			if s.Label != "" && s.SessionID != "" {
				b.sessions[s.Label] = s.SessionID
			}
		}
	}
	sid := b.sessions[sessionRef]
	b.mu.Unlock()
	if sid == "" {
		return "", fmt.Errorf("rex session %q not found", sessionRef)
	}
	return sid, nil
}

func (b *rexBridge) ensureAttached(ctx context.Context, c *rexstream.Client, sid string) error {
	b.mu.Lock()
	if b.c == c && b.attached[sid] {
		b.mu.Unlock()
		return nil
	}
	b.mu.Unlock()

	callCtx, cancel := context.WithTimeout(ctx, rexCallTimeout)
	defer cancel()
	if _, err := c.Attach(callCtx, sid); err != nil {
		if isRexGone(err) {
			return errBlockGone
		}
		return err
	}
	b.mu.Lock()
	if b.c == c {
		b.attached[sid] = true
	}
	b.mu.Unlock()
	return nil
}

func isRexGone(err error) bool {
	var ae *rexstream.APIError
	if errors.As(err, &ae) {
		switch ae.Code {
		case "not_found", "block_not_found", "session_not_found":
			return true
		}
		if ae.Status == 404 {
			return true
		}
	}
	var ce *rexstream.CloseError
	if errors.As(err, &ce) && ce.Code == rexstream.CloseBlockClosed {
		return true
	}
	return false
}

func (b *rexBridge) captureWithClient(ctx context.Context, c *rexstream.Client, sid string, a agents.Agent) (termFrame, error) {
	callCtx, cancel := context.WithTimeout(ctx, rexCallTimeout)
	defer cancel()

	var (
		wg      sync.WaitGroup
		htmlOut string
		htmlErr error
		vtOut   string
		sz      rexstream.Size
		szErr   error
	)
	wg.Add(3)
	go func() {
		defer wg.Done()
		htmlOut, htmlErr = c.FormatAll(callCtx, sid, a.BlockID, map[string]any{"format": "html"}, rexMaxFormatBytes)
	}()
	go func() {
		defer wg.Done()
		vtOut, _ = c.FormatAll(callCtx, sid, a.BlockID, map[string]any{"format": "vt", "extra_cursor": true, "extra_modes": true}, rexMaxFormatBytes)
	}()
	go func() {
		defer wg.Done()
		sz, szErr = c.TermSize(callCtx, sid, a.BlockID)
	}()
	wg.Wait()

	if htmlErr != nil {
		if isRexGone(htmlErr) {
			return termFrame{}, errBlockGone
		}
		var ae *rexstream.APIError
		if !errors.As(htmlErr, &ae) {
			b.invalidateClient(c)
		}
		return termFrame{}, htmlErr
	}
	if szErr != nil {
		sz = rexstream.Size{}
	}
	p := b.paletteWithClient(callCtx, c, sid, a)
	return buildTermFrame(htmlOut, vtOut, sz.Columns, sz.Rows, sz.Owner, c.ID(), p), nil
}

func (b *rexBridge) CaptureFrame(ctx context.Context, a agents.Agent) (termFrame, error) {
	c, _, err := b.client(ctx)
	if err != nil {
		return termFrame{}, err
	}
	sid, err := b.resolveSession(ctx, c, a.SessionID)
	if err != nil {
		if isRexGone(err) {
			return termFrame{}, errBlockGone
		}
		return termFrame{}, err
	}
	return b.captureWithClient(ctx, c, sid, a)
}

func (b *rexBridge) paletteWithClient(ctx context.Context, c *rexstream.Client, sid string, a agents.Agent) screen.Palette {
	if p, ok := cachedPaletteFor(a.BlockID); ok {
		return p
	}
	vt, err := c.FormatAll(ctx, sid, a.BlockID, map[string]any{"format": "vt", "extra_palette": true}, rexMaxFormatBytes)
	if err != nil {
		return lastPaletteFor(a.BlockID)
	}
	return storePaletteFor(a.BlockID, screen.ParsePalette(vt))
}

func buildTermFrame(capture, vt string, cols, rows int, owner, selfID string, p screen.Palette) termFrame {
	cur := screen.Cursor{}
	if vt != "" {
		cur = screen.ParseCursor(vt)
	}
	owned := selfID != "" && owner == selfID
	h := fnv.New64a()
	_, _ = fmt.Fprintf(h, "%s|%d,%d,%t|%d,%d,%t", capture, cur.Row, cur.Col, cur.Visible, cols, rows, owned)
	hash := strconv.FormatUint(h.Sum64(), 36)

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
	return termFrame{
		Hash:   hash,
		Cols:   cols,
		Rows:   rows,
		Owned:  owned,
		Owner:  owner,
		BG:     p.Color(0),
		FG:     p.Color(7),
		Cursor: cur,
		Lines:  lines,
	}
}
