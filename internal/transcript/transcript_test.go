package transcript

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func appendFile(t *testing.T, path, text string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, r *Reader, path, agent string) Transcript {
	t.Helper()
	tr, err := r.Read(path, agent)
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

const sidechainLine = `{"type":"assistant","isSidechain":true,"timestamp":"T9","message":{"model":"claude-haiku-5-5","content":[{"type":"text","text":"Helper finished."}]}}`

func TestRead(t *testing.T) {
	cases := []struct {
		name, agent string
		lines       []string
		want        []Message
		meta        Meta
	}{
		{
			name:  "claude",
			agent: "claude",
			lines: []string{
				`{"type":"user","timestamp":"T1","message":{"content":"<system-reminder>hidden</system-reminder><pasted_content>Fix the login redirect</pasted_content>"}}`,
				`{"type":"assistant","timestamp":"T2","message":{"model":"claude-opus-5-5","content":[{"type":"text","text":"Running the tests."},{"type":"tool_use","id":"tu1","name":"Bash","input":{"command":"go test ./...","description":"Run tests"}}]}}`,
				`{"type":"user","timestamp":"T3","message":{"content":[{"type":"tool_result","tool_use_id":"tu1","content":[{"type":"text","text":"FAIL parser_test.go"}],"is_error":true}]}}`,
				sidechainLine,
				`{"type":"user","isMeta":true,"timestamp":"T4","origin":{"kind":"peer","name":"demo-orchestrator","body":"Start on the parser"},"message":{"content":"hidden"}}`,
				`{"type":"user","timestamp":"T5","message":{"content":"<cross-session-message from-name=\"demo-thread\">All tests pass</cross-session-message>"}}`,
				`{"type":"user","timestamp":"T6","message":{"content":[{"type":"text","text":"[Request interrupted by user]"}]}}`,
				`not json, a torn line`,
			},
			want: []Message{
				{Kind: KindUser, Text: "Fix the login redirect", TS: "T1"},
				{Kind: KindAssistant, Text: "Running the tests.", TS: "T2"},
				{Kind: KindTool, TS: "T2", Tools: []Tool{{ID: "tu1", Name: "Bash", Summary: "Run tests", Input: "go test ./...", Output: "FAIL parser_test.go", Failed: true}}},
				{Kind: KindUser, Text: "Start on the parser", From: "demo-orchestrator", TS: "T4"},
				{Kind: KindUser, Text: "All tests pass", From: "demo-thread", TS: "T5"},
				{Kind: KindUser, Text: "[Request interrupted by user]", TS: "T6"},
			},
			meta: Meta{Model: "claude-opus-5-5", InterruptedAt: "T6", ModelSeen: 1},
		},
		{
			name:  "grok",
			agent: "grok",
			lines: []string{
				`{"type":"user","content":"<user_query>Summarize main.go</user_query>"}`,
				`{"type":"user","content":"continue","synthetic_reason":"auto_continue"}`,
				`{"type":"assistant","content":"Reading it.","model_id":"grok-4.7","reasoning_effort":"high","tool_calls":[{"function":{"name":"read_file","arguments":"{\"path\":\"/home/user/project/main.go\"}"}}]}`,
			},
			want: []Message{
				{Kind: KindUser, Text: "Summarize main.go"},
				{Kind: KindAssistant, Text: "Reading it."},
				{Kind: KindTool, Tools: []Tool{{Name: "read_file", Summary: "main.go"}}},
			},
			meta: Meta{Model: "grok-4.7", Effort: "high", ModelSeen: 1, EffortSeen: 1},
		},
		{
			name:  "helper transcript is all sidechain",
			agent: HelperAgent,
			lines: []string{sidechainLine},
			want:  []Message{{Kind: KindAssistant, Text: "Helper finished.", TS: "T9"}},
			meta:  Meta{Model: "claude-haiku-5-5", ModelSeen: 1},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "session.jsonl")
			writeFile(t, path, strings.Join(c.lines, "\n")+"\n")
			got := read(t, NewReader(), path, c.agent)
			if !reflect.DeepEqual(got.Messages, c.want) {
				t.Errorf("messages:\n got %+v\nwant %+v", got.Messages, c.want)
			}
			if got.Meta != c.meta {
				t.Errorf("meta: got %+v, want %+v", got.Meta, c.meta)
			}
		})
	}
}

