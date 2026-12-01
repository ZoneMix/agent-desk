package server

import (
	"bytes"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"agentdesk/internal/agents"
	"agentdesk/internal/store"
	"agentdesk/internal/transcript"
)

// fakeIO stands in for typing into agents, their screens and the clock.
type fakeIO struct {
	sent   []string
	refuse error
	screen string
	now    time.Time
}

func (env *testEnv) fakeQueue() *fakeIO {
	f := &fakeIO{now: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)}
	env.wire(f)
	log.SetOutput(io.Discard) // every send and write is logged; the tests read the queue instead
	env.t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return f
}

// wire points the engine's queue at f (again, after a restart).
func (env *testEnv) wire(f *fakeIO) {
	q := env.eng.queue
	q.send = func(_ agents.Agent, text string) error {
		if f.refuse != nil {
			return f.refuse
		}
		f.sent = append(f.sent, text)
		return nil
	}
	q.screen = func(agents.Agent) (string, error) { return f.screen, nil }
	q.now = func() time.Time { return f.now }
	q.spawn = func(fn func()) { fn() }
}

// setState is the agent's hook reporting a state: the registry entry
// changes, with a new updated_at.
func (env *testEnv) setState(key, state string) {
	for i := range env.eng.agents {
		if "agent:"+env.eng.agents[i].BlockID == key {
			env.reports++
			env.eng.agents[i].State = state
			env.eng.agents[i].UpdatedAt = time.Date(2026, 11, 29, 12, 0, env.reports, 0, time.UTC).Format(time.RFC3339)
		}
	}
}

// said makes the transcript hold these user messages.
func (env *testEnv) said(key string, texts ...string) {
	var msgs []transcript.Message
	for _, t := range texts {
		msgs = append(msgs, transcript.Message{Kind: transcript.KindUser, Text: t})
	}
	env.eng.scripts[key] = transcript.Transcript{Messages: msgs}
}

func (env *testEnv) queueWrite(path string, body map[string]any) map[string]any {
	env.t.Helper()
	code, out := env.call(http.MethodPost, path, cookieCred, body)
	if code != http.StatusOK {
		env.t.Fatalf("POST %s: %d %v", path, code, out)
	}
	return out
}

func (env *testEnv) enqueue(key string, texts ...string) {
	for _, text := range texts {
		env.queueWrite("/api/queue/add", map[string]any{"key": key, "text": text})
	}
}

func (env *testEnv) queueOf(key string) []store.QueueItem { return env.eng.queue.items(key) }

func textsOf(items []store.QueueItem) []string {
	out := []string{}
	for _, q := range items {
		out = append(out, q.Text)
	}
	return out
}

func statesOf(items []store.QueueItem) []string {
	out := []string{}
	for _, q := range items {
		out = append(out, q.State)
	}
	return out
}

func wantTexts(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s: got %q, want %q", what, got, want)
	}
}

// Queued messages survive a restart of the engine, in files only you can
// read, and go out in order once the agent is free.
func TestQueueSurvivesRestart(t *testing.T) {
	env := newTestEnv(t)
	f := env.fakeQueue()
	key := env.agent("block:r1")
	env.setState(key, "working")
	env.enqueue(key, "one", "two", "three")
	wantTexts(t, "nothing sent while working", f.sent, []string{})

	env.restart()
	env.wire(f)
	key = env.agent("block:r1")
	env.setState(key, "working")
	code, out := env.call(http.MethodGet, "/api/queue?key="+key, cookieCred, nil)
	if code != http.StatusOK || len(out["items"].([]any)) != 3 {
		t.Fatalf("GET /api/queue after restart: %d %v", code, out)
	}
	for _, c := range env.state()["chats"].([]any) {
		if c := c.(map[string]any); c["key"] == key && len(c["queue"].([]any)) != 3 {
			t.Fatalf("the live state shows %v", c["queue"])
		}
	}
	for _, name := range []string{"queue.json", "queue.json.bak", "queue.log"} {
		st, err := os.Stat(filepath.Join(StateDir(), name))
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != 0o600 {
			t.Errorf("%s: mode %o, want 600", name, st.Mode().Perm())
		}
	}

	env.setState(key, "idle")
	for i, said := range [][]string{nil, {"one"}, {"one", "two"}, {"one", "two", "three"}} {
		env.said(key, said...)
		env.eng.drainQueues()
		env.setState(key, "idle") // the turn ended: the hook reports
		env.eng.drainQueues()
		wantTexts(t, "sent after pickup "+itoa(i), f.sent, []string{"one", "two", "three"}[:min(i+1, 3)])
	}
	wantTexts(t, "queue once all arrived", textsOf(env.queueOf(key)), []string{})
}

