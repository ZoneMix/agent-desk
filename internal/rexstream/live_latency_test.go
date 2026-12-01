package rexstream

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"testing"
	"time"
)

const (
	groupLetters  = "abcdefghijklmnopqrstuvwxyz"
	groupMarker   = "ZQ" // starts each line so a poll can find the line in markup
	killLine      = "\x15"
	echoTimeout   = 3 * time.Second
	pageBatch     = 30 * time.Millisecond  // termview SEND_MS
	pageFastPoll  = 150 * time.Millisecond // termview FAST_MS
	streamSamples = 100
	pollSamples   = 30
	callSamples   = 20
)

// catSpike runs cat in a cooked tty, so the kernel echoes each key at once
// and the measurement is Rex's path, not a shell's line editor.
func catSpike(t *testing.T) *spike {
	return newSpike(t, map[string]any{"shell": "none", "command": []string{"/bin/cat"}, "size": map[string]int{"columns": 120, "rows": 30}})
}

type arrival struct {
	at   time.Time
	data []byte
}

// tap forwards a feed's output with arrival times.
func tap(f *Feed) <-chan arrival {
	out := make(chan arrival, 1024)
	go func() {
		defer close(out)
		for ps := range f.Pieces {
			now := time.Now()
			for _, p := range ps {
				if len(p.Output) > 0 {
					out <- arrival{at: now, data: p.Output}
				}
			}
		}
	}()
	return out
}

func waitFor(t *testing.T, arr <-chan arrival, want byte, since time.Time) time.Duration {
	t.Helper()
	deadline := time.After(echoTimeout)
	for {
		select {
		case a, ok := <-arr:
			if !ok {
				t.Fatal("stream ended while waiting for echo")
			}
			if bytes.IndexByte(a.data, want) >= 0 {
				return a.at.Sub(since)
			}
		case <-deadline:
			t.Fatalf("no echo of %q", want)
		}
	}
}

func drainFor(arr <-chan arrival, d time.Duration) {
	end := time.After(d)
	for {
		select {
		case <-arr:
		case <-end:
			return
		}
	}
}

func TestLiveLatency(t *testing.T) {
	s := catSpike(t)
	start := time.Now()
	f, err := Follow(s.ctx(t), s.c, s.addr, s.session, s.block)
	if err != nil {
		t.Fatalf("follow: %v", err)
	}
	defer f.Close()
	t.Logf("follow ready in %s: seed %d bytes, exact=%t, size %dx%d", time.Since(start).Round(time.Millisecond), len(f.Seed), f.Exact, f.Size.Cols, f.Size.Rows)
	arr := tap(f)
	q := NewInputQueue(s.c, s.session, s.block, func(err error) { t.Errorf("write: %v", err) })

	var stream []time.Duration
	for i := 0; i < streamSamples; i++ {
		k := i % len(groupLetters)
		if k == 0 {
			q.Send(killLine)
			drainFor(arr, 50*time.Millisecond)
		}
		t0 := time.Now()
		q.Send(groupLetters[k : k+1])
		stream = append(stream, waitFor(t, arr, groupLetters[k], t0))
	}
	report(t, "stream: key to echo bytes at the engine", stream)
	report(t, "control call: terminal.size over the open connection", timeCalls(t, func() error {
		_, err := s.c.TermSize(s.ctx(t), s.session, s.block)
		return err
	}))
	q.Send(killLine)
	q.Wait()

	r := &spawnPoller{t: t, s: s}
	report(t, "spawn: one rex api call terminal.size", timeCalls(t, func() error {
		_, err := r.rex("api", "call", "-s", s.session, "com.superlogical.terminal.size", "-")
		return err
	}))
	report(t, "current: 30 ms batch, spawned write, spawned polls every 150 ms", r.samples(pageBatch, pageFastPoll))
	report(t, "spawn floor: no batch, spawned write, back-to-back spawned polls", r.samples(0, 0))
}

func timeCalls(t *testing.T, call func() error) []time.Duration {
	var out []time.Duration
	for i := 0; i < callSamples; i++ {
		t0 := time.Now()
		if err := call(); err != nil {
			t.Fatalf("call: %v", err)
		}
		out = append(out, time.Since(t0))
	}
	return out
}

