package server

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"agentdesk/internal/memory"
	"agentdesk/internal/projects"
)

// flag is the value after name in argv, or "" when name is absent.
func flag(argv []string, name string) string {
	if i := slices.Index(argv, name); i >= 0 && i+1 < len(argv) {
		return argv[i+1]
	}
	return ""
}

// The project's choices become flags only as known Claude ids; a thread's
// own choice wins, and Grok threads never get a Claude default.
func TestArgvModelFlags(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	p := &projects.Project{ID: "a1b2c3d4", Name: "Demo", OrchestratorModel: "claude-opus-5-5", OrchestratorEffort: "high", ThreadModel: "claude-sonnet-5-5", ThreadEffort: "medium"}
	orch := orchestratorArgv(p)
	if flag(orch, "--model") != "claude-opus-5-5" || flag(orch, "--effort") != "high" {
		t.Errorf("orchestrator: %q", orch)
	}
	cases := []struct {
		name               string
		thread             projects.Thread
		wantModel, wantEff string
		modelFlag, effFlag string
	}{
		{"project defaults", projects.Thread{Agent: "claude", Title: "a"}, "claude-sonnet-5-5", "medium", "--model", "--effort"},
		{"its own choice wins", projects.Thread{Agent: "claude", Title: "b", Model: "haiku", Effort: "low"}, "haiku", "low", "--model", "--effort"},
		{"grok keeps its own", projects.Thread{Agent: "grok", Title: "c"}, "", "", "-m", "--reasoning-effort"},
	}
	for _, c := range cases {
		argv := threadArgv(p, &c.thread)
		if flag(argv, c.modelFlag) != c.wantModel || flag(argv, c.effFlag) != c.wantEff {
			t.Errorf("%s: %q", c.name, argv)
		}
		if want := map[string]string{"claude": todoTools, "grok": ""}[c.thread.Agent]; flag(argv, "--allowedTools") != want {
			t.Errorf("%s: adesk todo allowed %q, want %q", c.name, flag(argv, "--allowedTools"), want)
		}
	}
	// projects.json can be edited by hand: unknown values never become flags.
	odd := &projects.Project{ID: "a1b2c3d4", Name: "Demo", OrchestratorModel: "default", OrchestratorEffort: "--dangerously-skip-permissions", ThreadModel: "grok-4.7"}
	for _, argv := range [][]string{orchestratorArgv(odd), threadArgv(odd, &projects.Thread{Agent: "claude", Title: "d"})} {
		if slices.Contains(argv, "--model") || slices.Contains(argv, "--effort") {
			t.Errorf("an unknown value became a flag: %q", argv)
		}
	}
	if argv := orchestratorArgv(&projects.Project{ID: "a1b2c3d4", Name: "Demo"}); slices.Contains(argv, "--model") || slices.Contains(argv, "--setting-sources") {
		t.Errorf("no settings should add no model flag and never drop setting sources: %q", argv)
	}
}

func (env *testEnv) project(dir string) *projects.Project {
	env.t.Helper()
	mkdir(env.t, dir)
	p, err := env.eng.CreateProject("Demo App", dir, false)
	if err != nil {
		env.t.Fatal(err)
	}
	return p
}

func TestProjectSettingsRoutes(t *testing.T) {
	env := newTestEnv(t)
	p := env.project(filepath.Join(env.home, "demo"))
	orchName := projects.OrchestratorName(p)
	if status, body := env.call("GET", "/api/projects/settings?project="+p.ID, bearerCred, nil); status != http.StatusOK || body["name"] != "Demo App" || body["briefMax"] != float64(projects.MaxBriefChars) {
		t.Fatalf("bearer read: %d %v", status, body)
	}
	patch := map[string]any{"name": "Checkout", "brief": "Ship it.", "instructions": "Never push to main.", "orchestratorModel": "claude-opus-5-5", "threadModel": "claude-sonnet-5-5", "threadEffort": "medium"}
	if status, body := env.call("POST", "/api/projects/settings", bearerCred, map[string]any{"project": p.ID, "settings": patch}); status != http.StatusForbidden {
		t.Fatalf("bearer write: %d %v", status, body)
	}
	status, body := env.call("POST", "/api/projects/settings", cookieCred, map[string]any{"project": p.ID, "settings": patch})
	if status != http.StatusOK || body["name"] != "Checkout" || body["brief"] != "Ship it." || body["instructions"] != "Never push to main." || body["threadEffort"] != "medium" {
		t.Fatalf("app write: %d %v", status, body)
	}
	saved, err := projects.Load()
	if err != nil || len(saved) != 1 {
		t.Fatalf("load: %v %v", saved, err)
	}
	if s := saved[0]; s.Name != "Checkout" || s.SessionName != "Demo App" || projects.OrchestratorName(s) != orchName || s.OrchestratorModel != "claude-opus-5-5" {
		t.Errorf("saved %+v", s)
	}
	if !strings.Contains(projects.OrchestratorPrompt(saved[0]), "Never push to main.") {
		t.Error("the orchestrator prompt lacks the instructions")
	}
	bad := []map[string]any{
		{"brief": "changed", "threadModel": "grok-4.7"},
		{"brief": strings.Repeat("a", projects.MaxBriefChars+1)},
		{"name": " "},
	}
	for _, b := range bad {
		if status, body := env.call("POST", "/api/projects/settings", cookieCred, map[string]any{"project": p.ID, "settings": b}); status != http.StatusBadRequest {
			t.Errorf("%v: %d %v", b, status, body)
		}
	}
	if _, body := env.call("GET", "/api/projects/settings?project="+p.ID, cookieCred, nil); body["brief"] != "Ship it." {
		t.Errorf("a refused patch changed the brief: %v", body["brief"])
	}
	if status, _ := env.call("POST", "/api/projects/settings", cookieCred, map[string]any{"project": "none", "settings": map[string]any{}}); status != http.StatusNotFound {
		t.Errorf("unknown project: %d", status)
	}
}