func itoa(i int) string { return string(rune('0' + i)) }

// One message at a time: the next waits until the agent picks up the last
// (it turned to working, the transcript has it, or the wait ran out).
func TestQueueSendsOneAtATime(t *testing.T) {
	env := newTestEnv(t)
	f := env.fakeQueue()
	key := env.agent("block:o1")
	env.setState(key, "working")
	env.enqueue(key, "first", "second", "third")
	env.setState(key, "idle")
	env.eng.drainQueues()
	env.eng.drainQueues()
	wantTexts(t, "the first goes alone", f.sent, []string{"first"})
	wantTexts(t, "states", statesOf(env.queueOf(key)), []string{store.ItemSent, store.ItemWaiting, store.ItemWaiting})

	env.setState(key, "working") // picked up: it started working
	env.eng.drainQueues()
	wantTexts(t, "picked up by working", textsOf(env.queueOf(key)), []string{"second", "third"})
	wantTexts(t, "nothing more while working", f.sent, []string{"first"})

	env.setState(key, "idle")
	env.eng.drainQueues()
	f.now = f.now.Add(pickupWait + time.Second) // never seen arriving, and no report since
	env.eng.drainQueues()
	env.eng.drainQueues()
	wantTexts(t, "the wait for a pickup runs out", f.sent, []string{"first", "second", "third"})
}

// The transcript can show a message before the registry shows the agent
// working: a stale idle then must not send the next into the same prompt.
// The next waits for the agent to report again.
func TestQueueWaitsForTheAgentToReportAfterAPickup(t *testing.T) {
	env := newTestEnv(t)
	f := env.fakeQueue()
	key := env.agent("block:w1")
	env.setState(key, "working")
	env.enqueue(key, "first", "second")
	env.setState(key, "idle")
	env.eng.drainQueues()
	env.said(key, "first") // arrived; the state is still the idle from before the send
	env.eng.drainQueues()
	wantTexts(t, "picked up", textsOf(env.queueOf(key)), []string{"second"})
	wantTexts(t, "held on a stale idle", f.sent, []string{"first"})
	if code, _ := env.call(http.MethodPost, "/api/send", bearerCred, map[string]any{"key": key, "text": "direct"}); code != http.StatusConflict {
		t.Fatalf("a direct send on a stale idle: status %d", code)
	}
	env.setState(key, "working")
	env.eng.drainQueues()
	wantTexts(t, "held while working", f.sent, []string{"first"})
	env.setState(key, "idle")
	env.eng.drainQueues()
	wantTexts(t, "sent once the turn ended", f.sent, []string{"first", "second"})
}

// A refused send keeps the message, says why, and waits before trying
// again; a prompt on screen refuses it too, since it would take the text
// as its answer.
func TestQueueRefusedSendRetries(t *testing.T) {
	env := newTestEnv(t)
	f := env.fakeQueue()
	key := env.agent("block:f1")
	env.setState(key, "working")
	env.enqueue(key, "later")
	env.setState(key, "idle")
	f.refuse = errors.New("the agent is not at its prompt")
	env.eng.drainQueues()
	env.eng.drainQueues()
	items := env.queueOf(key)
	if len(items) != 1 || items[0].State != store.ItemWaiting || items[0].Error == "" {
		t.Fatalf("after a refusal: %+v", items)
	}
	f.refuse = nil
	env.eng.drainQueues()
	wantTexts(t, "no retry before the wait", f.sent, []string{})

	f.now = f.now.Add(retryWait + time.Second)
	f.screen = " Do you want to proceed?\n ❯ 1. Yes\n   2. No\n"
	env.eng.drainQueues()
	if items := env.queueOf(key); items[0].Error != errPromptOpen.Error() {
		t.Fatalf("a prompt on screen: %+v", items)
	}
	f.now = f.now.Add(retryWait + time.Second)
	f.screen = "> "
	env.eng.drainQueues()
	wantTexts(t, "sent once free", f.sent, []string{"later"})
}

