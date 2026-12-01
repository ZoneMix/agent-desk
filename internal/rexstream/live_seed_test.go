package rexstream

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"
)

func followScript(t *testing.T, script string, wait time.Duration) (*spike, *Feed, error) {
	t.Helper()
	s := newSpike(t, map[string]any{"shell": "none", "command": []string{"/bin/sh", "-c", script}, "size": map[string]int{"columns": 80, "rows": 24}})
	time.Sleep(wait)
	f, err := Follow(s.ctx(t), s.c, s.addr, s.session, s.block)
	if err == nil {
		t.Cleanup(func() { _ = f.Close() }) // the session is destroyed next anyway
	}
	return s, f, err
}

// TestLiveBigSeed: the seed after a long, coloured scrollback.
func TestLiveBigSeed(t *testing.T) {
	script := `awk 'BEGIN{for(i=1;i<=200000;i++) printf "\033[3%dm%06d a coloured line of scrollback\033[0m\n", i%7+1, i}'; exec cat`
	start := time.Now()
	_, f, err := followScript(t, script, 4*time.Second)
	if err != nil {
		t.Logf("follow after 200000 coloured lines: %v", err)
		if !isCode(err, "too_large") {
			t.Fatalf("unexpected failure: %v", err)
		}
		return
	}
	t.Logf("follow after 200000 coloured lines: seed %d bytes, %d lines, exact=%t, follow took %s", len(f.Seed), strings.Count(f.Seed, "\n"), f.Exact, (time.Since(start) - 4*time.Second).Round(time.Millisecond))
}

// TestLiveBusySeed: a program that never pauses, so no exact seed exists.
func TestLiveBusySeed(t *testing.T) {
	_, f, err := followScript(t, `while :; do echo busy; done`, 300*time.Millisecond)
	if err != nil {
		t.Fatalf("follow: %v", err)
	}
	t.Logf("busy program: seed %d bytes, exact=%t", len(f.Seed), f.Exact)
}

// TestLiveAltScreenDump saves a full-screen program's seed for the renderer
// check: alternate screen, colour, and the cursor parked mid-screen.
func TestLiveAltScreenDump(t *testing.T) {
	if os.Getenv(dumpEnv) == "" {
		t.Skip("set REXSTREAM_DUMP to save the dump")
	}
	script := `printf '\033[?1049h\033[2J\033[5;10H\033[1;35mTUI title\033[0m\033[12;3Hstatus line\033[8;20H'; exec cat`
	s, f, err := followScript(t, script, 500*time.Millisecond)
	if err != nil {
		t.Fatalf("follow: %v", err)
	}
	text, err := s.c.Format(s.ctx(t), s.session, s.block, map[string]any{"format": "text"})
	if err != nil {
		t.Fatalf("format text: %v", err)
	}
	dump(t, "alt-seed.vt", []byte(f.Seed))
	dump(t, "alt-expected.txt", []byte(text))
	t.Logf("alt screen seed %d bytes, has 1049h=%t, exact=%t", len(f.Seed), bytes.Contains([]byte(f.Seed), []byte("\x1b[?1049h")), f.Exact)
}
