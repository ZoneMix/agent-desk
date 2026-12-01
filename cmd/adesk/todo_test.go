package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testToken = "0123456789abcdef0123456789abcdef" // gitleaks:allow

type seen struct {
	path, auth string
	body       map[string]any
}

// fakeEngine answers adesk's requests with reply and records each one. The
// engine's port and token come from the same places adesk reads them (a
// test HOME); PATH is empty so nothing can start a real engine.
func fakeEngine(t *testing.T, reply string) *[]seen {
	t.Helper()
	var got []seen
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		s := seen{path: r.URL.Path, auth: r.Header.Get("Authorization"), body: map[string]any{}}
		if err := json.Unmarshal(data, &s.body); err != nil {
			t.Errorf("unreadable body %q", data)
		}
		got = append(got, s)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(reply))
	}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	state := filepath.Join(home, ".local", "state", "agentdesk")
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "ui-token"), []byte(testToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("AGENTDESK_PORT", u.Port())
	t.Setenv("PATH", t.TempDir())
	t.Setenv("REX_BLOCK", "block:0000aaaa-1111")
	return &got
}

func runOut(t *testing.T, stdin string, args ...string) string {
	t.Helper()
	var out bytes.Buffer
	if err := runTodo(args, strings.NewReader(stdin), &out); err != nil {
		t.Fatalf("adesk todo %v: %v", args, err)
	}
	return out.String()
}

// Each command sends its own chat's block and the token.
func TestTodoCommands(t *testing.T) {
	got := fakeEngine(t, `{"item":{"id":12,"status":"done"}}`)
	runOut(t, "", "done", "#12", "--note", "fixed in the router")
	runOut(t, "", "start", "13")
	runOut(t, "", "note", "14", "waiting", "on", "the", "copy")
	runOut(t, "", "add", "--parent", "12", "write", "the", "test")
	want := []map[string]any{
		{"op": "done", "id": 12.0, "note": "fixed in the router"},
		{"op": "start", "id": 13.0},
		{"op": "note", "id": 14.0, "note": "waiting on the copy"},
		{"op": "add", "parent": 12.0, "text": "write the test"},
	}
	if len(*got) != len(want) {
		t.Fatalf("%d calls, want %d", len(*got), len(want))
	}
	for i, w := range want {
		s := (*got)[i]
		if s.path != "/api/todos/agent" || s.auth != "Bearer "+testToken || s.body["block"] != "block:0000aaaa-1111" {
			t.Errorf("call %d: %+v", i, s)
		}
		for k, v := range w {
			if s.body[k] != v {
				t.Errorf("call %d: %s = %v, want %v", i, k, s.body[k], v)
			}
		}
	}
	var out bytes.Buffer
	if err := runTodo([]string{"done", "soon"}, nil, &out); err == nil {
		t.Error("a word is not a request number")
	}
	t.Setenv("REX_BLOCK", "")
	if err := runTodo([]string{"list"}, nil, &out); err == nil || !strings.Contains(err.Error(), "REX_BLOCK") {
		t.Errorf("outside a pane: %v", err)
	}
}

func TestTodoList(t *testing.T) {
	fakeEngine(t, `{"counts":{"open":2,"doing":1,"done":1,"total":4},"items":[
		{"id":4,"parent":2,"text":"update the docs","status":"open"},
		{"id":3,"parent":2,"text":"add a retry flag","status":"doing","note":"half done"},
		{"id":2,"text":"Two more:\n- add a retry flag\n- update the docs","status":"doing"},
		{"id":1,"text":"Fix the login redirect","status":"done","note":"fixed"}]}`)
	out := runOut(t, "", "list")
	want := "Requests in this chat: 1 of 4 done.\n#3 [in progress] (part of #2) add a retry flag\n    note: half done\n#4 [open] (part of #2) update the docs\n"
	if out != want {
		t.Fatalf("list:\n%s\nwant:\n%s", out, want)
	}
	if all := runOut(t, "", "list", "--all"); !strings.HasPrefix(all, "Requests in this chat: 1 of 4 done.\n#1 [done] Fix the login redirect\n    note: fixed\n#2 [in progress]") {
		t.Fatalf("list --all:\n%s", all)
	}
}

// Pre-tracking items are not counted in "N of M done", so default list hides
// them instead of showing open rows under "0 of 0 done"; --all labels them.
func TestTodoListSkipsEarlierByDefault(t *testing.T) {
	fakeEngine(t, `{"counts":{"open":0,"doing":0,"done":0,"total":0},"items":[
		{"id":1,"text":"Old ask from before tracking","status":"open","earlier":true}]}`)
	out := runOut(t, "", "list")
	want := "Requests in this chat: 0 of 0 done.\nNothing open.\n"
	if out != want {
		t.Fatalf("list:\n%s\nwant:\n%s", out, want)
	}
	all := runOut(t, "", "list", "--all")
	if !strings.Contains(all, "(before tracking)") || !strings.Contains(all, "Old ask from before tracking") {
		t.Fatalf("list --all:\n%s", all)
	}
}

// The hook command passes the hook's JSON on and prints only the engine's
// answer, or nothing when there is none.
func TestTodoHook(t *testing.T) {
	got := fakeEngine(t, `{"output":{"decision":"block","reason":"keep going"}}`)
	in := `{"session_id":"s1","transcript_path":"/t/s1.jsonl","cwd":"/w","stop_hook_active":true,"hook_event_name":"Stop"}`
	if out := runOut(t, in, "hook", "stop"); out != `{"decision":"block","reason":"keep going"}`+"\n" {
		t.Fatalf("output %q", out)
	}
	b := (*got)[0].body
	if (*got)[0].path != "/api/todos/hook" || b["event"] != "stop" || b["session"] != "s1" || b["stopActive"] != true || b["transcript"] != "/t/s1.jsonl" {
		t.Fatalf("sent %+v", b)
	}
	fakeEngine(t, `{"output":null}`)
	if out := runOut(t, in, "hook", "prompt"); out != "" {
		t.Fatalf("nothing to add printed %q", out)
	}
	t.Setenv("AGENTDESK_PORT", "1") // nothing listens: it fails at once, starting nothing
	var out bytes.Buffer
	if err := runTodo([]string{"hook", "stop"}, strings.NewReader(in), &out); err == nil || out.Len() != 0 {
		t.Fatalf("engine down: err %v, out %q", err, out.String())
	}
}

func TestTodoHookMultiAgentFields(t *testing.T) {
	got := fakeEngine(t, `{"output":{"decision":"continue","reason":"finish it"}}`)
	agyIn := `{"conversationId":"conv-1","transcriptPath":"/t/transcript_full.jsonl","cwd":"/w","lastUserInput":"Fix bug","continuationActive":true,"terminationReason":"NO_TOOL_CALL","invocationNum":2}`
	if out := runOut(t, agyIn, "hook", "stop", "--agent", "agy"); out != `{"decision":"continue","reason":"finish it"}`+"\n" {
		t.Fatalf("output %q", out)
	}
	b := (*got)[0].body
	if b["agent"] != "agy" || b["event"] != "stop" || b["session"] != "conv-1" || b["transcript"] != "/t/transcript_full.jsonl" ||
		b["prompt"] != "Fix bug" || b["stopActive"] != true || b["terminationReason"] != "NO_TOOL_CALL" || b["invocationNum"] != 2.0 {
		t.Fatalf("sent %+v", b)
	}
}