// writeQueue saves a queue as an earlier run left it.
func writeQueue(t *testing.T, chats store.Queues) {
	t.Helper()
	st := store.QueueState{Version: 1, Chats: chats}
	if err := store.NewQueueStore(StateDir()).Save(st); err != nil {
		t.Fatal(err)
	}
}

// After a restart, a message an earlier run left mid-send goes again only
// if the transcript lacks it, and only once the transcript has been read.
func TestQueueReconcilesAfterRestart(t *testing.T) {
	env := newTestEnv(t)
	caught := func() []store.QueueItem {
		return []store.QueueItem{{ID: "a", Text: "yes", State: store.ItemSending, Seen: 1}, {ID: "b", Text: "next", State: store.ItemWaiting}}
	}
	writeQueue(t, store.Queues{"agent:block:arrived": caught(), "agent:block:lost": caught()})
	env.restart()
	f := env.fakeQueue()
	arrived, lost := env.agent("block:arrived"), env.agent("block:lost")
	env.eng.paths[arrived], env.eng.paths[lost] = "/transcripts/arrived.jsonl", "/transcripts/lost.jsonl"
	env.eng.drainQueues()
	wantTexts(t, "nothing goes before the transcript is read", f.sent, []string{})

	env.said(arrived, "yes", " yes ")
	env.said(lost, "yes")
	env.eng.drainQueues()
	if !slices.Equal(textsOf(env.queueOf(arrived)), []string{"next"}) {
		t.Fatalf("arrived: %+v", env.queueOf(arrived))
	}
	wantTexts(t, "only the lost one goes again", f.sent, []string{"yes"})
	env.eng.drainQueues()
	wantTexts(t, "next for the chat whose message arrived", f.sent, []string{"yes", "next"})
}

// Combine merges every waiting message into one, separated by blank
// lines, and leaves one on its way alone.
func TestQueueCombine(t *testing.T) {
	env := newTestEnv(t)
	f := env.fakeQueue()
	key := env.agent("block:c1")
	env.enqueue(key, "going now")
	wantTexts(t, "an idle agent gets it at once", f.sent, []string{"going now"})
	env.enqueue(key, "a", "b\n", "c")
	out := env.queueWrite("/api/queue/combine", map[string]any{"key": key})
	if out["item"].(map[string]any)["text"] != "a\n\nb\n\nc" {
		t.Fatalf("combined: %v", out["item"])
	}
	wantTexts(t, "queue", textsOf(env.queueOf(key)), []string{"going now", "a\n\nb\n\nc"})
	if code, _ := env.call(http.MethodPost, "/api/queue/combine", cookieCred, map[string]any{"key": key}); code != http.StatusConflict {
		t.Fatalf("one waiting message: status %d, want 409", code)
	}
	big := strings.Repeat("x", maxMessage/2+1)
	env.enqueue(key, big, big)
	if code, _ := env.call(http.MethodPost, "/api/queue/combine", cookieCred, map[string]any{"key": key}); code != http.StatusConflict {
		t.Fatalf("too long once combined: status %d, want 409", code)
	}
}

