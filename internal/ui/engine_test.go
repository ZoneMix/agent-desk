package ui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"agentdesk/internal/agents"
	"agentdesk/internal/store"
)

type archiveCall struct {
	Auth string
	Key  string
	Stop bool
}

func useEngineServer(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGENTDESK_PORT", u.Port())
	return srv
}

type mockEngine struct {
	mu           sync.Mutex
	archiveCalls []archiveCall
	queues       map[string][]store.QueueItem
	removed      []string
	failRemoveID string
	nextID       int
	srv          *httptest.Server
}

func newMockEngine(t *testing.T) *mockEngine {
	t.Helper()
	me := &mockEngine{queues: map[string][]store.QueueItem{}}
	me.srv = useEngineServer(t, me.handle)
	return me
}

func (me *mockEngine) handle(w http.ResponseWriter, r *http.Request) {
	me.mu.Lock()
	defer me.mu.Unlock()
	auth := r.Header.Get("Authorization")
	switch r.Method + " " + r.URL.Path {
	case "POST /api/archive":
		var body struct {
			Key  string `json:"key"`
			Stop bool   `json:"stop"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		me.archiveCalls = append(me.archiveCalls, archiveCall{Auth: auth, Key: body.Key, Stop: body.Stop})
		_ = json.NewEncoder(w).Encode(map[string]bool{"ok": true})
	case "GET /api/queue":
		key := r.URL.Query().Get("key")
		items := append([]store.QueueItem(nil), me.queues[key]...)
		_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
	case "POST /api/queue/add":
		var body struct {
			Key  string `json:"key"`
			Text string `json:"text"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		me.nextID++
		item := store.QueueItem{ID: fmt.Sprintf("q%d", me.nextID), Text: body.Text, State: store.ItemWaiting}
		me.queues[body.Key] = append(me.queues[body.Key], item)
		items := append([]store.QueueItem(nil), me.queues[body.Key]...)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "item": item, "items": items})
	case "POST /api/queue/remove":
		var body struct {
			Key string `json:"key"`
			ID  string `json:"id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if me.failRemoveID != "" && body.ID == me.failRemoveID {
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"error":"already sending"}`))
			return
		}
		me.removed = append(me.removed, body.ID)
		var keep []store.QueueItem
		for _, it := range me.queues[body.Key] {
			if it.ID != body.ID {
				keep = append(keep, it)
			}
		}
		me.queues[body.Key] = keep
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "items": keep})
	default:
		http.NotFound(w, r)
	}
}

// Archiving a running agent from the TUI routes through POST /api/archive so
// the engine remains the single writer of archive.json and broadcasts to GUI clients.
func TestArchiveRoutesThroughEngineAndStops(t *testing.T) {
	fakeHome(t)
	eng := newMockEngine(t)
	m := start(t, 120, 40, agent("block:a1", "alpha", "idle"))

	press(m, ".")
	typeText(m, "archive")
	deliver(m, press(m, "enter")...)
	deliver(m, press(m, "y")...)

	eng.mu.Lock()
	calls := append([]archiveCall(nil), eng.archiveCalls...)
	eng.mu.Unlock()
	if len(calls) != 1 {
		t.Fatalf("engine archive calls = %d, want 1", len(calls))
	}
	if !strings.HasPrefix(calls[0].Auth, "Bearer ") || calls[0].Key != "agent:block:a1" || !calls[0].Stop {
		t.Fatalf("archive call = %+v, want Bearer + agent:block:a1 + stop=true", calls[0])
	}
	if local := agentCalls(t); len(local) > 0 {
		t.Fatalf("local agentdesk stop ran even though engine handled stop: %q", local)
	}
}

// When the engine is not running, archiving still falls back to writing archive.json locally.
func TestArchiveFallsBackLocallyWhenEngineDown(t *testing.T) {
	fakeHome(t)
	a := agent("block:a2", "alpha", "idle")
	m := start(t, 120, 40, a)

	press(m, ".")
	typeText(m, "archive")
	deliver(m, press(m, "enter")...)
	deliver(m, press(m, "n")...)

	arch, err := store.LoadArchive()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := arch[a.ArchiveKey()]; !ok {
		t.Fatalf("archive.json missing %q after offline fallback: %v", a.ArchiveKey(), arch)
	}
}

