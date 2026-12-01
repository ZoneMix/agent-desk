package transcript

import (
	"path/filepath"
	"testing"
)

// A skill typed with a request shows as typed; settings the app sends and
// commands with nothing after them stay out of the chat, as before.
func TestTypedCommands(t *testing.T) {
	record := func(name, args string) string {
		return "<command-message>" + name + "</command-message>\n<command-name>/" + name + "</command-name>\n<command-args>" + args + "</command-args>"
	}
	cases := []struct{ name, text, want string }{
		{"skill with a request", record("deep-research", " compare the\n options "), "/deep-research compare the\n options"},
		{"plugin skill", record("anthropic-skills:deep-research", "what changed"), "/anthropic-skills:deep-research what changed"},
		{"model from the chip", record("model", "claude-opus-5-5"), ""},
		{"effort from the chip", record("effort", "high"), ""},
		{"no request", record("clear", ""), ""},
		{"no args tag", "<command-message>compact</command-message>\n<command-name>/compact</command-name>", ""},
		{"plain text wins", "Fix it <command-name>/x</command-name><command-args>y</command-args>", "Fix it"},
	}
	for _, c := range cases {
		if got, _ := cleanUser(c.text); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// Read gives the typed request as the person's message, and leaves out the
// skill's own instructions that follow it.
func TestReadTypedSkill(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	writeFile(t, path, `{"type":"user","timestamp":"T1","message":{"content":"<command-message>deep-research</command-message>\n<command-name>/deep-research</command-name>\n<command-args>compare the options</command-args>"}}`+"\n"+
		`{"type":"user","isMeta":true,"timestamp":"T2","message":{"content":[{"type":"text","text":"Base directory for this skill: ..."}]}}`+"\n")
	got := read(t, NewReader(), path, "claude").Messages
	if len(got) != 1 || got[0].Kind != KindUser || got[0].Text != "/deep-research compare the options" {
		t.Fatalf("got %+v, want one user message with the typed request", got)
	}
}
