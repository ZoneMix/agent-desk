package server

import (
	"context"
	"sync"

	"agentdesk/internal/agents"
	"agentdesk/internal/rexstream"
	"agentdesk/internal/screen"
)

// vtSeedArgs mirrors rexstream's Ghostty VT formatter flags so any VT emulator
// (SwiftTerm or ghostty-web) starts with exact screen, scrollback, cursor, and modes.
var vtSeedArgs = map[string]any{
	"format": "vt", "extra_cursor": true, "extra_modes": true, "extra_palette": true,
	"extra_scrolling_region": true, "extra_charsets": true, "extra_style": true,
	"extra_tabstops": true, "extra_keyboard": true, "extra_kitty_keyboard": true,
	"extra_protection": true, "extra_hyperlink": true, "extra_pwd": true,
}

type vtTheme struct {
	BG      string   `json:"bg,omitempty"`
	FG      string   `json:"fg,omitempty"`
	Palette []string `json:"palette,omitempty"`
}

// vtEvent is one raw VT update delivered to /api/term/ws subscribers.
type vtEvent struct {
	Init    bool
	Cols    int
	Rows    int
	Owned   bool
	Theme   *vtTheme
	Output  []byte
	Resized bool
	Ended   bool
	Reason  string
}

func themeFromPalette(p screen.Palette) vtTheme {
	pal := make([]string, 16)
	for i := range 16 {
		pal[i] = p.Color(i)
	}
	return vtTheme{BG: p.Color(0), FG: p.Color(7), Palette: pal}
}

// streamClient returns a dedicated read-only rexstream.Client for raw VT data
// streams so VT WebSocket watchers never contend with SSE watchers for Rex's
// single-stream-per-client-per-block slot.
func (b *rexBridge) streamClient(ctx context.Context) (*rexstream.Client, rexstream.Address, error) {
	_, addr, err := b.client(ctx)
	if err != nil {
		return nil, rexstream.Address{}, err
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil, rexstream.Address{}, errBridgeClosed
	}
	if b.sc != nil {
		select {
		case <-b.sc.Done():
			b.sc = nil
			b.scAttached = map[string]bool{}
		default:
			sc := b.sc
			b.mu.Unlock()
			return sc, addr, nil
		}
	}
	b.mu.Unlock()

	dialCtx, cancel := context.WithTimeout(ctx, rexDialTimeout)
	sc, err := rexstream.Dial(dialCtx, addr, rexstream.ClientInfo{Kind: "other", Name: "agent-desk-vt"})
	cancel()
	if err != nil {
		return nil, rexstream.Address{}, errRexUnavailable
	}

	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		_ = sc.Close()
		return nil, rexstream.Address{}, errBridgeClosed
	}
	if b.sc != nil {
		select {
		case <-b.sc.Done():
			b.sc = nil
			b.scAttached = map[string]bool{}
		default:
			existing := b.sc
			b.mu.Unlock()
			_ = sc.Close()
			return existing, addr, nil
		}
	}
	b.sc = sc
	b.scAttached = map[string]bool{}
	b.mu.Unlock()

	go drainClientEvents(sc)
	return sc, addr, nil
}

func (b *rexBridge) ensureStreamAttached(ctx context.Context, sc *rexstream.Client, sid string) error {
	b.mu.Lock()
	if b.sc == sc && b.scAttached[sid] {
		b.mu.Unlock()
		return nil
	}
	b.mu.Unlock()

	callCtx, cancel := context.WithTimeout(ctx, rexCallTimeout)
	defer cancel()
	if _, err := sc.Attach(callCtx, sid); err != nil {
		if isRexGone(err) {
			return errBlockGone
		}
		return err
	}
	b.mu.Lock()
	if b.sc == sc {
		b.scAttached[sid] = true
	}
	b.mu.Unlock()
	return nil
}