// Up takes the newest waiting message back into the draft; one on its
// way can't be taken back, removed or edited.
func TestQueuePullEditRemove(t *testing.T) {
	env := newTestEnv(t)
	f := env.fakeQueue()
	key := env.agent("block:p1")
	env.enqueue(key, "on its way")
	if code, _ := env.call(http.MethodPost, "/api/queue/pull", cookieCred, map[string]any{"key": key}); code != http.StatusConflict {
		t.Fatalf("pulling a message on its way: status %d", code)
	}
	id := env.queueOf(key)[0].ID
	for _, path := range []string{"/api/queue/remove", "/api/queue/edit"} {
		if code, _ := env.call(http.MethodPost, path, cookieCred, map[string]any{"key": key, "id": id, "text": "x"}); code != http.StatusConflict {
			t.Fatalf("%s on a message on its way: status %d", path, code)
		}
	}
	env.enqueue(key, "one", "two", "three")
	items := env.queueOf(key)
	env.queueWrite("/api/queue/edit", map[string]any{"key": key, "id": items[1].ID, "text": "one, edited"})
	env.queueWrite("/api/queue/remove", map[string]any{"key": key, "id": items[2].ID})
	env.queueWrite("/api/queue/first", map[string]any{"key": key, "id": items[3].ID})
	wantTexts(t, "after edit, remove, first", textsOf(env.queueOf(key)), []string{"on its way", "three", "one, edited"})
	out := env.queueWrite("/api/queue/pull", map[string]any{"key": key})
	if out["text"] != "one, edited" || env.eng.queue.draft(key).Text != "one, edited" {
		t.Fatalf("pulled %v; draft %q", out["text"], env.eng.queue.draft(key).Text)
	}
	// A click on a message takes that one, after whatever the draft holds.
	env.enqueue(key, "four", "five")
	four := env.queueOf(key)[2].ID
	if err := env.eng.queue.saveDraft(key, "typed first \n", nil); err != nil {
		t.Fatal(err)
	}
	if out := env.queueWrite("/api/queue/pull", map[string]any{"key": key, "id": four}); out["text"] != "four" {
		t.Fatalf("pulled %v, want four", out["text"])
	}
	if d := env.eng.queue.draft(key).Text; d != "typed first\n\nfour" {
		t.Fatalf("draft %q: what was typed must stay, the message after it", d)
	}
	wantTexts(t, "after taking one from the middle", textsOf(env.queueOf(key)), []string{"on its way", "three", "five"})
	wantTexts(t, "sent so far", f.sent, []string{"on its way"})
}

// A message typed in directly holds the queue until the agent picks it
// up, and is refused while the queue holds the chat.
func TestQueueSharesTheGateWithDirectSends(t *testing.T) {
	env := newTestEnv(t)
	f := env.fakeQueue()
	key := env.agent("block:d1")
	if code, out := env.call(http.MethodPost, "/api/send", bearerCred, map[string]any{"key": key, "text": "typed"}); code != http.StatusOK {
		t.Fatalf("direct send: %d %v", code, out)
	}
	env.enqueue(key, "queued")
	wantTexts(t, "the queue waits for the direct send's pickup", f.sent, []string{"typed"})
	if code, _ := env.call(http.MethodPost, "/api/send", bearerCred, map[string]any{"key": key, "text": "again"}); code != http.StatusConflict {
		t.Fatalf("a second direct send while one is on its way: status %d", code)
	}
	env.said(key, "typed")
	env.setState(key, "idle")
	env.eng.drainQueues()
	wantTexts(t, "the queue goes once it arrived", f.sent, []string{"typed", "queued"})
}

// A page's own saved box comes in once per message, however often the
// page retries, and never over what the engine already keeps.
func TestQueueImport(t *testing.T) {
	env := newTestEnv(t)
	f := env.fakeQueue()
	key := env.agent("block:i1")
	env.setState(key, "working")
	if err := env.eng.queue.saveDraft(key, "newer draft", nil); err != nil {
		t.Fatal(err)
	}
	body := map[string]any{"key": key, "draft": "old draft", "queue": []map[string]any{
		{"id": "mx1", "text": "kept one"}, {"id": "mx2", "text": "caught", "sending": true, "seen": 2},
	}}
	for range 2 {
		env.queueWrite("/api/queue/import", body)
	}
	items := env.queueOf(key)
	wantTexts(t, "imported once", textsOf(items), []string{"kept one", "caught"})
	if items[1].State != store.ItemSending || items[1].Seen != 2 {
		t.Fatalf("mid-send item: %+v", items[1])
	}
	if d := env.eng.queue.draft(key); d.Text != "newer draft" {
		t.Fatalf("draft %q: the engine's own should win", d.Text)
	}
	gone := map[string]any{"key": "agent:block:gone", "draft": "for a chat that closed", "chips": []map[string]any{{"name": "0123456789abcdef.png", "path": "/u/0123456789abcdef.png"}}}
	env.queueWrite("/api/queue/import", gone)
	if d := env.eng.queue.draft("agent:block:gone"); d.Text == "" || len(d.Chips) != 1 {
		t.Fatalf("draft of a closed chat: %+v", d)
	}
	wantTexts(t, "nothing sent", f.sent, []string{})
}

