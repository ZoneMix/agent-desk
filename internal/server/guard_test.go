package server

import (
	"bytes"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentdesk/internal/agents"
	"agentdesk/internal/projects"
)

func TestStartsCommand(t *testing.T) {
	for text, want := range map[string]bool{
		"/compact": true, "  /compact": true, "\n\n/model x": true, "\t!ls": true, "!id": true,
		"\x01/compact": true, "\x1b/compact": true, "\u200b/compact": true, "\ufeff!id": true,
		"hello /compact": false, "a/b": false, "": false, "why!": false,
	} {
		if got := startsCommand(text); got != want {
			t.Errorf("startsCommand(%q) = %v, want %v", text, got, want)
		}
	}
}

// logged captures server.log lines for one test.
func logged(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(prev) })
	return &buf
}

// asOwnChat makes block the caller's own chat, as the peer check would find.
func asOwnChat(t *testing.T, block string) {
	t.Helper()
	was := callerIsAgent
	callerIsAgent = func(_ *http.Request, a agents.Agent) bool { return a.BlockID == block }
	t.Cleanup(func() { callerIsAgent = was })
}

// Over the bearer token an agent cannot type a slash or shell command into
// another agent; the app can, and an agent can into its own chat.
func TestBearerCommandText(t *testing.T) {
	env := newTestEnv(t)
	logs := logged(t)
	own, other, third := env.agent("block:a1"), env.agent("block:a2"), env.agent("block:a3")
	asOwnChat(t, "block:a1")
	for _, text := range []string{"/compact", "  !id", "\x01/compact"} {
		if status, body := env.call("POST", "/api/send", bearerCred, map[string]any{"key": other, "text": text}); status != http.StatusForbidden {
			t.Errorf("bearer %q to another chat: status %d (%v)", text, status, body)
		}
	}
	if strings.Contains(env.calls(), "agentdesk send") {
		t.Fatalf("a refused command was typed:\n%s", env.calls())
	}
	if !strings.Contains(logs.String(), `refused command text "agent:block:a2" "/compact" via bearer token`) {
		t.Errorf("the refusal was not logged:\n%s", logs)
	}
	sends := []struct {
		c    cred
		key  string
		text string
	}{
		{bearerCred, other, "please look at /tmp/x"},
		{bearerCred, own, "/compact"},
		{cookieCred, third, "/compact"}, // a third chat: one message is on its way to each at a time (queuedrain.go)
	}
	for _, s := range sends {
		if status, body := env.call("POST", "/api/send", s.c, map[string]any{"key": s.key, "text": s.text}); status != http.StatusOK {
			t.Errorf("%q to %s: status %d (%v)", s.text, s.key, status, body)
		}
	}
	if n := strings.Count(env.calls(), "agentdesk send"); n != len(sends) {
		t.Errorf("%d sends reached the CLI, want %d:\n%s", n, len(sends), env.calls())
	}
}

// adesk steers threads and starts them with a task that is typed into the
// new thread: neither may carry a command over the bearer token.
func TestBearerCommandToThreads(t *testing.T) {
	env := newTestEnv(t)
	p := env.project(filepath.Join(env.home, "demo"))
	env.agent("block:t1")
	env.eng.mu.Lock()
	p.Threads = append(p.Threads, &projects.Thread{ID: "t1", Title: "Thread", Agent: "claude", Prompt: "task", Ref: projects.Ref{BlockID: "block:t1"}})
	env.eng.mu.Unlock()
	steer := map[string]any{"project": p.ID, "thread": "t1", "text": "/clear"}
	if status, body := env.call("POST", "/api/threads/send", bearerCred, steer); status != http.StatusForbidden {
		t.Errorf("threads/send: status %d (%v)", status, body)
	}
	task := map[string]any{"project": p.ID, "title": "New", "prompt": "!rm -rf build"}
	if status, body := env.call("POST", "/api/threads/new", bearerCred, task); status != http.StatusForbidden {
		t.Errorf("threads/new: status %d (%v)", status, body)
	}
	if status, body := env.call("POST", "/api/threads/send", cookieCred, steer); status != http.StatusOK {
		t.Errorf("threads/send from the app: status %d (%v)", status, body)
	}
	if status, body := env.call("POST", "/api/threads/new", cookieCred, task); status != http.StatusOK {
		t.Errorf("threads/new from the app: status %d (%v)", status, body)
	}
}

