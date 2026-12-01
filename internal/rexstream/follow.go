package rexstream

import (
	"context"
	"time"
)

const (
	// seedSettle is how long the stream must stay quiet after a format call
	// for its screen to match the stream position exactly.
	seedSettle = 25 * time.Millisecond
	// seedAttempts bounds retries while the program keeps printing.
	seedAttempts = 5
	pumpBuffer   = 64
	// maxSeed bounds the screen and scrollback read to start a view.
	maxSeed = 64 << 20
)

// seedArgs ask Rex's own Ghostty formatter for VT that redraws the screen
// and scrollback with every bit of state an emulator needs.
var seedArgs = map[string]any{
	"format": "vt", "extra_cursor": true, "extra_modes": true, "extra_palette": true,
	"extra_scrolling_region": true, "extra_charsets": true, "extra_style": true,
	"extra_tabstops": true, "extra_keyboard": true, "extra_kitty_keyboard": true,
	"extra_protection": true, "extra_hyperlink": true, "extra_pwd": true,
}

// Feed is a terminal ready for any VT emulator: draw Seed, apply Size, then
// apply Pieces in order. The stream's own opening snapshot is Ghostty's
// binary format, which browser emulators can't read, so it is replaced.
type Feed struct {
	Seed   string
	Size   Resize
	Theme  *Message
	Exact  bool // false if output never paused, so Seed may overlap Pieces
	Pieces <-chan []Piece
	stream *Stream
	done   chan struct{}
	err    error // why the stream ended, set before done closes
}

// Follow streams one terminal: c must be attached to session.
func Follow(ctx context.Context, c *Client, addr Address, session, block string) (*Feed, error) {
	ticket, err := c.Ticket(ctx, session, block)
	if err != nil {
		return nil, err
	}
	st, err := OpenStream(ctx, addr, ticket)
	if err != nil {
		return nil, err
	}
	pieces := make(chan []Piece, pumpBuffer)
	f := &Feed{Pieces: pieces, stream: st, done: make(chan struct{})}
	go f.pump(pieces)
	if err := f.skipSnapshot(ctx); err != nil {
		st.Close()
		return nil, err
	}
	if err := f.seed(ctx, c, session, block); err != nil {
		st.Close()
		return nil, err
	}
	return f, nil
}

func (f *Feed) pump(out chan<- []Piece) {
	for {
		p, err := f.stream.Next()
		if err != nil {
			f.err = err
			close(f.done)
			close(out)
			return
		}
		out <- p
	}
}

// skipSnapshot drops the binary snapshot; the first resize ends it.
func (f *Feed) skipSnapshot(ctx context.Context) error {
	for {
		ps, err := f.recv(ctx)
		if err != nil {
			return err
		}
		for i, p := range ps {
			if p.Msg != nil && p.Msg.Type == MsgResize {
				f.applyMessages(ps[i:])
				return nil
			}
		}
	}
}

// seed reads the screen as VT when the stream is quiet around the call.
func (f *Feed) seed(ctx context.Context, c *Client, session, block string) error {
	for attempt := 0; attempt < seedAttempts; attempt++ {
		f.drainNow() // anything already here is part of what format will show
		vt, err := c.FormatAll(ctx, session, block, seedArgs, maxSeed)
		if err != nil {
			return err
		}
		quiet, err := f.settle(ctx)
		if err != nil {
			return err
		}
		f.Seed = vt
		if quiet {
			f.Exact = true
			return nil
		}
	}
	return nil // never quiet: Seed is close, and live output corrects most of it
}

// settle waits seedSettle and reports whether no output arrived meanwhile.
func (f *Feed) settle(ctx context.Context) (bool, error) {
	t := time.NewTimer(seedSettle)
	defer t.Stop()
	quiet := true
	for {
		select {
		case ps, ok := <-f.Pieces:
			if !ok {
				return false, f.Err()
			}
			quiet = f.applyMessages(ps) && quiet
		case <-t.C:
			return quiet, nil
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}
}

func (f *Feed) drainNow() {
	for {
		select {
		case ps, ok := <-f.Pieces:
			if !ok {
				return
			}
			f.applyMessages(ps)
		default:
			return
		}
	}
}

// applyMessages keeps the newest size and theme; it reports no output seen.
func (f *Feed) applyMessages(ps []Piece) bool {
	quiet := true
	for _, p := range ps {
		switch {
		case p.Msg == nil:
			quiet = quiet && len(p.Output) == 0
		case p.Msg.Type == MsgResize:
			if r, err := p.Msg.Resize(); err == nil {
				f.Size = r
			}
		case p.Msg.Type == MsgTheme:
			f.Theme = p.Msg
		}
	}
	return quiet
}

func (f *Feed) recv(ctx context.Context) ([]Piece, error) {
	select {
	case ps, ok := <-f.Pieces:
		if !ok {
			return nil, f.Err()
		}
		return ps, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Err is why the stream ended, once Pieces is closed.
func (f *Feed) Err() error {
	select {
	case <-f.done:
		return f.err
	default:
		return nil
	}
}

// Close ends the stream for good.
func (f *Feed) Close() error { return f.stream.Close() }