// Drafts keep text and valid image chips only.
func TestDraftSave(t *testing.T) {
	env := newTestEnv(t)
	key := env.agent("block:s1")
	chip := map[string]any{"name": "0123456789abcdef.png", "path": "/u/0123456789abcdef.png"}
	env.queueWrite("/api/draft", map[string]any{"key": key, "draft": "half", "chips": []any{chip}})
	code, out := env.call(http.MethodGet, "/api/draft?key="+key, cookieCred, nil)
	if code != http.StatusOK || out["draft"] != "half" || len(out["chips"].([]any)) != 1 {
		t.Fatalf("GET /api/draft: %d %v", code, out)
	}
	bad := map[string]any{"name": "x.svg", "path": "/etc/x.svg"}
	if code, _ := env.call(http.MethodPost, "/api/draft", cookieCred, map[string]any{"key": key, "chips": []any{bad}}); code != http.StatusBadRequest {
		t.Fatalf("a chip that names no saved image: status %d", code)
	}
	env.restart()
	if d := env.eng.queue.draft(key); d.Text != "half" {
		t.Fatalf("after restart: %+v", d)
	}
}

// Queue writes take the app's cookie only from its own origin, or the
// bearer token, like a send.
func TestQueueAuth(t *testing.T) {
	env := newTestEnv(t)
	env.fakeQueue()
	var buf bytes.Buffer
	log.SetOutput(&buf)
	key := env.agent("block:a1")
	env.setState(key, "working")
	r := env.request(http.MethodPost, "/api/queue/add", noCred, nil)
	r.AddCookie(&http.Cookie{Name: cookieName, Value: testToken})
	if w := env.serve(r); w.Code != http.StatusForbidden {
		t.Fatalf("cookie write without origin: %d", w.Code)
	}
	if code, out := env.call(http.MethodPost, "/api/queue/add", bearerCred, map[string]any{"key": key, "text": "from a script"}); code != http.StatusOK {
		t.Fatalf("bearer write: %d %v", code, out)
	}
	if code, _ := env.call(http.MethodPost, "/api/queue/add", noCred, map[string]any{"key": key, "text": "x"}); code != http.StatusUnauthorized {
		t.Fatalf("no credentials: %d", code)
	}
	if !strings.Contains(buf.String(), "queued \""+key+"\"") || !strings.Contains(buf.String(), "via bearer token") {
		t.Fatalf("the write was not logged with what sent it: %q", buf.String())
	}
}

// A restart in a new pane (bypass mode) takes the chat's queue and draft
// along to its new key.
func TestQueueFollowsARestartedAgent(t *testing.T) {
	env := newTestEnv(t)
	env.fakeQueue()
	old := env.agent("block:old")
	env.setState(old, "working")
	env.enqueue(old, "carry me")
	if err := env.eng.queue.saveDraft(old, "typed", nil); err != nil {
		t.Fatal(err)
	}
	if err := env.eng.queue.rekey(old, "agent:block:new"); err != nil {
		t.Fatal(err)
	}
	wantTexts(t, "new key", textsOf(env.queueOf("agent:block:new")), []string{"carry me"})
	wantTexts(t, "old key", textsOf(env.queueOf(old)), []string{})
	if env.eng.queue.draft("agent:block:new").Text != "typed" || env.eng.queue.draft(old).Text != "" {
		t.Fatal("the draft did not move")
	}
}

// Recording and reading queue problems from concurrent goroutines (e.g. bypass
// restart + SSE tick) stays race-free.
func TestRecordAndTakeProblemConcurrent(t *testing.T) {
	env := newTestEnv(t)
	q := env.eng.queue
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			q.recordProblem("queue rekey failed")
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			_ = q.takeProblem()
		}
	}()
	wg.Wait()
	q.recordProblem("final problem")
	if got := q.takeProblem(); got != "final problem" {
		t.Fatalf("takeProblem() = %q, want %q", got, "final problem")
	}
	if got := q.takeProblem(); got != "" {
		t.Fatalf("second takeProblem() = %q, want empty", got)
	}
}
