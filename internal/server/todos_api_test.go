package server

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentdesk/internal/projects"
	"agentdesk/internal/transcript"
)

const (
	blockA = "block:0000aaaa-1111"
	blockB = "block:0000bbbb-2222"
)

// prompt is a transcript line for a message the person sent, a minute from
// now so it is after tracking began.
func prompt(id, text string) string {
	ts := time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano)
	return fmt.Sprintf(`{"type":"user","uuid":%q,"timestamp":%q,"message":{"content":%q}}`, id, ts, text)
}

// queued is a transcript line for a message typed while the agent was busy.
func queued(id, text string) string {
	ts := time.Now().Add(2 * time.Minute).UTC().Format(time.RFC3339Nano)
	return fmt.Sprintf(`{"type":"attachment","uuid":%q,"timestamp":%q,"attachment":{"type":"queued_command","prompt":%q,"commandMode":"prompt","humanTurn":true}}`, id, ts, text)
}

func appendTranscript(t *testing.T, path string, lines ...string) {
	t.Helper()
	mkdir(t, filepath.Dir(path))
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(strings.Join(lines, "\n") + "\n"); err != nil {
		t.Fatal(err)
	}
}

func (env *testEnv) agentTranscript(block string) string {
	return transcript.PathFor("claude", env.home, "sess-"+block, "")
}

func requestItems(t *testing.T, body map[string]any) []map[string]any {
	t.Helper()
	raw, _ := body["items"].([]any)
	out := make([]map[string]any, 0, len(raw))
	for _, it := range raw {
		out = append(out, it.(map[string]any))
	}
	return out
}

func listRequests(env *testEnv, key string) []map[string]any {
	env.t.Helper()
	status, body := env.call("GET", "/api/todos?key="+url.QueryEscape(key), cookieCred, nil)
	if status != http.StatusOK {
		env.t.Fatalf("list: %d %v", status, body)
	}
	return requestItems(env.t, body)
}

// Each message the person sends is on record, read from the transcript,
// and the chat's header count follows.
func TestRequestsAreCaptured(t *testing.T) {
	env := newTestEnv(t)
	key := env.agent(blockA)
	appendTranscript(t, env.agentTranscript(blockA),
		prompt("u1", "Fix the login redirect"),
		`{"type":"assistant","timestamp":"2026-01-01T00:00:00Z","message":{"content":[{"type":"text","text":"On it."}]}}`,
		`{"type":"user","uuid":"u2","isMeta":true,"timestamp":"2026-01-01T00:00:01Z","message":{"content":"Stop hook feedback: hidden"}}`,
		prompt("u3", "Two more:\n- add a retry flag\n- update the docs"),
		queued("q1", "And the footer, while you are at it"))
	items := listRequests(env, key)
	if len(items) != 5 || items[0]["text"] != "And the footer, while you are at it" || items[1]["text"] != "update the docs" || items[4]["text"] != "Fix the login redirect" || items[4]["status"] != "open" {
		t.Fatalf("items %v", items)
	}
	chats := env.state()["chats"].([]any)
	counts := chats[0].(map[string]any)["requests"].(map[string]any)
	if counts["total"] != 4.0 || counts["open"] != 4.0 {
		t.Fatalf("header counts %v", counts)
	}
	env.restart()
	env.agent(blockA)
	if again := listRequests(env, key); len(again) != 5 {
		t.Fatalf("after a restart: %d items", len(again))
	}
}

