package rexstream

// Live tests run against the Rex server in REX_SERVER, and only when
// REXSTREAM_LIVE=1. Each creates its own throwaway session (label prefix
// ad-spike-), acts only on that session, and destroys it at the end.
//
//	REXSTREAM_LIVE=1 go test -run Live -v ./internal/rexstream/
//
// REXSTREAM_DUMP=<dir> also saves raw stream bytes there for inspection.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	liveEnv     = "REXSTREAM_LIVE"
	dumpEnv     = "REXSTREAM_DUMP"
	spikePrefix = "ad-spike-"
	liveTimeout = 20 * time.Second
)

var spikeSeq atomic.Int64

type spike struct {
	addr    Address
	c       *Client
	session string
	block   string
	label   string
}

func liveClient(t *testing.T, addr Address, name string) *Client {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), liveTimeout)
	defer cancel()
	c, err := Dial(ctx, addr, ClientInfo{Kind: "other", Name: name, Version: "0"})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() {
		if err := c.Close(); err != nil {
			t.Logf("close %s: %v", name, err)
		}
	})
	return c
}

// newSpike makes a throwaway session running options, attached on a fresh
// client, and destroys it when the test ends.
func newSpike(t *testing.T, options map[string]any) *spike {
	t.Helper()
	if os.Getenv(liveEnv) != "1" {
		t.Skipf("set %s=1 to run against the live Rex server", liveEnv)
	}
	addr, err := AddressFromEnv()
	if err != nil {
		t.Fatalf("server address: %v", err)
	}
	c := liveClient(t, addr, "rexstream-spike")
	label := fmt.Sprintf("%s%d-%d", spikePrefix, os.Getpid(), spikeSeq.Add(1))
	ctx, cancel := context.WithTimeout(context.Background(), liveTimeout)
	defer cancel()
	session, block, err := c.NewSession(ctx, label, options)
	if err != nil {
		t.Fatalf("create %s: %v", label, err)
	}
	t.Cleanup(func() { destroySpike(t, addr, session, label) })
	if _, err := c.Attach(ctx, session); err != nil {
		t.Fatalf("attach: %v", err)
	}
	return &spike{addr: addr, c: c, session: session, block: block, label: label}
}

// destroySpike ends the session on its own connection, so it works even if
// the test closed or broke its client.
func destroySpike(t *testing.T, addr Address, session, label string) {
	if !strings.HasPrefix(label, spikePrefix) {
		t.Errorf("refusing to destroy %q: not a spike session", label)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), liveTimeout)
	defer cancel()
	c, err := Dial(ctx, addr, ClientInfo{Kind: "other", Name: "rexstream-cleanup"})
	if err != nil {
		t.Errorf("cleanup dial for %s: %v", label, err)
		return
	}
	defer c.Close()
	// session.destroy, like most session methods, needs an attached connection.
	if _, err := c.Attach(ctx, session); err != nil {
		if !isCode(err, "session_not_found") {
			t.Errorf("cleanup attach for %s: %v", label, err)
		}
		return // already gone (a test destroyed it on purpose)
	}
	if err := c.DestroySession(ctx, session); err != nil {
		t.Errorf("destroy %s: %v", label, err)
	}
}

func isCode(err error, code string) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Code == code
}

func (s *spike) ctx(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), liveTimeout)
	t.Cleanup(cancel)
	return ctx
}

func (s *spike) open(t *testing.T, c *Client) *Stream {
	t.Helper()
	ticket, err := c.Ticket(s.ctx(t), s.session, s.block)
	if err != nil {
		t.Fatalf("ticket: %v", err)
	}
	st, err := OpenStream(s.ctx(t), s.addr, ticket)
	if err != nil {
		t.Fatalf("open stream: %v", err)
	}
	return st
}

