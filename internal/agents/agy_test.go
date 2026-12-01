package agents

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeAgyKeys struct {
	typed  []string
	screen string
}

func (f *fakeAgyKeys) open() error {
	f.typed = append(f.typed, "/model")
	f.screen = "Switch Model\n\n  Search:\n\n> Gemini 4 Neon         (current)\n  Gemini 4 Carbon\n"
	return nil
}

func (f *fakeAgyKeys) press(data string) error {
	f.typed = append(f.typed, data)
	if data == "Gemini 4 Carbon" {
		f.screen = "Switch Model\n\n  Search: Gemini 4 Carbon\n\n> Gemini 4 Carbon\n"
	}
	return nil
}

func (f *fakeAgyKeys) capture() (string, error) { return f.screen, nil }

func TestPickAgyModelFiltersAndConfirms(t *testing.T) {
	k := &fakeAgyKeys{}
	if err := pickAgyModel(k, "gemini-4-carbon", time.Millisecond, 50*time.Millisecond); err != nil {
		t.Fatalf("pickAgyModel failed: %v", err)
	}
	want := "/model|Gemini 4 Carbon|\r"
	if got := strings.Join(k.typed, "|"); got != want {
		t.Fatalf("typed = %q, want %q", got, want)
	}
}

func TestPickAgyModelCancelsWhenNotFound(t *testing.T) {
	k := &fakeAgyKeys{}
	err := pickAgyModel(k, "nonexistent-model", time.Millisecond, 10*time.Millisecond)
	if err == nil {
		t.Fatal("expected error for unknown model")
	}
	if len(k.typed) == 0 || k.typed[len(k.typed)-1] != keyEsc {
		t.Fatalf("expected Esc on failure, got %q", k.typed)
	}
}

func TestAroundAgySettingsRestoresDefault(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	orig := `{"model":"Gemini 4 Neon (XHigh)"}`
	if err := os.WriteFile(path, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	err := aroundAgySettings(path, 100*time.Millisecond, 5*time.Millisecond, func() error {
		return os.WriteFile(path, []byte(`{"model":"Gemini 4 Carbon (High)"}`), 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != orig {
		t.Fatalf("settings.json = %q, want restored %q", got, orig)
	}
}

func TestAgyLabelForOrchestrators(t *testing.T) {
	cases := []struct {
		id, want string
	}{
		{"gemini-pro-orchestrator-neon", "Orchestrator (Neon)"},
		{"gemini-pro-orchestrator", "Orchestrator (Carbon)"},
		{"gemini-pro-orchestrator-argon", "Orchestrator (Argon)"},
		{"gemini-4-neon-xhigh", "Gemini 4 Neon"},
	}
	for _, c := range cases {
		if got := agyLabelFor(c.id); got != c.want {
			t.Errorf("agyLabelFor(%q) = %q, want %q", c.id, got, c.want)
		}
	}
}
