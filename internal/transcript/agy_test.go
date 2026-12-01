package transcript

import (
	"strings"
	"testing"
)

const agySample = `{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","created_at":"2026-11-29T23:11:00Z","content":"<USER_REQUEST>\nRun pwd please\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\nThe current local time is: now.\n</ADDITIONAL_METADATA>"}
{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-11-29T23:11:01Z","model":"gemini-4-neon-high","thinking":"Plan it.","tool_calls":[{"name":"run_command","args":{"CommandLine":"pwd","toolSummary":"Print working directory"}}]}
{"step_index":2,"source":"MODEL","type":"GENERIC","status":"DONE","created_at":"2026-11-29T23:11:02Z","content":"Created At: x\nCompleted At: y\nCommand exited with code 0.\n\nCommand output:\n/tmp\n"}
{"step_index":3,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-11-29T23:11:03Z","model":"gemini-4-neon-high","content":"You are in /tmp."}
{"step_index":4,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-11-29T23:11:04Z","tool_calls":[{"name":"run_command","args":{"CommandLine":"cat <<EOF"}}]}
{"step_index":5,"source":"MODEL","type":"GENERIC","status":"ERROR","created_at":"2026-11-29T23:11:05Z","error":"tool call denied by pre-tool hook: BLOCKED","content":"Created At: x\n"}
not json`

func TestParseAgy(t *testing.T) {
	tr := parseLines(strings.Split(agySample, "\n"), AgyAgent, Transcript{})
	kinds := []string{}
	for _, m := range tr.Messages {
		kinds = append(kinds, m.Kind)
	}
	want := "user thinking tool assistant tool"
	if got := strings.Join(kinds, " "); got != want {
		t.Fatalf("kinds = %q, want %q", got, want)
	}
	if tr.Messages[0].Text != "Run pwd please" {
		t.Errorf("user text = %q", tr.Messages[0].Text)
	}
	tool := tr.Messages[2].Tools[0]
	if tool.Name != "run_command" || tool.Summary != "Print working directory" || tool.Input != "pwd" {
		t.Errorf("tool = %+v", tool)
	}
	if !strings.Contains(tool.Output, "/tmp") || strings.Contains(tool.Output, "Created At") || tool.Failed {
		t.Errorf("tool output = %q failed=%v", tool.Output, tool.Failed)
	}
	if tr.Messages[3].Text != "You are in /tmp." {
		t.Errorf("reply = %q", tr.Messages[3].Text)
	}
	denied := tr.Messages[4].Tools[0]
	if !denied.Failed || !strings.Contains(denied.Output, "denied by pre-tool hook") {
		t.Errorf("denied tool = %+v", denied)
	}
	if tr.Meta.Model != "gemini-4-neon" || tr.Meta.Effort != "high" || tr.LastTS != "2026-11-29T23:11:04Z" {
		t.Errorf("meta model %q effort %q last %q", tr.Meta.Model, tr.Meta.Effort, tr.LastTS)
	}
	if tr.Meta.ModelSeen != 2 || tr.Meta.EffortSeen != 2 {
		t.Errorf("meta counters ModelSeen=%d EffortSeen=%d, want 2, 2", tr.Meta.ModelSeen, tr.Meta.EffortSeen)
	}
	// Fixed-effort model clears effort and increments EffortSeen too.
	tr2 := parseLines([]string{`{"step_index":6,"type":"PLANNER_RESPONSE","model":"gemini-pro-orchestrator-neon","content":"ok"}`}, AgyAgent, tr)
	if tr2.Meta.Model != "gemini-pro-orchestrator-neon" || tr2.Meta.Effort != "" || tr2.Meta.ModelSeen != 3 || tr2.Meta.EffortSeen != 3 {
		t.Errorf("after fixed-effort turn: %+v", tr2.Meta)
	}
	if Title(tr) != "Run pwd please" {
		t.Errorf("title = %q", Title(tr))
	}
}

func TestSplitAgyModel(t *testing.T) {
	cases := []struct {
		raw, model, effort string
	}{
		{"gemini-4-neon-xhigh", "gemini-4-neon", "xhigh"},
		{"gemini-4-carbon-medium", "gemini-4-carbon", "medium"},
		{"claude-opus-5-5-high", "claude-opus-5-5", "high"},
		{"gemini-3.8-flash-low", "gemini-3.8-flash", "low"},
		{"gemini-pro-orchestrator-neon", "gemini-pro-orchestrator-neon", ""},
		{"gemini-pro-orchestrator", "gemini-pro-orchestrator", ""},
	}
	for _, c := range cases {
		m, e := splitAgyModel(c.raw)
		if m != c.model || e != c.effort {
			t.Errorf("splitAgyModel(%q) = (%q, %q), want (%q, %q)", c.raw, m, e, c.model, c.effort)
		}
	}
}

func TestPathForAgy(t *testing.T) {
	got := PathFor(AgyAgent, "/tmp/x", "abc", "")
	if !strings.HasSuffix(got, ".gemini/antigravity-cli/brain/abc/.system_generated/logs/transcript_full.jsonl") {
		t.Errorf("PathFor agy = %q", got)
	}
}
