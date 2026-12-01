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

func chatByKey(t *testing.T, state map[string]any, key string) ChatView {
	t.Helper()
	chats, _ := state["chats"].([]ChatView)
	for _, c := range chats {
		if c.Key == key {
			return c
		}
	}
	t.Fatalf("chat %q not found in state", key)
	return ChatView{}
}

// POST /api/model and POST /api/effort update State() immediately before the
// next assistant turn writes to the transcript.
func TestChatSettingUpdatesStateImmediately(t *testing.T) {
	env := newTestEnv(t)
	key := env.agent("block:a1")
	tPath := filepath.Join(env.home, "claude.jsonl")
	initial := `{"type":"assistant","timestamp":"2026-12-01T10:00:00Z","message":{"model":"claude-opus-5-5","content":[{"type":"text","text":"hi"}]},"effort":"medium"}` + "\n"
	if err := os.WriteFile(tPath, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	env.eng.agents[0].TranscriptPath = tPath
	env.eng.mu.Lock()
	env.eng.reindexLocked()
	env.eng.mu.Unlock()

	if err := os.WriteFile(filepath.Join(env.home, "picker.txt"), []byte(pickerScreen), 0o600); err != nil {
		t.Fatal(err)
	}
	pickerAgentdesk := fakeCLI[:len(fakeCLI)-len("exit 0\n")] +
		"if [ \"$1\" = send ]; then cp \"$HOME/picker.txt\" \"$HOME/screen.txt\"; fi\nexit 0\n"
	pickerRex := fakeCLI[:len(fakeCLI)-len("exit 0\n")] +
		"if [ \"$1\" = api ]; then rm -f \"$HOME/screen.txt\"; fi\nexit 0\n"
	if err := os.WriteFile(filepath.Join(env.home, ".local", "bin", "agentdesk"), []byte(pickerAgentdesk), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(env.home, "rexbin", "rex"), []byte(pickerRex), 0o700); err != nil {
		t.Fatal(err)
	}
	if status, body := env.call("POST", "/api/model", cookieCred, map[string]any{"key": key, "value": "claude-haiku-5-5"}); status != http.StatusOK {
		t.Fatalf("POST /api/model: status %d (%v)", status, body)
	}
	if status, body := env.call("POST", "/api/effort", cookieCred, map[string]any{"key": key, "value": "high"}); status != http.StatusOK {
		t.Fatalf("POST /api/effort: status %d (%v)", status, body)
	}

	got := chatByKey(t, env.eng.State(), key)
	if got.Model != "claude-haiku-5-5" || got.Effort != "high" {
		t.Fatalf("state after switch = model %q effort %q, want claude-haiku-5-5 / high", got.Model, got.Effort)
	}
	if m := env.eng.modelOf(key); m != "claude-haiku-5-5" {
		t.Fatalf("modelOf = %q, want claude-haiku-5-5", m)
	}

	// A subsequent assistant turn supersedes the override even when it returns
	// to the previous model and effort.
	nextTurn := `{"type":"assistant","timestamp":"2026-12-01T10:01:00Z","message":{"model":"claude-opus-5-5","content":[{"type":"text","text":"next"}]},"effort":"medium"}` + "\n"
	if err := os.WriteFile(tPath, []byte(initial+nextTurn), 0o600); err != nil {
		t.Fatal(err)
	}
	env.eng.onFile(tPath)

	after := chatByKey(t, env.eng.State(), key)
	if after.Model != "claude-opus-5-5" || after.Effort != "medium" {
		t.Fatalf("state after next turn = model %q effort %q, want claude-opus-5-5 / medium", after.Model, after.Effort)
	}
}

// capturePrompts reads an idle agy pane's status bar so direct /model or /effort
// changes in Rex sync into Agent Desk immediately.
func TestCapturePromptsSyncsIdleAgyFooter(t *testing.T) {
	env := newTestEnv(t)
	tPath := filepath.Join(env.home, "agy.jsonl")
	initial := `{"step_index":0,"type":"PLANNER_RESPONSE","created_at":"2026-12-01T10:00:00Z","model":"gemini-4-neon-xhigh","content":"ready"}` + "\n"
	if err := os.WriteFile(tPath, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	env.eng.agents = append(env.eng.agents, agents.Agent{
		BlockID: "block:g1", Agent: "agy", Project: "proj", Cwd: env.home, State: "idle",
		InPane: true, SessionID: "rex-session", TranscriptPath: tPath,
	})
	key := "agent:block:g1"
	env.eng.mu.Lock()
	env.eng.reindexLocked()
	env.eng.mu.Unlock()

	_, stop := env.eng.Subscribe()
	defer stop()

	footer := "? for shortcuts        auto \u00b7 Claude Opus 5.5 \u00b7 medium\n"
	if err := os.WriteFile(filepath.Join(env.home, "screen.txt"), []byte(footer), 0o600); err != nil {
		t.Fatal(err)
	}
	env.eng.capturePrompts()

	got := chatByKey(t, env.eng.State(), key)
	if got.Model != "claude-opus-5-5" || got.Effort != "medium" || got.Mode != "auto" {
		t.Fatalf("state after capturePrompts = model %q effort %q mode %q, want claude-opus-5-5 / medium / auto", got.Model, got.Effort, got.Mode)
	}

	// Next transcript turn supersedes the footer override, even returning to
	// the original model.
	nextTurn := `{"step_index":1,"type":"PLANNER_RESPONSE","created_at":"2026-12-01T10:01:00Z","model":"gemini-4-neon-xhigh","content":"back"}` + "\n"
	if err := os.WriteFile(tPath, []byte(initial+nextTurn), 0o600); err != nil {
		t.Fatal(err)
	}
	env.eng.onFile(tPath)

	after := chatByKey(t, env.eng.State(), key)
	if after.Model != "gemini-4-neon" || after.Effort != "xhigh" {
		t.Fatalf("state after next agy turn = model %q effort %q, want gemini-4-neon / xhigh", after.Model, after.Effort)
	}
}

// POST /api/model on an agy chat reads the updated footer so model and cleared
// effort (e.g. switching to Orchestrator) reflect immediately.
func TestAgyChatSettingReadsFooterImmediately(t *testing.T) {
	env := newTestEnv(t)
	cfg := filepath.Join(env.home, "agy-settings.json")
	if err := os.WriteFile(cfg, []byte(`{"model":"Gemini 4 Neon (XHigh)"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGY_SETTINGS_PATH", cfg)

	tPath := filepath.Join(env.home, "agy.jsonl")
	initial := `{"step_index":0,"type":"PLANNER_RESPONSE","created_at":"2026-12-01T10:00:00Z","model":"gemini-4-neon-xhigh","content":"ready"}` + "\n"
	if err := os.WriteFile(tPath, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	env.eng.agents = append(env.eng.agents, agents.Agent{
		BlockID: "block:g2", Agent: "agy", Project: "proj", Cwd: env.home, State: "idle",
		InPane: true, SessionID: "rex-session", TranscriptPath: tPath,
	})
	key := "agent:block:g2"
	env.eng.mu.Lock()
	env.eng.reindexLocked()
	env.eng.mu.Unlock()

	if err := os.WriteFile(filepath.Join(env.home, "agy-picker.txt"), []byte("Switch Model\n\n  Search: Orchestrator (Neon)\n\n> Orchestrator (Neon)\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(env.home, "agy-footer.txt"), []byte("? for shortcuts        auto \u00b7 Orchestrator (Neon)\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	agyAgentdesk := fakeCLI[:len(fakeCLI)-len("exit 0\n")] +
		"if [ \"$1\" = send ]; then cp \"$HOME/agy-picker.txt\" \"$HOME/screen.txt\"; fi\nexit 0\n"
	agyRex := fakeCLI[:len(fakeCLI)-len("exit 0\n")] +
		"if [ \"$1\" = api ]; then\n" +
		"  if grep -q '\"\\\\r\"' \"$HOME/calls.log\"; then\n" +
		"    cp \"$HOME/agy-footer.txt\" \"$HOME/screen.txt\"\n" +
		"    printf '{\"model\":\"Orchestrator (Neon)\"}' > \"$AGY_SETTINGS_PATH\"\n" +
		"  fi\n" +
		"fi\nexit 0\n"
	if err := os.WriteFile(filepath.Join(env.home, ".local", "bin", "agentdesk"), []byte(agyAgentdesk), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(env.home, "rexbin", "rex"), []byte(agyRex), 0o700); err != nil {
		t.Fatal(err)
	}

	if status, body := env.call("POST", "/api/model", cookieCred, map[string]any{"key": key, "value": "gemini-pro-orchestrator-neon"}); status != http.StatusOK {
		t.Fatalf("POST /api/model on agy: status %d (%v)", status, body)
	}
	got := chatByKey(t, env.eng.State(), key)
	if got.Model != "gemini-pro-orchestrator-neon" || got.Effort != "" || got.Mode != "auto" {
		t.Fatalf("state after agy switch = model %q effort %q mode %q, want gemini-pro-orchestrator-neon / \"\" / auto", got.Model, got.Effort, got.Mode)
	}
}
