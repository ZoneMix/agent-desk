package server

import (
	"context"
	"errors"
	"sync"
	"time"

	"agentdesk/internal/agents"
	"agentdesk/internal/rexstream"
)

// blockInput serializes writes to one Rex block in FIFO order with zero
// batching delay on the first keystroke, coalescing concurrent writes while a
// write is in flight and returning each batch's exact error to its callers.
type blockInput struct {
	c       *rexstream.Client
	sid     string
	blockID string

	mu      sync.Mutex
	pending []byte
	waiters []chan error
	busy    bool
}

func (bi *blockInput) send(ctx context.Context, text string) error {
	ch := make(chan error, 1)
	bi.mu.Lock()
	bi.pending = append(bi.pending, text...)
	bi.waiters = append(bi.waiters, ch)
	if !bi.busy {
		bi.busy = true
		go bi.drain()
	}
	bi.mu.Unlock()
	select {
	case err := <-ch:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (bi *blockInput) drain() {
	for {
		bi.mu.Lock()
		if len(bi.pending) == 0 {
			bi.busy = false
			bi.mu.Unlock()
			return
		}
		data := string(bi.pending)
		bi.pending = bi.pending[:0]
		waiters := bi.waiters
		bi.waiters = nil
		bi.mu.Unlock()

		wCtx, cancel := context.WithTimeout(context.Background(), rexCallTimeout)
		err := bi.c.Write(wCtx, bi.sid, bi.blockID, data)
		cancel()
		for _, ch := range waiters {
			ch <- err
		}
	}
}

func (b *rexBridge) Type(ctx context.Context, a agents.Agent, text string) error {
	c, _, err := b.client(ctx)
	if err != nil {
		return err
	}
	sid, err := b.resolveSession(ctx, c, a.SessionID)
	if err != nil {
		return err
	}
	b.mu.Lock()
	bi, ok := b.inputs[a.BlockID]
	if !ok || bi.c != c || bi.sid != sid {
		bi = &blockInput{c: c, sid: sid, blockID: a.BlockID}
		if b.c == c {
			b.inputs[a.BlockID] = bi
		}
	}
	b.mu.Unlock()
	if err := bi.send(ctx, text); err != nil {
		var ae *rexstream.APIError
		if !errors.As(err, &ae) {
			b.invalidateClient(c)
		}
		return err
	}
	return nil
}

func (b *rexBridge) Resize(ctx context.Context, a agents.Agent, cols, rows int, takeOwn bool) (bool, error) {
	c, _, err := b.client(ctx)
	if err != nil {
		return false, err
	}
	sid, err := b.resolveSession(ctx, c, a.SessionID)
	if err != nil {
		return false, err
	}
	if err := b.ensureAttached(ctx, c, sid); err != nil {
		return false, err
	}
	b.cancelPendingDisown(a.BlockID)

	callCtx, cancel := context.WithTimeout(ctx, rexCallTimeout)
	defer cancel()
	if err := c.Resize(callCtx, sid, a.BlockID, cols, rows); err != nil {
		if isRexGone(err) {
			return false, errBlockGone
		}
		var ae *rexstream.APIError
		if !errors.As(err, &ae) {
			b.invalidateClient(c)
		}
		return false, err
	}
	owned := false
	if takeOwn {
		blocks, err := c.Own(callCtx, sid, []string{a.BlockID}, rexstream.OwnTake)
		if err != nil {
			if isRexGone(err) {
				return false, errBlockGone
			}
			return false, err
		}
		owned = len(blocks) > 0 && blocks[0].Owner == c.ID()
		if owned {
			b.mu.Lock()
			if b.c == c {
				b.owned[a.BlockID] = sid
			}
			b.mu.Unlock()
		}
	}
	b.pokeWatcher(a.BlockID)
	return owned, nil
}

func (b *rexBridge) Disown(ctx context.Context, a agents.Agent) error {
	b.cancelPendingDisown(a.BlockID)
	c, _, err := b.client(ctx)
	if err != nil {
		if errors.Is(err, errRexUnavailable) || errors.Is(err, errBridgeClosed) {
			return nil // nothing owned on a disconnected client
		}
		return err
	}
	b.mu.Lock()
	sid := b.owned[a.BlockID]
	delete(b.owned, a.BlockID)
	attached := sid != "" && b.attached[sid]
	b.mu.Unlock()

	if sid == "" {
		sid, err = b.resolveSession(ctx, c, a.SessionID)
		if err != nil {
			return nil
		}
		b.mu.Lock()
		attached = b.attached[sid]
		b.mu.Unlock()
	}
	if !attached {
		return nil
	}
	callCtx, cancel := context.WithTimeout(ctx, rexCallTimeout)
	defer cancel()
	if _, err := c.Disown(callCtx, sid, []string{a.BlockID}); err != nil && !isRexGone(err) {
		return err
	}
	b.pokeWatcher(a.BlockID)
	return nil
}

func (b *rexBridge) cancelPendingDisown(blockID string) {
	b.mu.Lock()
	if t, ok := b.pendingDisown[blockID]; ok {
		t.Stop()
		delete(b.pendingDisown, blockID)
	}
	b.mu.Unlock()
}

func (b *rexBridge) scheduleDisown(a agents.Agent) {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	if _, owned := b.owned[a.BlockID]; !owned {
		b.mu.Unlock()
		return
	}
	if prev, ok := b.pendingDisown[a.BlockID]; ok {
		prev.Stop()
	}
	b.pendingDisown[a.BlockID] = time.AfterFunc(rexDisownGrace, func() {
		b.mu.Lock()
		_, hasWatcher := b.watchers[a.BlockID]
		_, hasVT := b.vtWatchers[a.BlockID]
		delete(b.pendingDisown, a.BlockID)
		b.mu.Unlock()
		if !hasWatcher && !hasVT {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = b.Disown(ctx, a)
			cancel()
		}
	})
	b.mu.Unlock()
}

func (b *rexBridge) pokeWatcher(blockID string) {
	b.mu.Lock()
	w := b.watchers[blockID]
	b.mu.Unlock()
	if w != nil {
		w.poke()
	}
}
