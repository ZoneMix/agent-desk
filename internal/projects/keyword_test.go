package projects

import (
	"testing"

	"agentdesk/internal/keyword"
)

// Claude Code starts a workflow for a prompt with the bare word ultracode.
// The prompts Agent Desk writes quote it wherever it comes from: the
// project's name, brief or instructions, or a thread's title.
func TestPromptsQuoteTrigger(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const word = "ultracode"
	p := &Project{ID: "a1b2c3d4", Name: "Demo " + word, Dir: "/home/user/" + word, MaxThreads: DefaultMaxThreads}
	brief, err := SaveBrief(p.ID, "Try "+word+" on the parser.")
	if err != nil {
		t.Fatal(err)
	}
	p.BriefFile = brief
	if err := SaveInstructions(p.ID, "Never turn "+word+" on."); err != nil {
		t.Fatal(err)
	}
	prompts := map[string]string{
		"orchestrator":  OrchestratorPrompt(p),
		"claude thread": ThreadPrompt(p, &Thread{Agent: "claude", Title: word + " parser"}),
		"grok thread":   ThreadPrompt(p, &Thread{Agent: "grok", Title: word}),
	}
	for name, text := range prompts {
		if keyword.Bare(text) {
			t.Errorf("%s prompt holds the bare word:\n%s", name, text)
		}
		if !keyword.Bare(word) || len(text) == 0 {
			t.Fatal("the check itself is broken")
		}
	}
}