func TestPeerHelpers(t *testing.T) {
	if port, ok := loopbackPort("127.0.0.1:52011"); !ok || port != 52011 {
		t.Errorf("loopbackPort = %d, %v", port, ok)
	}
	if _, ok := loopbackPort("192.0.2.1:1234"); ok {
		t.Error("a non-loopback peer was accepted")
	}
	// lsof lists both ends, and any other loopback socket with the port.
	lsof := "p100\nf7\nn127.0.0.1:47321->127.0.0.1:52011\np200\nf3\nn127.0.0.1:52011->127.0.0.1:47321\np300\nf4\nn127.0.0.1:52011->127.0.0.1:9000\n"
	if got := pidsHolding(lsof, "127.0.0.1:52011->127.0.0.1:47321"); len(got) != 1 || got[0] != 200 {
		t.Errorf("pidsHolding = %v, want only the client end, 200", got)
	}
	parents := parentTable("  300   200\n  200   100\n  100     1\n  400     1\n")
	if !descends(parents, 300, 100) || !descends(parents, 100, 100) || descends(parents, 400, 100) || descends(parents, 100, 300) {
		t.Error("descends got the process tree wrong")
	}
	loop := map[int]int{5: 6, 6: 5}
	if descends(loop, 5, 99) {
		t.Error("a parent loop matched")
	}
}

// /api/model and /api/effort type /model or /effort into the pane, so over
// the bearer token they too reach only the caller's own chat.
func TestBearerSettingOnlyOwnChat(t *testing.T) {
	env := newTestEnv(t)
	if err := os.WriteFile(filepath.Join(env.home, "screen.txt"), []byte(pickerScreen), 0o600); err != nil { // the picker opens at once
		t.Fatal(err)
	}
	logs := logged(t)
	own, other := env.agent("block:a1"), env.agent("block:a2")
	asOwnChat(t, "block:a1")
	for _, path := range []string{"/api/model", "/api/effort"} {
		value := map[string]string{"/api/model": "claude-haiku-5-5", "/api/effort": "high"}[path]
		if status, body := env.call("POST", path, bearerCred, map[string]any{"key": other, "value": value}); status != http.StatusForbidden {
			t.Errorf("%s to another chat: status %d (%v)", path, status, body)
		}
		if status, _ := env.call("POST", path, bearerCred, map[string]any{"key": own, "value": value}); status == http.StatusForbidden {
			t.Errorf("%s to its own chat was refused", path)
		}
	}
	if strings.Contains(env.calls(), "send block:a2") {
		t.Fatalf("typed into another chat:\n%s", env.calls())
	}
	if !strings.Contains(logs.String(), `refused model change "agent:block:a2"`) {
		t.Errorf("the refusal was not logged:\n%s", logs)
	}
}

// Queued messages are typed later by the engine, so the same rule holds when
// they are queued, edited or brought in.
func TestBearerCommandTextInTheQueue(t *testing.T) {
	env := newTestEnv(t)
	env.fakeQueue()
	own, other := env.agent("block:a1"), env.agent("block:a2")
	env.setState(own, "working") // both busy, so nothing is sent while the test runs
	env.setState(other, "working")
	asOwnChat(t, "block:a1")
	if status, body := env.call("POST", "/api/queue/add", bearerCred, map[string]any{"key": other, "text": "/clear"}); status != http.StatusForbidden {
		t.Errorf("bearer command queued for another chat: status %d (%v)", status, body)
	}
	if status, body := env.call("POST", "/api/queue/add", bearerCred, map[string]any{"key": own, "text": "/compact"}); status != http.StatusOK {
		t.Errorf("bearer command queued for its own chat: status %d (%v)", status, body)
	}
	if status, body := env.call("POST", "/api/queue/add", cookieCred, map[string]any{"key": other, "text": "/compact"}); status != http.StatusOK {
		t.Errorf("the app queueing a command: status %d (%v)", status, body)
	}
	if status, body := env.call("POST", "/api/queue/import", bearerCred, map[string]any{"key": other, "queue": []map[string]any{{"id": "x", "text": "!id"}}}); status != http.StatusForbidden {
		t.Errorf("bearer import: status %d (%v)", status, body)
	}
}
