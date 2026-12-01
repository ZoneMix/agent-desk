package transcript

import (
	"path/filepath"
	"strings"
	"testing"
)

// Only what the person sent counts as a request, each with the record's own
// id so a reread finds the same message again.
func TestIsRequest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	writeFile(t, path, strings.Join([]string{
		`{"type":"user","uuid":"u1","timestamp":"T1","message":{"content":"Fix the login redirect"}}`,
		`{"type":"user","uuid":"u2","timestamp":"T2","message":{"content":"<bash-input>ls</bash-input>"}}`,
		`{"type":"user","uuid":"u3","timestamp":"T3","message":{"content":"<bash-stdout>a.go</bash-stdout><bash-stderr></bash-stderr>"}}`,
		`{"type":"user","uuid":"u4","timestamp":"T4","isCompactSummary":true,"message":{"content":"Summary of the earlier work"}}`,
		`{"type":"user","uuid":"u5","timestamp":"T5","message":{"content":"<cross-session-message from-name=\"peer\">done</cross-session-message>"}}`,
		`{"type":"user","uuid":"u6","timestamp":"T6","isMeta":true,"message":{"content":"Stop hook feedback: keep going"}}`,
		`{"type":"user","uuid":"u7","timestamp":"T7","message":{"content":"<command-name>/compact</command-name><command-message>compact</command-message>"}}`,
		`{"type":"user","uuid":"u8","timestamp":"T8","message":{"content":"[Request interrupted by user]"}}`,
		`{"type":"user","uuid":"u9","timestamp":"T9","message":{"content":"Also add a retry flag"}}`,
	}, "\n")+"\n")
	tr := read(t, NewReader(), path, "claude")
	var got []string
	for _, m := range tr.Messages {
		if IsRequest(m) {
			got = append(got, m.ID+"="+m.Text)
		}
	}
	want := []string{"u1=Fix the login redirect", "u9=Also add a retry flag"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("requests %q, want %q", got, want)
	}
}

func TestGrokPromptIndexIsTheID(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat_history.jsonl")
	writeFile(t, path, `{"type":"user","content":"Rename the flag","prompt_index":3}`+"\n"+`{"type":"user","content":"hidden","synthetic_reason":"x"}`+"\n")
	tr := read(t, NewReader(), path, "grok")
	if len(tr.Messages) != 1 || tr.Messages[0].ID != "p3" || !IsRequest(tr.Messages[0]) {
		t.Fatalf("messages %+v", tr.Messages)
	}
}

// A message typed while the agent is busy is recorded only as a queued
// command; it counts, while a queued task notification does not.
func TestQueuedPromptsAreRequests(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	writeFile(t, path, strings.Join([]string{
		`{"type":"attachment","uuid":"q1","timestamp":"T1","attachment":{"type":"queued_command","prompt":"Also check the footer","commandMode":"prompt","humanTurn":true,"origin":{"kind":"human"}}}`,
		`{"type":"attachment","uuid":"q2","timestamp":"T2","attachment":{"type":"queued_command","prompt":"<task-notification>done</task-notification>","commandMode":"prompt","origin":{"kind":"task"}}}`,
		`{"type":"attachment","uuid":"q3","timestamp":"T3","isSidechain":true,"attachment":{"type":"queued_command","prompt":"a helper's","commandMode":"prompt","humanTurn":true}}`,
	}, "\n")+"\n")
	tr := read(t, NewReader(), path, "claude")
	if len(tr.Messages) != 0 || len(tr.Queued) != 1 {
		t.Fatalf("messages %+v queued %+v", tr.Messages, tr.Queued)
	}
	if q := tr.Queued[0]; q.ID != "q1" || q.Text != "Also check the footer" || q.TS != "T1" || !IsRequest(q) {
		t.Fatalf("queued %+v", q)
	}
}
