package server

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"agentdesk/internal/agents"
	"agentdesk/internal/projects"
)

// pickerScreen is Claude Code's /model picker on the chat's current model.
const pickerScreen = `  Select model
  Your pick is the default for new sessions. For other models, use --model.
  ❯ 5.  Haiku 5.5 ✔            Fastest for quick answers

  ● High effort ←/→ to adjust

  s to use this session only | Enter to save | Esc to cancel
`

// Claude Code saves a typed "/model X" or "/effort L" as the person's
// default for new sessions, so the routes open the /model picker instead
// and never type the choice.
func TestChatSettingNeverTypesTheChoice(t *testing.T) {
	env := newTestEnv(t)
	key := env.agent("block:a1")
	if err := os.WriteFile(filepath.Join(env.home, "screen.txt"), []byte(pickerScreen), 0o600); err != nil {
		t.Fatal(err)
	}
	env.call("POST", "/api/model", cookieCred, map[string]any{"key": key, "value": "claude-haiku-5-5"})
	env.call("POST", "/api/effort", cookieCred, map[string]any{"key": key, "value": "high"})
	calls := env.calls()
	if strings.Contains(calls, "/model claude-haiku-5-5") || strings.Contains(calls, "/effort high") {
		t.Fatalf("typed the choice, which saves it as the default:\n%s", calls)
	}
	if strings.Count(calls, "agentdesk send block:a1 -\n/model\n") != 2 {
		t.Fatalf("did not open the /model picker:\n%s", calls)
	}
}

func TestChatSettingValues(t *testing.T) {
	env := newTestEnv(t)
	key := env.agent("block:a1")
	for _, c := range []struct{ path, value string }{
		{"/api/effort", "ultra"}, {"/api/effort", ""}, {"/api/model", "x y"}, {"/api/model", "/compact"}, {"/api/model", "!id"},
	} {
		if status, _ := env.call("POST", c.path, cookieCred, map[string]any{"key": key, "value": c.value}); status != http.StatusBadRequest {
			t.Errorf("%s %q: status %d, want 400", c.path, c.value, status)
		}
	}
	if calls := env.calls(); calls != "" {
		t.Fatalf("a bad value reached the agent:\n%s", calls)
	}
}

// Grok saves a typed /model as its default in config.toml: the route puts
// the file back byte for byte.
func TestGrokSettingRestoresConfig(t *testing.T) {
	env := newTestEnv(t)
	cfg := filepath.Join(env.home, "grok-config.toml")
	const original = "[ui]\nyolo = false\n"
	if err := os.WriteFile(cfg, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GROK_CONFIG_PATH", cfg)
	grokSaves := fakeCLI[:len(fakeCLI)-len("exit 0\n")] +
		"if [ \"$1\" = send ]; then printf '[models]\\ndefault = \"grok-4.6\"\\n' >> \"$GROK_CONFIG_PATH\"; fi\nexit 0\n"
	if err := os.WriteFile(filepath.Join(env.home, ".local", "bin", "agentdesk"), []byte(grokSaves), 0o700); err != nil {
		t.Fatal(err)
	}
	env.eng.agents = append(env.eng.agents, agents.Agent{BlockID: "block:g1", Agent: "grok", State: "idle", InPane: true, SessionID: "rex-session"})
	if status, body := env.call("POST", "/api/model", cookieCred, map[string]any{"key": "agent:block:g1", "value": "grok-4.6"}); status != http.StatusOK {
		t.Fatalf("status %d (%v)", status, body)
	}
	if !strings.Contains(env.calls(), "/model grok-4.6") {
		t.Fatalf("the switch was not typed:\n%s", env.calls())
	}
	if data, err := os.ReadFile(cfg); err != nil || string(data) != original {
		t.Fatalf("config.toml after the switch: %q (%v)", data, err)
	}
}

// A Grok thread gets its model from a GROK_CONFIG overlay: -m and
// --reasoning-effort would save them as the person's defaults.
func TestGrokThreadArgvLeavesDefaults(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	p := &projects.Project{ID: "a1b2c3d4", Name: "Demo"}
	argv := threadArgv(p, &projects.Thread{Agent: "grok", Title: "g", Model: "grok-4.6", Effort: "low"})
	if slices.Contains(argv, "-m") || slices.Contains(argv, "--reasoning-effort") {
		t.Fatalf("launch flags that save defaults: %q", argv)
	}
	want := agents.GrokOverlay("grok-4.6", "low")
	if !slices.Equal(argv[:len(want)], want) || argv[len(want)] != "grok" {
		t.Fatalf("argv %q, want the overlay %q then grok", argv, want)
	}
}
