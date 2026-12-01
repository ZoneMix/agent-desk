package rexstream

import (
	"strings"
	"testing"
	"time"
)

// applyWait gives the server a moment to apply a size before it is read.
const applyWait = 100 * time.Millisecond

type viewState struct {
	Revision     int64  `json:"revision"`
	ActiveWindow string `json:"active_window_id"`
	Windows      []struct {
		Focused string `json:"focused_block_id"`
	} `json:"windows"`
}

func (s *spike) view(t *testing.T, c *Client) viewState {
	t.Helper()
	var v viewState
	if err := c.Call(s.ctx(t), "session.view", map[string]string{"session_id": s.session}, &v); err != nil {
		t.Fatalf("view: %v", err)
	}
	return v
}

// guard refuses to act on anything but this test's own spike session.
func (s *spike) guard(t *testing.T) {
	if !strings.HasPrefix(s.label, spikePrefix) {
		t.Fatalf("refusing to act on %q", s.label)
	}
}

func (s *spike) size(t *testing.T, step string) Size {
	t.Helper()
	time.Sleep(applyWait)
	sz, err := s.c.TermSize(s.ctx(t), s.session, s.block)
	if err != nil {
		t.Fatalf("%s: size: %v", step, err)
	}
	t.Logf("%-44s -> %dx%d owner=%s", step, sz.Columns, sz.Rows, sz.Owner)
	return sz
}

func expectSize(t *testing.T, sz Size, cols, rows int, owner string) {
	t.Helper()
	if sz.Columns != cols || sz.Rows != rows || sz.Owner != owner {
		t.Errorf("got %dx%d owner %q, want %dx%d owner %q", sz.Columns, sz.Rows, sz.Owner, cols, rows, owner)
	}
}

func must(t *testing.T, what string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
}

// TestLiveOwnership plays both sides: B stands in for Rex.app showing the
// pane in a big window, A is Agent Desk wanting the panel's size.
func TestLiveOwnership(t *testing.T) {
	s := newSpike(t, map[string]any{"size": map[string]int{"columns": 80, "rows": 24}})
	s.guard(t)
	a := s.c
	obs := liveClient(t, s.addr, "rexstream-observer")
	_, err := obs.Attach(s.ctx(t), s.session)
	must(t, "observer attach", err)
	before := s.view(t, obs)

	b := liveClient(t, s.addr, "rexstream-app-standin")
	_, err = b.Attach(s.ctx(t), s.session)
	must(t, "B attach", err)
	if after := s.view(t, obs); after.Revision != before.Revision || after.ActiveWindow != before.ActiveWindow || focus(after) != focus(before) {
		t.Errorf("attaching changed the view: %+v -> %+v", before, after)
	}
	expectSize(t, s.size(t, "start, nobody owns"), 80, 24, "")

	ctx := s.ctx(t)
	blocks := []string{s.block}
	_, err = b.Own(ctx, s.session, blocks, OwnTake)
	must(t, "B own", err)
	must(t, "B resize", b.Resize(ctx, s.session, s.block, 220, 76))
	expectSize(t, s.size(t, "B takes and sizes 220x76"), 220, 76, b.ID())

	must(t, "A resize", a.Resize(ctx, s.session, s.block, 100, 30))
	expectSize(t, s.size(t, "A asks 100x30 without owning"), 220, 76, b.ID())

	_, err = a.Own(ctx, s.session, blocks, OwnTake)
	must(t, "A own", err)
	expectSize(t, s.size(t, "A takes: its earlier request applies"), 100, 30, a.ID())

	must(t, "B resize", b.Resize(ctx, s.session, s.block, 200, 60))
	expectSize(t, s.size(t, "B asks 200x60 while A owns"), 100, 30, a.ID())

	_, err = a.Disown(ctx, s.session, blocks)
	must(t, "A disown", err)
	expectSize(t, s.size(t, "A disowns: back to B, B's newest request"), 200, 60, b.ID())

	_, err = a.Own(ctx, s.session, blocks, OwnRequest)
	must(t, "A request", err)
	expectSize(t, s.size(t, "A requests while B owns: stays B"), 200, 60, b.ID())

	must(t, "B close", b.Close())
	expectSize(t, s.size(t, "B leaves: passes to A, in line"), 100, 30, a.ID())

	end := s.view(t, obs)
	if end.ActiveWindow != before.ActiveWindow || focus(end) != focus(before) {
		t.Errorf("ownership moved focus: %+v -> %+v", before, end)
	}
	t.Logf("view revision %d -> %d (owners are part of the view); focus unchanged", before.Revision, end.Revision)
}