// SubscribeVT attaches a WebSocket consumer to a shared per-block raw VT stream.
// The first event on ch is always an Init event carrying size, ownership, theme,
// and the full Ghostty VT seed; subsequent events carry live output, resize,
// theme, or ended notifications.
func (b *rexBridge) SubscribeVT(ctx context.Context, a agents.Agent, isShell bool) (<-chan vtEvent, <-chan struct{}, func(), error) {
	ctrl, _, err := b.client(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	sc, addr, err := b.streamClient(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	sid, err := b.resolveSession(ctx, ctrl, a.SessionID)
	if err != nil {
		if isRexGone(err) {
			return nil, nil, nil, errBlockGone
		}
		return nil, nil, nil, err
	}
	if err := b.ensureStreamAttached(ctx, sc, sid); err != nil {
		return nil, nil, nil, err
	}

	b.cancelPendingDisown(a.BlockID)
	ch := make(chan vtEvent, 64)
	var (
		w      *vtWatcher
		joined bool
	)

	for {
		b.mu.Lock()
		if b.closed {
			b.mu.Unlock()
			return nil, nil, nil, errBridgeClosed
		}
		if existing, ok := b.vtWatchers[a.BlockID]; ok {
			w = existing
			w.addSub(ch)
			joined = true
			b.mu.Unlock()
			break
		}
		if waitCh, ok := b.vtClosing[a.BlockID]; ok {
			b.mu.Unlock()
			select {
			case <-waitCh:
				continue
			case <-ctx.Done():
				return nil, nil, nil, ctx.Err()
			}
		}
		w = newVTWatcher(b, ctrl, sc, addr, sid, a, isShell)
		w.addSub(ch)
		b.vtWatchers[a.BlockID] = w
		b.mu.Unlock()
		go w.run()
		break
	}

	if joined {
		// Joining an already-live watcher: fetch a fresh VT seed so the new
		// emulator starts cleanly without missing scrollback or modes.
		go w.seedSingle(ctx, ch)
	}

	var once sync.Once
	unsub := func() {
		once.Do(func() {
			b.unsubscribeVT(w, ch)
		})
	}
	return ch, w.done, unsub, nil
}

func (b *rexBridge) unsubscribeVT(w *vtWatcher, ch chan vtEvent) {
	b.mu.Lock()
	remaining := w.removeSub(ch)
	shouldStop := false
	if remaining == 0 && b.vtWatchers[w.a.BlockID] == w {
		delete(b.vtWatchers, w.a.BlockID)
		b.vtClosing[w.a.BlockID] = w.done
		shouldStop = true
	}
	b.mu.Unlock()
	if shouldStop {
		w.stop()
		if !w.isShell {
			b.scheduleDisown(w.a)
		}
	}
}

type vtWatcher struct {
	b       *rexBridge
	ctrl    *rexstream.Client // owns blocks; its ID determines Owned
	sc      *rexstream.Client // dedicated read-only stream client
	addr    rexstream.Address
	sid     string
	a       agents.Agent
	isShell bool

	mu       sync.Mutex
	subs     map[chan vtEvent]struct{}
	cols     int
	rows     int
	owner    string
	stopCh   chan struct{}
	stopOnce sync.Once
	done     chan struct{}
}

func newVTWatcher(b *rexBridge, ctrl, sc *rexstream.Client, addr rexstream.Address, sid string, a agents.Agent, isShell bool) *vtWatcher {
	return &vtWatcher{
		b:       b,
		ctrl:    ctrl,
		sc:      sc,
		addr:    addr,
		sid:     sid,
		a:       a,
		isShell: isShell,
		subs:    map[chan vtEvent]struct{}{},
		stopCh:  make(chan struct{}),
		done:    make(chan struct{}),
	}
}

func (w *vtWatcher) addSub(ch chan vtEvent) {
	w.mu.Lock()
	w.subs[ch] = struct{}{}
	w.mu.Unlock()
}

func (w *vtWatcher) removeSub(ch chan vtEvent) int {
	w.mu.Lock()
	delete(w.subs, ch)
	n := len(w.subs)
	w.mu.Unlock()
	return n
}

func (w *vtWatcher) stop() {
	w.stopOnce.Do(func() { close(w.stopCh) })
}

func (w *vtWatcher) ownedByDesk(owner string) bool {
	return w.ctrl != nil && w.ctrl.ID() != "" && owner == w.ctrl.ID()
}

func (w *vtWatcher) broadcast(ev vtEvent) {
	w.mu.Lock()
	subs := make([]chan vtEvent, 0, len(w.subs))
	for ch := range w.subs {
		subs = append(subs, ch)
	}
	w.mu.Unlock()

	for _, ch := range subs {
		select {
		case ch <- ev:
		default:
			// Slow consumer: drop oldest non-init event if possible, else skip.
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- ev:
			default:
			}
		}
	}
}

func (w *vtWatcher) seedSingle(ctx context.Context, ch chan vtEvent) {
	callCtx, cancel := context.WithTimeout(ctx, rexCallTimeout)
	defer cancel()
	vt, err := w.ctrl.FormatAll(callCtx, w.sid, w.a.BlockID, vtSeedArgs, rexMaxFormatBytes)
	if err != nil {
		return
	}
	sz, _ := w.ctrl.TermSize(callCtx, w.sid, w.a.BlockID)
	p := screen.ParsePalette(vt)
	if len(p) > 0 {
		storePaletteFor(w.a.BlockID, p)
	} else {
		p = w.b.paletteWithClient(callCtx, w.ctrl, w.sid, w.a)
	}
	theme := themeFromPalette(p)
	ev := vtEvent{
		Init:   true,
		Cols:   sz.Columns,
		Rows:   sz.Rows,
		Owned:  w.ownedByDesk(sz.Owner),
		Theme:  &theme,
		Output: []byte(vt),
	}
	select {
	case ch <- ev:
	case <-w.done:
	case <-ctx.Done():
	}
}

func (w *vtWatcher) run() {
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		select {
		case <-w.stopCh:
			cancel()
		case <-w.sc.Done():
			cancel()
		case <-w.ctrl.Done():
			cancel()
		case <-ctx.Done():
		}
	}()

	var (
		feed        *rexstream.Feed
		closeOnce   sync.Once
		closeFeedFn = func() {
			closeOnce.Do(func() {
				if feed != nil {
					_ = feed.Close()
				}
			})
		}
	)
	defer func() {
		cancel()
		closeFeedFn()
		w.b.mu.Lock()
		if w.b.vtWatchers[w.a.BlockID] == w {
			delete(w.b.vtWatchers, w.a.BlockID)
		}
		if w.b.vtClosing[w.a.BlockID] == w.done {
			delete(w.b.vtClosing, w.a.BlockID)
		}
		w.b.mu.Unlock()
		close(w.done)
	}()

	f, err := rexstream.Follow(ctx, w.sc, w.addr, w.sid, w.a.BlockID)
	if err != nil {
		if isRexGone(err) {
			w.broadcast(vtEvent{Ended: true, Reason: "block closed"})
		}
		return
	}
	feed = f
	go func() {
		<-ctx.Done()
		closeFeedFn()
	}()

	owner := ""
	if f.Size.Owner != nil {
		owner = *f.Size.Owner
	}
	cols, rows := f.Size.Cols, f.Size.Rows
	if cols == 0 || rows == 0 {
		if sz, serr := w.ctrl.TermSize(ctx, w.sid, w.a.BlockID); serr == nil {
			cols, rows, owner = sz.Columns, sz.Rows, sz.Owner
		}
	}
	p := screen.ParsePalette(f.Seed)
	if len(p) > 0 {
		storePaletteFor(w.a.BlockID, p)
	} else {
		p = w.b.paletteWithClient(ctx, w.ctrl, w.sid, w.a)
	}
	theme := themeFromPalette(p)
	w.mu.Lock()
	w.cols, w.rows, w.owner = cols, rows, owner
	w.mu.Unlock()

	w.broadcast(vtEvent{
		Init:   true,
		Cols:   cols,
		Rows:   rows,
		Owned:  w.ownedByDesk(owner),
		Theme:  &theme,
		Output: []byte(f.Seed),
	})

	for {
		select {
		case <-ctx.Done():
			return
		case pieces, ok := <-f.Pieces:
			if !ok {
				if isRexGone(f.Err()) {
					w.broadcast(vtEvent{Ended: true, Reason: "block closed"})
				}
				return
			}
			w.handlePieces(ctx, pieces)
		}
	}
}

