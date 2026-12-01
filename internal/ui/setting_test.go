package ui

import (
	"path/filepath"
	"strings"
	"testing"
)

// Claude Code's /model picker, on the chat's current model.
const pickerOnHaiku = `  Select model
  ❯ 5.  Haiku 5.5 ✔            Fastest for quick answers

  ● High effort ←/→ to adjust

  s to use this session only | Enter to save | Esc to cancel
`

// The model and effort menus change that chat only: they open Claude
// Code's /model picker and never type "/model X" or "/effort L", which
// Claude Code saves as the person's default for new sessions.
func TestChoiceNeverTypesTheSetting(t *testing.T) {
	home := fakeHome(t)
	script(t, filepath.Join(home, ".local", "bin", "agentdesk"), `echo "$* $(cat)" >> "$(dirname "$0")/calls.log"`)
	setScreen(t, pickerOnHaiku)
	a := agent("block:a1", "alpha", "idle")
	m := start(t, 120, 40, a)
	run(m.applyChoice("model", &MenuItem{Label: "Haiku 5.5", Value: "claude-haiku-5-5"}, a))
	run(m.applyChoice("effort", &MenuItem{Label: "high", Value: "high"}, a))
	calls := agentCalls(t)
	for _, c := range calls {
		if strings.Contains(c, "claude-haiku-5-5") || strings.Contains(c, "/effort") {
			t.Fatalf("typed the choice, which saves it as the default: %q", calls)
		}
	}
	if len(calls) != 2 || calls[0] != "send block:a1 - /model" || calls[1] != calls[0] {
		t.Fatalf("did not open the /model picker: %q", calls)
	}
}