// TestLiveDetachedBlock: a terminal Agent Desk starts outside any window is
// owned by it from birth, so the panel's size applies, and an app stand-in
// asking for another size changes nothing.
func TestLiveDetachedBlock(t *testing.T) {
	s := newSpike(t, nil)
	s.guard(t)
	before := s.view(t, s.c)
	block, err := s.c.NewDetachedBlock(s.ctx(t), s.session, "panel-shell", map[string]any{"size": map[string]int{"columns": 90, "rows": 20}})
	must(t, "new detached block", err)
	if after := s.view(t, s.c); after.Revision != before.Revision {
		t.Errorf("a detached block changed the view: revision %d -> %d", before.Revision, after.Revision)
	}
	panel := &spike{addr: s.addr, c: s.c, session: s.session, block: block, label: s.label}
	expectSize(t, panel.size(t, "detached block, made on an attached client"), 90, 20, s.c.ID())

	must(t, "resize", s.c.Resize(s.ctx(t), s.session, block, 132, 41))
	expectSize(t, panel.size(t, "panel resizes to 132x41"), 132, 41, s.c.ID())

	b := liveClient(t, s.addr, "rexstream-app-standin")
	_, err = b.Attach(s.ctx(t), s.session)
	must(t, "B attach", err)
	must(t, "B resize", b.Resize(s.ctx(t), s.session, block, 220, 76))
	expectSize(t, panel.size(t, "app stand-in asks 220x76"), 132, 41, s.c.ID())

	f, err := Follow(s.ctx(t), s.c, s.addr, s.session, block)
	must(t, "follow detached block", err)
	defer f.Close()
	t.Logf("detached block streams: seed %d bytes, size %dx%d, exact=%t", len(f.Seed), f.Size.Cols, f.Size.Rows, f.Exact)
}

func focus(v viewState) string {
	if len(v.Windows) == 0 {
		return ""
	}
	return v.Windows[0].Focused
}

// TestLiveDisconnect: one stream per client and block, resume after a drop,
// and how streams end.
func TestLiveDisconnect(t *testing.T) {
	s := catSpike(t)
	s.guard(t)
	st := s.open(t, s.c)
	readSnapshot(t, st)

	ticket, err := s.c.Ticket(s.ctx(t), s.session, s.block)
	must(t, "second ticket", err)
	_, err = OpenStream(s.ctx(t), s.addr, ticket)
	t.Logf("second stream, same client: %v", err)
	if re, ok := err.(*RejectError); !ok || re.Reason != 0x02 {
		t.Errorf("want REJECT 0x02, got %v", err)
	}

	other := liveClient(t, s.addr, "rexstream-viewer-2")
	_, err = other.Attach(s.ctx(t), s.session)
	must(t, "viewer 2 attach", err)
	st2 := s.open(t, other)
	readSnapshot(t, st2)
	t.Logf("second stream, another client: ok")

	must(t, "drop", st.Drop())
	q := NewInputQueue(s.c, s.session, s.block, func(err error) { t.Errorf("write: %v", err) })
	q.Send("typed-while-away")
	q.Wait()
	time.Sleep(200 * time.Millisecond)
	must(t, "resume", st.Resume(s.ctx(t)))
	if got := readUntil(t, st, "typed-while-away"); got != "" {
		t.Logf("resumed after a drop: missed output arrived (%d bytes total)", st.Received())
	}
	must(t, "close stream", st.Close())
	err = st.Resume(s.ctx(t))
	t.Logf("resume after a clean close: %v", err)
	if err == nil {
		t.Errorf("a stream closed with 1000 should not resume")
	}

	must(t, "viewer 2 close", other.Close())
	_, err = drainUntilErr(st2)
	t.Logf("stream of a client that left: %v", err)

	st3 := s.open(t, s.c)
	readSnapshot(t, st3)
	destroySpike(t, s.addr, s.session, s.label)
	_, err = drainUntilErr(st3)
	t.Logf("stream when its session is destroyed: %v", err)
	if ce, ok := err.(*CloseError); !ok || ce.Code != CloseBlockClosed {
		t.Errorf("want close 4000, got %v", err)
	}
}

func readUntil(t *testing.T, st *Stream, want string) string {
	t.Helper()
	var got strings.Builder
	deadline := time.Now().Add(echoTimeout)
	for time.Now().Before(deadline) {
		ps, err := st.Next()
		if err != nil {
			t.Fatalf("stream: %v", err)
		}
		for _, p := range ps {
			got.Write(p.Output)
		}
		if strings.Contains(got.String(), want) {
			return got.String()
		}
	}
	t.Fatalf("never saw %q", want)
	return ""
}

// drainUntilErr reads until the stream ends, or echoTimeout passes.
func drainUntilErr(st *Stream) (int, error) {
	if err := st.ws.conn.SetReadDeadline(time.Now().Add(echoTimeout)); err != nil {
		return 0, err
	}
	n := 0
	for {
		ps, err := st.Next()
		if err != nil {
			return n, err
		}
		n += len(ps)
	}
}