func (w *vtWatcher) handlePieces(ctx context.Context, pieces []rexstream.Piece) {
	var out []byte
	flushOut := func() {
		if len(out) == 0 {
			return
		}
		cp := make([]byte, len(out))
		copy(cp, out)
		out = out[:0]
		w.broadcast(vtEvent{Output: cp})
	}
	for _, p := range pieces {
		if p.Msg == nil {
			if len(p.Output) > 0 {
				out = append(out, p.Output...)
			}
			continue
		}
		flushOut()
		switch p.Msg.Type {
		case rexstream.MsgResize:
			if r, err := p.Msg.Resize(); err == nil {
				owner := ""
				if r.Owner != nil {
					owner = *r.Owner
				}
				w.mu.Lock()
				w.cols, w.rows, w.owner = r.Cols, r.Rows, owner
				w.mu.Unlock()
				w.broadcast(vtEvent{
					Resized: true,
					Cols:    r.Cols,
					Rows:    r.Rows,
					Owned:   w.ownedByDesk(owner),
				})
			}
		case rexstream.MsgTheme:
			invalidatePalette(w.a.BlockID)
			pal := w.b.paletteWithClient(ctx, w.ctrl, w.sid, w.a)
			theme := themeFromPalette(pal)
			w.broadcast(vtEvent{Theme: &theme})
		}
	}
	flushOut()
}