// The person's changes need the app's cookie; the token is refused.
func TestRequestWritesArePersonOnly(t *testing.T) {
	env := newTestEnv(t)
	key := env.agent(blockA)
	appendTranscript(t, env.agentTranscript(blockA), prompt("u1", "Fix the login redirect"))
	id := listRequests(env, key)[0]["id"]
	text := "Fix the login redirect on phones"
	writes := []struct {
		path string
		body map[string]any
	}{
		{"/api/todos/edit", map[string]any{"key": key, "id": id, "status": "dropped"}},
		{"/api/todos/edit", map[string]any{"key": key, "id": id, "text": text}},
		{"/api/todos/add", map[string]any{"key": key, "text": "A request typed in the app"}},
		{"/api/todos/settings", map[string]any{"key": key, "on": false}},
		{"/api/todos/settings", map[string]any{"all": true, "on": false}},
	}
	for _, w := range writes {
		if status, body := env.call("POST", w.path, bearerCred, w.body); status != http.StatusForbidden {
			t.Errorf("%s with the token: %d %v, want 403", w.path, status, body)
		}
	}
	for _, w := range writes {
		if status, body := env.call("POST", w.path, cookieCred, w.body); status != http.StatusOK {
			t.Errorf("%s from the app: %d %v", w.path, status, body)
		}
	}
	items := listRequests(env, key)
	if items[1]["text"] != text || items[1]["status"] != "dropped" || items[1]["by"] != "you" || items[0]["from"] != "person" {
		t.Fatalf("after the person's edits: %v", items)
	}
	_, body := env.call("GET", "/api/todos?key="+url.QueryEscape(key), cookieCred, nil)
	if body["gateOn"] != false || body["gateAllOn"] != false {
		t.Fatalf("switches %v", body)
	}
}

// adesk changes only its own chat's requests, and only with the token.
func TestAgentRequestsAreScoped(t *testing.T) {
	env := newTestEnv(t)
	keyA := env.agent(blockA)
	env.agent(blockB)
	appendTranscript(t, env.agentTranscript(blockA), prompt("u1", "Fix the login redirect"))
	id := listRequests(env, keyA)[0]["id"]
	done := map[string]any{"block": blockA, "op": "done", "id": id, "note": "fixed in the router"}
	if status, _ := env.call("POST", "/api/todos/agent", cookieCred, done); status != http.StatusForbidden {
		t.Fatalf("adesk route from the app: %d", status)
	}
	other := map[string]any{"block": blockB, "op": "done", "id": id}
	if status, body := env.call("POST", "/api/todos/agent", bearerCred, other); status != http.StatusNotFound {
		t.Fatalf("another chat's request: %d %v", status, body)
	}
	for _, bad := range []map[string]any{
		{"block": "block:0000cccc-3333", "op": "list"},
		{"op": "list"},
		{"block": blockA, "op": "drop", "id": id},
		{"block": blockA, "op": "note", "id": id},
	} {
		if status, _ := env.call("POST", "/api/todos/agent", bearerCred, bad); status == http.StatusOK {
			t.Errorf("%v: want a refusal", bad)
		}
	}
	if status, body := env.call("POST", "/api/todos/agent", bearerCred, done); status != http.StatusOK {
		t.Fatalf("done: %d %v", status, body)
	}
	add := map[string]any{"block": blockA, "op": "add", "parent": id, "text": "write the test"}
	if status, body := env.call("POST", "/api/todos/agent", bearerCred, add); status != http.StatusOK {
		t.Fatalf("add: %d %v", status, body)
	}
	status, body := env.call("POST", "/api/todos/agent", bearerCred, map[string]any{"block": blockA, "op": "list"})
	items := requestItems(t, body)
	if status != http.StatusOK || len(items) != 2 || items[0]["from"] != "agent" || items[1]["note"] != "fixed in the router" {
		t.Fatalf("list: %d %v", status, items)
	}
}

func hook(env *testEnv, c cred, body map[string]any) (int, map[string]any) {
	env.t.Helper()
	status, out := env.call("POST", "/api/todos/hook", c, body)
	o, _ := out["output"].(map[string]any)
	return status, o
}