// Memory is found by the folder's git root, as Claude Code files it, and
// every change goes through the app.
func TestMemoryRoutes(t *testing.T) {
	env := newTestEnv(t)
	t.Setenv("CLAUDE_CODE_DISABLE_AUTO_MEMORY", "") // the machine's own setting must not decide the test
	repo := filepath.Join(env.home, "repo")
	mkdir(t, filepath.Join(repo, ".git"))
	p := env.project(filepath.Join(repo, "apps", "web"))
	want := filepath.Join(env.home, ".claude", "projects", memory.Key(repo), "memory")
	status, body := env.call("GET", "/api/projects/memory?project="+p.ID, bearerCred, nil)
	if status != http.StatusOK || body["dir"] != want || body["exists"] != false || body["enabled"] != true {
		t.Fatalf("empty memory: %d %v (want dir %s)", status, body, want)
	}
	note := map[string]any{"project": p.ID, "text": "Releases go out on Tuesdays"}
	if status, _ := env.call("POST", "/api/projects/memory/note", bearerCred, note); status != http.StatusForbidden {
		t.Fatalf("bearer note: %d", status)
	}
	status, body = env.call("POST", "/api/projects/memory/note", cookieCred, note)
	name, _ := body["file"].(string)
	if status != http.StatusOK || name != "releases-go-out-on-tuesdays.md" {
		t.Fatalf("note: %d %v", status, body)
	}
	if st, err := os.Stat(filepath.Join(want, name)); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("note file: %v %v", st, err)
	}
	_, body = env.call("GET", "/api/projects/memory?project="+p.ID, cookieCred, nil)
	if files, _ := body["files"].([]any); len(files) != 1 || body["index"] == nil {
		t.Fatalf("listing: %v", body)
	}
	edit := map[string]any{"project": p.ID, "file": name, "content": "edited\n"}
	if status, _ := env.call("POST", "/api/projects/memory/file", bearerCred, edit); status != http.StatusForbidden {
		t.Errorf("bearer edit: %d", status)
	}
	if status, body := env.call("POST", "/api/projects/memory/file", cookieCred, edit); status != http.StatusOK {
		t.Fatalf("edit: %d %v", status, body)
	}
	if _, body := env.call("GET", "/api/projects/memory/file?project="+p.ID+"&file="+name, bearerCred, nil); body["content"] != "edited\n" {
		t.Errorf("read back %v", body)
	}
	for _, f := range []string{"../escape.md", "a/b.md", ".hidden.md", "x.txt"} {
		if status, _ := env.call("POST", "/api/projects/memory/file", cookieCred, map[string]any{"project": p.ID, "file": f, "content": "x"}); status != http.StatusBadRequest {
			t.Errorf("%q: %d", f, status)
		}
	}
	if status, _ := env.call("POST", "/api/projects/memory/delete", cookieCred, map[string]any{"project": p.ID, "file": memory.IndexName}); status != http.StatusBadRequest {
		t.Errorf("deleting the index: %d", status)
	}
	if status, body := env.call("POST", "/api/projects/memory/delete", cookieCred, map[string]any{"project": p.ID, "file": name}); status != http.StatusOK {
		t.Fatalf("delete: %d %v", status, body)
	}
	if index, _ := os.ReadFile(filepath.Join(want, memory.IndexName)); strings.Contains(string(index), name) {
		t.Errorf("the index still points at %s: %q", name, index)
	}
	if status, _ := env.call("GET", "/api/projects/memory?project=none", cookieCred, nil); status != http.StatusNotFound {
		t.Errorf("unknown project: %d", status)
	}
}