// The reader keeps a torn last line until the rest arrives, joins a later
// tool result to its call without changing a transcript it already returned,
// and starts over when the file shrinks.
func TestReadIncremental(t *testing.T) {
	const (
		call   = `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"tu1","name":"Bash","input":{"command":"ls"}}]}}`
		result = `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"tu1","content":"main.go"}]}}`
		prompt = `{"type":"user","message":{"content":"Next step"}}`
	)
	path := filepath.Join(t.TempDir(), "session.jsonl")
	r := NewReader()

	writeFile(t, path, call+"\n"+result[:20])
	first := read(t, r, path, "claude")
	if len(first.Messages) != 1 || first.Messages[0].Tools[0].Output != "" {
		t.Fatalf("before the result: %+v", first.Messages)
	}

	appendFile(t, path, result[20:]+"\n"+prompt[:10])
	second := read(t, r, path, "claude")
	if len(second.Messages) != 1 || second.Messages[0].Tools[0].Output != "main.go" {
		t.Fatalf("after the result: %+v", second.Messages)
	}
	if first.Messages[0].Tools[0].Output != "" {
		t.Error("attaching a result changed a transcript returned earlier")
	}

	appendFile(t, path, prompt[10:]+"\n")
	third := read(t, r, path, "claude")
	if len(third.Messages) != 2 || third.Messages[1].Text != "Next step" {
		t.Fatalf("after the torn line completed: %+v", third.Messages)
	}

	writeFile(t, path, prompt+"\n")
	if got := read(t, r, path, "claude"); len(got.Messages) != 1 || got.Messages[0].Text != "Next step" {
		t.Fatalf("after the file shrank: %+v", got.Messages)
	}
}

// Thinking summaries become their own messages; a redacted block (no text,
// only a signature) shows nothing, and back-to-back thinking folds into one.
func TestThinkingSummaries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	writeFile(t, path, strings.Join([]string{
		`{"type":"user","timestamp":"T1","message":{"content":"Which is larger, 9.11 or 9.9?"}}`,
		`{"type":"assistant","timestamp":"T2","message":{"model":"claude-sonnet-5-5","content":[{"type":"thinking","thinking":"","signature":"abc"}]}}`,
		`{"type":"assistant","timestamp":"T3","message":{"model":"claude-sonnet-5-5","content":[{"type":"thinking","thinking":"Comparing the tenths: 9 against 1.","signature":"def"}]}}`,
		`{"type":"assistant","timestamp":"T4","message":{"model":"claude-sonnet-5-5","content":[{"type":"thinking","thinking":"So 9.9 is larger.","signature":"ghi"},{"type":"text","text":"9.9 is larger."}]}}`,
	}, "\n")+"\n")
	tr := read(t, NewReader(), path, "claude")
	var kinds []string
	for _, m := range tr.Messages {
		kinds = append(kinds, m.Kind)
	}
	if !reflect.DeepEqual(kinds, []string{KindUser, KindThinking, KindAssistant}) {
		t.Fatalf("kinds: %v", kinds)
	}
	if got := tr.Messages[1].Text; got != "Comparing the tenths: 9 against 1.\n\nSo 9.9 is larger." {
		t.Fatalf("thinking: %q", got)
	}
}

// A chat can be expanded past the usual window to show earlier history, and
// stays expanded as new lines arrive.
func TestExpandShowsEarlierHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "long.jsonl")
	var b strings.Builder
	for i := 0; i < 1000; i++ {
		fmt.Fprintf(&b, `{"type":"user","timestamp":"T%d","message":{"content":"prompt %d"}}`+"\n", i, i)
	}
	writeFile(t, path, b.String())
	r := NewReader()
	tr := read(t, r, path, "claude")
	if len(tr.Messages) != maxMessages || !tr.Truncated {
		t.Fatalf("first read: %d messages, truncated %v", len(tr.Messages), tr.Truncated)
	}
	tr, err := r.Expand(path, "claude", 400)
	if err != nil || len(tr.Messages) != 800 || !tr.Truncated || tr.Messages[0].Text != "prompt 200" {
		t.Fatalf("expanded once: %d messages, truncated %v, first %q, err %v", len(tr.Messages), tr.Truncated, tr.Messages[0].Text, err)
	}
	tr, _ = r.Expand(path, "claude", 400)
	if len(tr.Messages) != 1000 || tr.Truncated || tr.Messages[0].Text != "prompt 0" {
		t.Fatalf("expanded to the start: %d messages, truncated %v", len(tr.Messages), tr.Truncated)
	}
	appendFile(t, path, `{"type":"user","timestamp":"T1000","message":{"content":"prompt 1000"}}`+"\n")
	tr = read(t, r, path, "claude")
	if len(tr.Messages) != 1001 || tr.Messages[1000].Text != "prompt 1000" {
		t.Fatalf("after a new line: %d messages", len(tr.Messages))
	}
}

func TestGrokUserQueryIsRequest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat_history.jsonl")
	writeFile(t, path, `{"type":"user","prompt_index":0,"content":"<user_query>Fix the login redirect</user_query>"}`+"\n")
	tr := read(t, NewReader(), path, "grok")
	if len(tr.Messages) != 1 || tr.Messages[0].Text != "Fix the login redirect" || !IsRequest(tr.Messages[0]) {
		t.Fatalf("grok user_query should unwrap as a request: %+v", tr.Messages)
	}
}
