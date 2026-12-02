package server

import (
	"context"
	"errors"
	"sync"
	"time"

	"agentdesk/internal/agents"
	"agentdesk/internal/rexstream"
)

// Subscribe attaches an SSE consumer to a shared per-block rexstream watcher.
// At most one Rex data stream is open per block across all browser tabs.
// The returned done channel closes if the underlying watcher stops.
func (b *rexBridge) Subscribe(ctx context.Context, a agents.Agent, isShell bool) (<-chan termEvent, <-chan struct{}, func(), error) {
	c, addr, err := b.client(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	sid, err := b.resolveSession(ctx, c, a.SessionID)
	if err != nil {
		if isRexGone(err) {
			return nil, nil, nil, errBlockGone
		}
		return nil, nil, nil, err
	}
	if err := b.ensureAttached(ctx, c, sid); err != nil {
		return nil, nil, nil, err
	}

	b.cancelPendingDisown(a.BlockID)
	ch := make(chan termEvent, 8)
	var w *blockWatcher
	var initial *termFrame

	for {
		b.mu.Lock()
		if b.closed {
			b.mu.Unlock()
			return nil, nil, nil, errBridgeClosed
		}
		if existing, ok := b.watchers[a.BlockID]; ok {
			w = existing
			initial = w.addSub(ch)
			b.mu.Unlock()
			break
		}
		if waitCh, ok := b.closing[a.BlockID]; ok {
			b.mu.Unlock()
			select {
			case <-waitCh:
				continue
			case <-ctx.Done():
				return nil, nil, nil, ctx.Err()
			}
		}
		w = newBlockWatcher(b, c, addr, sid, a, isShell)
		w.addSub(ch)
		b.watchers[a.BlockID] = w
		b.mu.Unlock()
		go w.run()
		break
	}

	if initial != nil {
		cp := *initial
		ch <- termEvent{Frame: &cp}
	}

	var once sync.Once
	unsub := func() {
		once.Do(func() {
			b.unsubscribe(w, ch)
		})
	}
	return ch, w.done, unsub, nil
}

func (b *rexBridge) unsubscribe(w *blockWatcher, ch chan termEvent) {
	b.mu.Lock()
	remaining := w.removeSub(ch)
	shouldStop := false
	if remaining == 0 && b.watchers[w.a.BlockID] == w {
		delete(b.watchers, w.a.BlockID)
		b.closing[w.a.BlockID] = w.done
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

type blockWatcher struct {
	b       *rexBridge
	c       *rexstream.Client
	addr    rexstream.Address
	sid     string
	a       agents.Agent
	isShell bool

	mu       sync.Mutex
	subs     map[chan termEvent]struct{}
	last     *termFrame
	lastHash string

	dirty    chan struct{}
	stopCh   chan struct{}
	stopOnce sync.Once
	done     chan struct{}
}

func newBlockWatcher(b *rexBridge, c *rexstream.Client, addr rexstream.Address, sid string, a agents.Agent, isShell bool) *blockWatcher {
	return &blockWatcher{
		b:       b,
		c:       c,
		addr:    addr,
		sid:     sid,
		a:       a,
		isShell: isShell,
		subs:    map[chan termEvent]struct{}{},
		dirty:   make(chan struct{}, 1),
		stopCh:  make(chan struct{}),
		done:    make(chan struct{}),
	}
}

func (w *blockWatcher) addSub(ch chan termEvent) *termFrame {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.subs[ch] = struct{}{}
	return w.last
}

func (w *blockWatcher) removeSub(ch chan termEvent) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.subs, ch)
	return len(w.subs)
}

func (w *blockWatcher) poke() {
	select {
	case w.dirty <- struct{}{}:
	default:
	}
}

func (w *blockWatcher) stop() {
	w.stopOnce.Do(func() { close(w.stopCh) })
}

func (w *blockWatcher) broadcast(ev termEvent) {
	w.mu.Lock()
	if ev.Frame != nil {
		cp := *ev.Frame
		w.last = &cp
		w.lastHash = ev.Frame.Hash
	}
	subs := make([]chan termEvent, 0, len(w.subs))
	for ch := range w.subs {
		subs = append(subs, ch)
	}
	w.mu.Unlock()

	for _, ch := range subs {
		select {
		case ch <- ev:
		default:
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

func (w *blockWatcher) run() {
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		select {
		case <-w.stopCh:
			cancel()
		case <-w.c.Done():
			cancel()
		case <-ctx.Done():
		}
	}()

	var (
		st          *rexstream.Stream
		closeStOnce sync.Once
	)
	closeStream := func() {
		closeStOnce.Do(func() {
			if st != nil {
				_ = st.Close()
			}
		})
	}
	defer func() {
		cancel()
		closeStream()
		w.b.mu.Lock()
		if w.b.watchers[w.a.BlockID] == w {
			delete(w.b.watchers, w.a.BlockID)
		}
		if w.b.closing[w.a.BlockID] == w.done {
			delete(w.b.closing, w.a.BlockID)
		}
		w.b.mu.Unlock()
		close(w.done)
	}()

	if f, err := w.b.captureWithClient(ctx, w.c, w.sid, w.a); err == nil {
		w.broadcast(termEvent{Frame: &f})
	} else if errors.Is(err, errBlockGone) {
		w.broadcast(termEvent{Ended: true, Reason: "block closed"})
		return
	}

	ticket, err := w.c.Ticket(ctx, w.sid, w.a.BlockID)
	if err != nil {
		if isRexGone(err) {
			w.broadcast(termEvent{Ended: true, Reason: "block closed"})
		}
		return
	}
	st, err = rexstream.OpenStream(ctx, w.addr, ticket)
	if err != nil {
		if isRexGone(err) {
			w.broadcast(termEvent{Ended: true, Reason: "block closed"})
		}
		return
	}

	streamEnded := make(chan error, 1)
	go w.readStream(ctx, st, closeStream, streamEnded)

	w.pumpFrames(ctx, streamEnded)
}

func (w *blockWatcher) readStream(ctx context.Context, st *rexstream.Stream, closeStream func(), streamEnded chan<- error) {
	go func() {
		<-ctx.Done()
		closeStream()
	}()
	seeded := false
	for {
		pieces, err := st.Next()
		if err != nil {
			if ctx.Err() != nil {
				streamEnded <- ctx.Err()
				return
			}
			var ce *rexstream.CloseError
			if errors.As(err, &ce) && ce.Code == rexstream.CloseBlockClosed {
				streamEnded <- errBlockGone
				return
			}
			resCtx, cancel := context.WithTimeout(ctx, rexDialTimeout)
			rerr := st.Resume(resCtx)
			cancel()
			if rerr != nil {
				streamEnded <- err
				return
			}
			w.poke()
			continue
		}
		for _, p := range pieces {
			if p.Msg != nil {
				switch p.Msg.Type {
				case rexstream.MsgResize:
					seeded = true
					w.poke()
				case rexstream.MsgTheme:
					invalidatePalette(w.a.BlockID)
					if seeded {
						w.poke()
					}
				case rexstream.MsgChildExited:
					w.poke()
				}
			} else if seeded && len(p.Output) > 0 {
				w.poke()
			}
		}
	}
}

func (w *blockWatcher) pumpFrames(ctx context.Context, streamEnded <-chan error) {
	idle := time.NewTicker(rexIdleRefresh)
	defer idle.Stop()
	var (
		timer       *time.Timer
		timerCh     <-chan time.Time
		lastCapture = time.Now()
	)
	stopTimer := func() {
		if timer != nil {
			timer.Stop()
			timer = nil
			timerCh = nil
		}
	}
	defer stopTimer()

	captureNow := func() bool {
		stopTimer()
		lastCapture = time.Now()
		f, err := w.b.captureWithClient(ctx, w.c, w.sid, w.a)
		if err != nil {
			if errors.Is(err, errBlockGone) {
				w.broadcast(termEvent{Ended: true, Reason: "block closed"})
				return false
			}
			return true
		}
		w.mu.Lock()
		same := f.Hash == w.lastHash
		w.mu.Unlock()
		if !same {
			w.broadcast(termEvent{Frame: &f})
		}
		return true
	}

	for {
		select {
		case <-ctx.Done():
			return
		case err := <-streamEnded:
			if errors.Is(err, errBlockGone) {
				w.broadcast(termEvent{Ended: true, Reason: "block closed"})
			}
			return
		case <-w.dirty:
			if timer != nil {
				continue
			}
			wait := rexFrameCoalesce
			if since := time.Since(lastCapture); since < rexFrameInterval {
				if rem := rexFrameInterval - since; rem > wait {
					wait = rem
				}
			}
			timer = time.NewTimer(wait)
			timerCh = timer.C
		case <-timerCh:
			if !captureNow() {
				return
			}
		case <-idle.C:
			if !captureNow() {
				return
			}
		}
	}
}
