package projects

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func ptr(s string) *string { return &s }

func TestPatchCheck(t *testing.T) {
	cases := []struct {
		name    string
		patch   Patch
		wantErr bool
	}{
		{"empty", Patch{}, false},
		{"models", Patch{OrchestratorModel: ptr("claude-opus-5-5"), OrchestratorEffort: ptr("high"), ThreadModel: ptr("sonnet"), ThreadEffort: ptr("")}, false},
		{"back to default", Patch{OrchestratorModel: ptr(""), ThreadModel: ptr("")}, false},
		{"full caps", Patch{Name: ptr(strings.Repeat("é", MaxNameChars)), Brief: ptr(strings.Repeat("é", MaxBriefChars)), Instructions: ptr(strings.Repeat("é", MaxInstructionsChars))}, false},
		{"blank name", Patch{Name: ptr("  ")}, true},
		{"long name", Patch{Name: ptr(strings.Repeat("a", MaxNameChars+1))}, true},
		{"long brief", Patch{Brief: ptr(strings.Repeat("a", MaxBriefChars+1))}, true},
		{"long instructions", Patch{Instructions: ptr(strings.Repeat("a", MaxInstructionsChars+1))}, true},
		{"grok model for the orchestrator", Patch{OrchestratorModel: ptr("grok-4.7")}, true},
		{"the menu's default entry", Patch{ThreadModel: ptr("default")}, true},
		{"a flag as a model", Patch{ThreadModel: ptr("--dangerously-skip-permissions")}, true},
		{"unknown effort", Patch{OrchestratorEffort: ptr("ultra")}, true},
	}
	for _, c := range cases {
		if err := c.patch.Check(); (err != nil) != c.wantErr {
			t.Errorf("%s: got %v, want error %v", c.name, err, c.wantErr)
		}
	}
}

// A rename changes what people see; the session and agent names stay, so
// running threads still reach their orchestrator.
func TestRenameKeepsSessionNames(t *testing.T) {
	p := Project{ID: "a1b2c3d4", Name: "Demo App"}
	before := OrchestratorName(&p)
	next, changed := Patch{Name: ptr(" Checkout redesign "), ThreadModel: ptr("sonnet")}.Apply(p)
	if next.Name != "Checkout redesign" || next.SessionName != "Demo App" || next.ThreadModel != "sonnet" || strings.Join(changed, ",") != "name,threadModel" {
		t.Fatalf("got %+v, changed %v", next, changed)
	}
	if p.Name != "Demo App" || p.ThreadModel != "" {
		t.Errorf("Apply changed its input: %+v", p)
	}
	if OrchestratorName(&next) != before || next.Session() != "Demo App" {
		t.Errorf("orchestrator %q, session %q", OrchestratorName(&next), next.Session())
	}
	again, _ := Patch{Name: ptr("Third")}.Apply(next)
	if again.SessionName != "Demo App" {
		t.Errorf("second rename moved the session name to %q", again.SessionName)
	}
	if _, changed := (Patch{Name: ptr("Demo App")}).Apply(p); len(changed) != 0 {
		t.Errorf("the same name counts as a change: %v", changed)
	}
}

func TestInstructions(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	p := &Project{ID: "a1b2c3d4", Name: "Demo", Dir: "/home/user/demo", MaxThreads: 2}
	if err := SaveInstructions(p.ID, "  Never push to main.\n"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(InstructionsDir(), p.ID+".md")
	st, err := os.Stat(path)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("stat %v, %v", st, err)
	}
	if got := Instructions(p); got != "Never push to main." {
		t.Errorf("read back %q", got)
	}
	for name, prompt := range map[string]string{"orchestrator": OrchestratorPrompt(p), "thread": ThreadPrompt(p, &Thread{Agent: "claude", Title: "T"})} {
		if !strings.Contains(prompt, "=== PROJECT INSTRUCTIONS ===\nNever push to main.\n=== END OF PROJECT INSTRUCTIONS ===") {
			t.Errorf("%s prompt lacks the instructions:\n%s", name, prompt)
		}
	}
	if err := SaveInstructions(p.ID, strings.Repeat("a", MaxInstructionsChars+1)); err == nil {
		t.Error("over-long instructions saved")
	}
	if err := SaveInstructions("../escape", "x"); err == nil {
		t.Error("a project ID with a path in it named a file")
	}
	if got := Instructions(&Project{ID: "../escape"}); got != "" {
		t.Errorf("an unsafe ID read %q", got)
	}
	if err := SaveInstructions(p.ID, " \n"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) || strings.Contains(OrchestratorPrompt(p), "PROJECT INSTRUCTIONS") {
		t.Errorf("clearing left the file or the section: %v", err)
	}
}

func TestThreadDefaultsInPrompt(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	p := &Project{ID: "a1b2c3d4", Name: "Demo", ThreadModel: "claude-sonnet-5-5", ThreadEffort: "medium"}
	if got := OrchestratorPrompt(p); !strings.Contains(got, "default for Claude threads in this project: model claude-sonnet-5-5, effort medium.") {
		t.Errorf("prompt:\n%s", got)
	}
	p.ThreadModel, p.ThreadEffort = "not-a-model", ""
	if got := OrchestratorPrompt(p); strings.Contains(got, "default for Claude threads") {
		t.Errorf("an unknown model reached the prompt:\n%s", got)
	}
}