// readSnapshot reads up to the first resize message, which ends the snapshot.
func readSnapshot(t *testing.T, st *Stream) ([]byte, Resize) {
	t.Helper()
	var snap bytes.Buffer
	for {
		pieces, err := st.Next()
		if err != nil {
			t.Fatalf("stream before first resize: %v", err)
		}
		for _, p := range pieces {
			if p.Msg != nil && p.Msg.Type == MsgResize {
				r, err := p.Msg.Resize()
				if err != nil {
					t.Fatalf("resize message: %v", err)
				}
				return snap.Bytes(), r
			}
			snap.Write(p.Output)
		}
	}
}

func dump(t *testing.T, name string, b []byte) {
	dir := os.Getenv(dumpEnv)
	if dir == "" {
		return
	}
	if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
		t.Errorf("dump %s: %v", name, err)
	}
}

// TestLiveSnapshot: what the stream starts with, after some scrollback.
func TestLiveSnapshot(t *testing.T) {
	s := newSpike(t, map[string]any{"size": map[string]int{"columns": 80, "rows": 24}})
	q := NewInputQueue(s.c, s.session, s.block, func(err error) { t.Errorf("write: %v", err) })
	q.Send("printf 'plain \\033[1;31mbold red\\033[0m \\033[38;2;10;200;30mtruecolor\\033[0m\\n'; seq 1 3000; printf 'cursor-here'\n")
	q.Wait()
	time.Sleep(1500 * time.Millisecond) // let the shell start and print
	st := s.open(t, s.c)
	defer st.Close()
	snap, r := readSnapshot(t, st)
	dump(t, "snapshot.bin", snap)
	t.Logf("nonce=%d keep=%s snapshot=%d bytes, first resize %+v", st.Nonce(), st.KeepFor(), len(snap), r)
	head := snap
	if len(head) > 400 {
		head = head[:400]
	}
	t.Logf("snapshot head: %q", head)
	// The finding that shapes the renderer: this is Ghostty's binary
	// snapshot, not VT, so browser emulators can't draw it.
	if !bytes.HasPrefix(snap, []byte("GHOSTSNP")) {
		t.Errorf("snapshot format changed: starts %q", snap[:min(len(snap), 8)])
	}
}

// TestLiveSeedDump saves what a page renderer would get (VT seed, then live
// output) and the screen text Rex reports, for checking renderers offline.
func TestLiveSeedDump(t *testing.T) {
	if os.Getenv(dumpEnv) == "" {
		t.Skipf("set %s to a directory to save the dump", dumpEnv)
	}
	script := "printf 'seed \\033[1;31mbold red\\033[0m \\033[38;2;10;200;30mtruecolor\\033[0m wide:\\343\\201\\202\\n'; seq 1 40; " +
		"sleep 1; printf 'after-seed \\033[7minverse\\033[0m\\n'; seq 41 45; exec cat"
	s := newSpike(t, map[string]any{"shell": "none", "command": []string{"/bin/sh", "-c", script}, "size": map[string]int{"columns": 80, "rows": 24}})
	time.Sleep(400 * time.Millisecond) // the first part prints; the rest comes after Follow
	f, err := Follow(s.ctx(t), s.c, s.addr, s.session, s.block)
	if err != nil {
		t.Fatalf("follow: %v", err)
	}
	defer f.Close()
	var live bytes.Buffer
	for end := time.After(2 * time.Second); ; {
		select {
		case ps := <-f.Pieces:
			for _, p := range ps {
				live.Write(p.Output)
			}
			continue
		case <-end:
		}
		break
	}
	text, err := s.c.Format(s.ctx(t), s.session, s.block, map[string]any{"format": "text"})
	if err != nil {
		t.Fatalf("format text: %v", err)
	}
	dump(t, "seed.vt", []byte(f.Seed))
	dump(t, "live.bin", live.Bytes())
	dump(t, "expected.txt", []byte(text))
	t.Logf("seed %d bytes (exact=%t), live %d bytes, expected %d bytes", len(f.Seed), f.Exact, live.Len(), len(text))
}