// Queueing in the TUI hands messages to the engine's durable queue, syncs items
// queued from other clients (Mac app/web), clears via the engine, and never
// double-sends from the TUI once the engine owns the queue.
func TestQueueSyncsWithEngineAndAvoidsDoubleSend(t *testing.T) {
	fakeHome(t)
	eng := newMockEngine(t)
	busy := agent("block:q1", "alpha", "working")
	m := start(t, 120, 40, busy)

	deliver(m, press(m, "enter")...)
	paste(m, "from tui")
	deliver(m, press(m, "enter")...)

	eng.mu.Lock()
	gotItems := append([]store.QueueItem(nil), eng.queues["agent:block:q1"]...)
	eng.mu.Unlock()
	if len(gotItems) != 1 || gotItems[0].Text != "from tui" {
		t.Fatalf("engine queue = %+v, want [from tui]", gotItems)
	}
	if s := screenText(m); !strings.Contains(s, "Queued 1 from tui") {
		t.Fatalf("TUI does not show engine-queued item:\n%s", s)
	}
	if len(m.panes[0].queue) != 0 {
		t.Fatalf("local fallback queue was not cleared after engine took ownership: %q", m.panes[0].queue)
	}

	eng.mu.Lock()
	eng.queues["agent:block:q1"] = append(eng.queues["agent:block:q1"], store.QueueItem{
		ID: "q-mac", Text: "from mac", State: store.ItemWaiting,
	})
	eng.mu.Unlock()

	idle := agent("block:q1", "alpha", "idle")
	_, cmd := m.Update(agentsMsg{list: []agents.Agent{idle}})
	deliver(m, cmd)

	if calls := agentCalls(t); len(calls) > 0 {
		t.Fatalf("TUI sent locally even though engine owns the queue: %q", calls)
	}
	if s := screenText(m); !strings.Contains(s, "Queued 2 from tui") {
		t.Fatalf("TUI did not sync Mac-queued item (want Queued 2):\n%s", s)
	}

	deliver(m, press(m, "ctrl+u")...)
	eng.mu.Lock()
	rem := append([]string(nil), eng.removed...)
	left := append([]store.QueueItem(nil), eng.queues["agent:block:q1"]...)
	eng.mu.Unlock()
	if !slices.Equal(rem, []string{"q1", "q-mac"}) || len(left) != 0 {
		t.Fatalf("ctrl+u removed=%v left=%+v, want [q1 q-mac] and empty", rem, left)
	}
	if s := screenText(m); strings.Contains(s, "Queued ") {
		t.Fatalf("Queued banner still shown after ctrl+u:\n%s", s)
	}
}

// A non-connectivity error from /api/queue/add drops the optimistic entry,
// restores the text into an empty composer, and reports the server's message.
func TestQueueRejectionRestoresComposer(t *testing.T) {
	fakeHome(t)
	useEngineServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/queue/add" {
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"error":"queue is full"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
	})

	m := start(t, 120, 40, agent("block:q3", "alpha", "working"))
	deliver(m, press(m, "enter")...)
	paste(m, "too many")
	deliver(m, press(m, "enter")...)

	if got := composer(m); got != "too many" {
		t.Fatalf("composer = %q, want rejected message restored", got)
	}
	if len(m.panes[0].queue) != 0 {
		t.Fatalf("optimistic local queue entry was not dropped: %q", m.panes[0].queue)
	}
	if !strings.Contains(m.notice, "queue is full") {
		t.Fatalf("notice = %q, want error from engine", m.notice)
	}
}