// spawnPoller reproduces the engine's path today: each keystroke batch is
// a spawned terminal.write, and each poll of GET /api/term spawns
// rex capture --format html, terminal.format (vt), and, on change,
// terminal.size, as internal/server/term.go does.
type spawnPoller struct {
	t *testing.T
	s *spike
}

func (r *spawnPoller) rex(args ...string) ([]byte, error) {
	cmd := exec.Command("rex", args...)
	cmd.Env = withoutEnv(os.Environ(), "REX_BLOCK")
	if len(args) > 0 && args[len(args)-1] == "-" {
		cmd.Stdin = strings.NewReader(r.blockArgs(nil))
	}
	return cmd.Output()
}

func (r *spawnPoller) blockArgs(args any) string {
	m := map[string]any{"block_id": r.s.block}
	if args != nil {
		m["args"] = args
	}
	b, err := json.Marshal(m)
	if err != nil {
		r.t.Fatalf("marshal: %v", err)
	}
	return string(b)
}

func (r *spawnPoller) write(data string) error {
	cmd := exec.Command("rex", "api", "call", "-s", r.s.session, "com.superlogical.terminal.write", "-")
	cmd.Env = withoutEnv(os.Environ(), "REX_BLOCK")
	cmd.Stdin = strings.NewReader(r.blockArgs(map[string]string{"data": data}))
	return cmd.Run()
}

// poll is one GET /api/term: it reports whether the screen shows want.
func (r *spawnPoller) poll(want string) (bool, error) {
	html, err := r.rex("capture", "-s", r.s.session, "-b", r.s.block, "--format", "html")
	if err != nil {
		return false, fmt.Errorf("capture: %w", err)
	}
	cmd := exec.Command("rex", "api", "call", "-s", r.s.session, "com.superlogical.terminal.format", "-")
	cmd.Env = withoutEnv(os.Environ(), "REX_BLOCK")
	cmd.Stdin = strings.NewReader(r.blockArgs(map[string]any{"format": "vt", "extra_cursor": true, "extra_modes": true}))
	if err := cmd.Run(); err != nil {
		return false, fmt.Errorf("format: %w", err)
	}
	if !strings.Contains(string(html), want) {
		return false, nil
	}
	if _, err := r.rex("api", "call", "-s", r.s.session, "com.superlogical.terminal.size", "-"); err != nil {
		return false, fmt.Errorf("size: %w", err)
	}
	return true, nil
}

func (r *spawnPoller) samples(batch, every time.Duration) []time.Duration {
	var out []time.Duration
	line := ""
	for i := 0; i < pollSamples; i++ {
		k := i % len(groupLetters)
		if k == 0 {
			if err := r.write(killLine + groupMarker); err != nil {
				r.t.Fatalf("write: %v", err)
			}
			line = groupMarker
		}
		line += groupLetters[k : k+1]
		t0 := time.Now()
		time.Sleep(batch)
		if err := r.write(groupLetters[k : k+1]); err != nil {
			r.t.Fatalf("write: %v", err)
		}
		out = append(out, r.until(line, t0, every))
	}
	return out
}

func (r *spawnPoller) until(want string, t0 time.Time, every time.Duration) time.Duration {
	for time.Since(t0) < echoTimeout {
		seen, err := r.poll(want)
		if err != nil {
			r.t.Fatalf("poll: %v", err)
		}
		if seen {
			return time.Since(t0)
		}
		time.Sleep(every)
	}
	r.t.Fatalf("poll never showed %q", want)
	return 0
}

func withoutEnv(env []string, name string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if !strings.HasPrefix(kv, name+"=") {
			out = append(out, kv)
		}
	}
	return out
}

func report(t *testing.T, name string, d []time.Duration) {
	s := append([]time.Duration(nil), d...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	pct := func(p float64) time.Duration { return s[int(p*float64(len(s)-1))] }
	ms := func(x time.Duration) string { return fmt.Sprintf("%.1fms", float64(x.Microseconds())/1000) }
	t.Logf("%-70s n=%d p50=%s p95=%s max=%s", name, len(s), ms(pct(0.5)), ms(pct(0.95)), ms(s[len(s)-1]))
}