// The hook's answers: context at a session start and with a prompt, and a
// block when the agent stops with requests it said nothing about, once.
func TestHookOutputs(t *testing.T) {
	env := newTestEnv(t)
	session := "5e55a0n0-0000-4000-8000-000000000001"
	path := transcript.PathFor("claude", env.home, session, "")
	appendTranscript(t, path, prompt("u1", "Fix the login redirect"))
	base := map[string]any{"block": blockA, "session": session, "cwd": env.home, "transcript": path}
	with := func(extra map[string]any) map[string]any {
		out := map[string]any{}
		for k, v := range base {
			out[k] = v
		}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	if status, _ := hook(env, cookieCred, with(map[string]any{"event": "session"})); status != http.StatusForbidden {
		t.Fatalf("hook from the app: %d", status)
	}
	if status, _ := hook(env, bearerCred, with(map[string]any{"event": "session", "transcript": "/etc/hosts"})); status != http.StatusBadRequest {
		t.Fatalf("a path that is not the transcript: %d", status)
	}
	_, out := hook(env, bearerCred, with(map[string]any{"event": "session", "source": "compact"}))
	ctx := out["hookSpecificOutput"].(map[string]any)
	if ctx["hookEventName"] != "SessionStart" || !strings.Contains(ctx["additionalContext"].(string), "[open] Fix the login redirect") {
		t.Fatalf("session start: %v", out)
	}
	appendTranscript(t, path, prompt("u2", "And the footer"))
	_, out = hook(env, bearerCred, with(map[string]any{"event": "prompt", "prompt": "And the footer"}))
	ctx = out["hookSpecificOutput"].(map[string]any)
	if ctx["hookEventName"] != "UserPromptSubmit" || !strings.Contains(ctx["additionalContext"].(string), "recorded this message as request #2") {
		t.Fatalf("prompt: %v", out)
	}
	_, out = hook(env, bearerCred, with(map[string]any{"event": "stop"}))
	if out["decision"] != "block" || !strings.Contains(out["reason"].(string), "#1 [open]") || !strings.Contains(out["reason"].(string), "#2 [in progress]") {
		t.Fatalf("first stop: %v", out)
	}
	if _, out = hook(env, bearerCred, with(map[string]any{"event": "stop", "stopActive": true})); out != nil {
		t.Fatalf("stop while continuing for a stop hook: %v", out)
	}
	if _, out = hook(env, bearerCred, with(map[string]any{"event": "stop"})); out != nil {
		t.Fatalf("second stop for the same list: %v", out)
	}
}

func TestHookMultiAgentAgyAndGrok(t *testing.T) {
	env := newTestEnv(t)
	// Antigravity (agy): prompt captured immediately before transcript flush,
	// mid-turn invocationNum > 1 suppressed, stop returns continue only on NO_TOOL_CALL.
	agySess := "a9a9a9a9-0000-4000-8000-000000000001"
	agyPath := transcript.PathFor("agy", env.home, agySess, "")
	agyBase := map[string]any{"agent": "agy", "block": blockA, "session": agySess, "cwd": env.home, "transcript": agyPath}
	agyCall := func(extra map[string]any) (int, map[string]any) {
		body := map[string]any{}
		for k, v := range agyBase {
			body[k] = v
		}
		for k, v := range extra {
			body[k] = v
		}
		return hook(env, bearerCred, body)
	}
	if status, _ := agyCall(map[string]any{"event": "session", "transcript": "/etc/hosts"}); status != http.StatusBadRequest {
		t.Fatalf("agy invalid transcript path: %d", status)
	}
	status, out := agyCall(map[string]any{"event": "prompt", "prompt": "Ship the fix", "invocationNum": 1})
	if status != http.StatusOK {
		t.Fatalf("agy prompt: %d %v", status, out)
	}
	steps, _ := out["injectSteps"].([]any)
	if len(steps) != 1 {
		t.Fatalf("agy injectSteps: %v", out)
	}
	msg := steps[0].(map[string]any)["systemMessage"].(map[string]any)["systemMessage"].(string)
	if !strings.Contains(msg, "request #1") {
		t.Fatalf("agy prompt reminder: %s", msg)
	}
	// Mid-turn invocationNum > 1 with same prompt must return empty {}.
	status, out = agyCall(map[string]any{"event": "prompt", "prompt": "Ship the fix", "invocationNum": 2})
	if status != http.StatusOK || len(out) != 0 {
		t.Fatalf("agy mid-turn prompt should return {}: %d %v", status, out)
	}
	// Background/subagent wakeup with invocationNum == 1 repeating the newest
	// prompt must return {} and never create a duplicate request.
	status, out = agyCall(map[string]any{"event": "prompt", "prompt": "Ship the fix", "invocationNum": 1})
	if status != http.StatusOK || len(out) != 0 {
		t.Fatalf("agy wakeup invocationNum=1 with same prompt should return {}: %d %v", status, out)
	}
	if got := env.eng.requests.tracker.Items("agent:" + agySess); len(got) != 1 {
		t.Fatalf("agy wakeup created duplicate request: %+v", got)
	}
	// Stop with non-NO_TOOL_CALL termination reason must not block.
	status, out = agyCall(map[string]any{"event": "stop", "terminationReason": "USER_CANCELED"})
	if status != http.StatusOK || len(out) != 0 {
		t.Fatalf("agy USER_CANCELED stop should not block: %d %v", status, out)
	}
	// Stop while background tasks are still running (fullyIdle: false) must not interrupt the wait.
	status, out = agyCall(map[string]any{"event": "stop", "terminationReason": "NO_TOOL_CALL", "fullyIdle": false})
	if status != http.StatusOK || len(out) != 0 {
		t.Fatalf("agy fullyIdle=false stop should not block: %d %v", status, out)
	}
	// Stop with NO_TOOL_CALL and fullyIdle=true blocks with decision="continue".
	status, out = agyCall(map[string]any{"event": "stop", "terminationReason": "NO_TOOL_CALL", "fullyIdle": true})
	if status != http.StatusOK || out["decision"] != "continue" || !strings.Contains(out["reason"].(string), "#1 [in progress]") {
		t.Fatalf("agy NO_TOOL_CALL stop: %d %v", status, out)
	}
	// Grok: transcript path validated under ~/.grok/sessions/, <user_query> captured.
	grokSess := "60606060-0000-4000-8000-000000000002"
	grokPath := transcript.PathFor("grok", env.home, grokSess, "")
	appendTranscript(t, grokPath, `{"type":"user","prompt_index":0,"content":"<user_query>Audit the hooks</user_query>"}`)
	status, out = hook(env, bearerCred, map[string]any{
		"agent": "grok", "block": blockB, "session": grokSess, "cwd": env.home, "transcript": grokPath,
		"event": "prompt", "prompt": "Audit the hooks",
	})
	if status != http.StatusOK {
		t.Fatalf("grok prompt: %d %v", status, out)
	}
	ctx := out["hookSpecificOutput"].(map[string]any)
	if ctx["hookEventName"] != "UserPromptSubmit" || !strings.Contains(ctx["additionalContext"].(string), "request #2") {
		t.Fatalf("grok prompt output: %v", out)
	}
}

// A project's view rolls up the requests of every chat in its folder.
func TestProjectRollUp(t *testing.T) {
	env := newTestEnv(t)
	key := env.agent(blockA)
	env.eng.projects = []*projects.Project{{ID: "p1", Name: "Demo", Dir: env.home}}
	appendTranscript(t, env.agentTranscript(blockA), prompt("u1", "Fix the login redirect"), prompt("u2", "Add dark mode"))
	listRequests(env, key)
	status, body := env.call("GET", "/api/todos/project?project=p1", cookieCred, nil)
	chats, _ := body["chats"].([]any)
	if status != http.StatusOK || len(chats) != 1 || body["counts"].(map[string]any)["total"] != 2.0 {
		t.Fatalf("roll-up: %d %v", status, body)
	}
	if c := chats[0].(map[string]any); c["live"] != key || len(c["items"].([]any)) != 2 {
		t.Fatalf("chat %v", c)
	}
	if status, _ := env.call("GET", "/api/todos/project?project=none", cookieCred, nil); status != http.StatusNotFound {
		t.Fatalf("unknown project: %d", status)
	}
}