// A non-connectivity error from /api/archive reverts the optimistic sidebar toggle
// safely even if an intervening agents refresh reloaded archive.json from disk.
func TestArchiveErrorRevertSafeAfterInterveningAgentsRefresh(t *testing.T) {
	fakeHome(t)
	useEngineServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"disk full"}`))
	})

	a := agent("block:a3", "alpha", "idle")
	m := start(t, 120, 40, a)
	press(m, ".")
	typeText(m, "archive")
	deliver(m, press(m, "enter")...)
	cmds := press(m, "n")

	// Simulate an intervening agentsMsg reloading empty archive.json from disk before archiveCmd replies.
	m.Update(agentsMsg{list: []agents.Agent{a}, archive: store.Archive{}, hasArchive: true})
	deliver(m, cmds...)

	if _, archived := m.archive[a.ArchiveKey()]; archived {
		t.Fatal("revert re-archived the chat after an intervening disk reload")
	}
	if !strings.Contains(m.notice, "disk full") {
		t.Fatalf("notice = %q, want engine error", m.notice)
	}
}

// Clearing a multi-item queue continues removing remaining items when an earlier
// item returns 409 (already sending) and reconciles the remaining state.
func TestQueueClearContinuesAfterPartialFailure(t *testing.T) {
	fakeHome(t)
	eng := newMockEngine(t)
	eng.failRemoveID = "q1"
	eng.queues["agent:block:q4"] = []store.QueueItem{
		{ID: "q1", Text: "first", State: store.ItemWaiting},
		{ID: "q2", Text: "second", State: store.ItemWaiting},
	}

	m := start(t, 120, 40, agent("block:q4", "alpha", "working"))
	deliver(m, press(m, "enter")...)
	deliver(m, press(m, "ctrl+u")...)

	eng.mu.Lock()
	rem := append([]string(nil), eng.removed...)
	left := append([]store.QueueItem(nil), eng.queues["agent:block:q4"]...)
	eng.mu.Unlock()
	if !slices.Equal(rem, []string{"q2"}) || len(left) != 1 || left[0].ID != "q1" {
		t.Fatalf("partial clear removed=%v left=%+v, want [q2] removed and q1 remaining", rem, left)
	}
	if len(m.engineQueues["agent:block:q4"]) != 1 {
		t.Fatalf("TUI did not reconcile remaining item after partial clear: %+v", m.engineQueues["agent:block:q4"])
	}
}

// If the engine stops after syncing a queue, stale engineQueues entries are cleared
// so local fallback queueing and draining remain unblocked.
func TestQueueSyncedClearsStaleStateWhenEngineStops(t *testing.T) {
	fakeHome(t)
	eng := newMockEngine(t)
	eng.queues["agent:block:q5"] = []store.QueueItem{
		{ID: "q1", Text: "stale", State: store.ItemSending},
	}

	m := start(t, 120, 40, agent("block:q5", "alpha", "working"))
	deliver(m, press(m, "enter")...)
	if !m.hasEngineQueue("agent:block:q5") {
		t.Fatal("expected synced engine queue before shutdown")
	}

	eng.srv.Close() // engine stops
	_, cmd := m.Update(agentsMsg{list: []agents.Agent{agent("block:q5", "alpha", "working")}})
	deliver(m, cmd)

	if m.hasEngineQueue("agent:block:q5") {
		t.Fatalf("stale engine queue survived engine stop: %+v", m.engineQueues["agent:block:q5"])
	}
}

// Leading / and ! commands queued while busy stay in the local TUI queue rather
// than hitting the engine's Bearer-token command guard (403).
func TestSlashCommandQueuesLocallyInsteadOfBearer403(t *testing.T) {
	fakeHome(t)
	eng := newMockEngine(t)
	m := start(t, 120, 40, agent("block:q6", "alpha", "working"))
	deliver(m, press(m, "enter")...)
	paste(m, "/compact")
	deliver(m, press(m, "enter")...)

	eng.mu.Lock()
	engItems := append([]store.QueueItem(nil), eng.queues["agent:block:q6"]...)
	eng.mu.Unlock()
	if len(engItems) != 0 {
		t.Fatalf("slash command should stay in local TUI queue, not engine Bearer API: %+v", engItems)
	}
	if !slices.Equal(m.panes[0].queue, []string{"/compact"}) {
		t.Fatalf("local queue = %q, want [/compact]", m.panes[0].queue)
	}
}
