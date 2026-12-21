package server

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// However long the folder trust question waits for an answer, the
// orchestrator gets its full time to connect once it is answered.
func TestOrchestratorHasTimeToConnectAfterALateTrustAnswer(t *testing.T) {
	env := newTestEnv(t)
	dir := filepath.Join(env.home, "late-trust")
	mkdir(t, dir)
	p, err := env.eng.CreateProject("LateTrust", dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if code, body := env.call(http.MethodPost, "/api/projects/start", cookieCred, map[string]any{"project": p.ID}); code != http.StatusOK {
		t.Fatalf("start: %d %v", code, body)
	}
	launched := time.Now()
	lastErrLine := ""
	watch := func() { env.eng.stepOrchLaunch(p.ID, "session:s1", "block:fake", dir, launched, &lastErrLine) }
	expect := func(state, problem string) {
		t.Helper()
		_, res := env.call(http.MethodGet, "/api/projects", cookieCred, nil)
		pv := res["projects"].([]any)[0].(map[string]any)
		if got, _ := pv["orchestratorError"].(string); pv["orchestratorState"] != state || got != problem {
			t.Fatalf("state = %v, error = %q; want %s, %q", pv["orchestratorState"], got, state, problem)
		}
	}
	screen := filepath.Join(env.home, "screen.txt")
	question := " Accessing workspace:\n\n " + dir + "\n\n Quick safety check: Is this a project you created or one you trust?\n\n ❯ No, exit\n   Yes, I trust this folder\n"
	if err := os.WriteFile(screen, []byte(question), 0o600); err != nil {
		t.Fatal(err)
	}
	watch()
	expect("needs_trust", "")

	launched = time.Now().Add(-2 * startGrace) // the answer took its time
	if err := os.WriteFile(screen, []byte("Claude Code\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	watch()
	expect("starting", "")
	watch()
	expect("starting", "")

	env.eng.mu.Lock()
	env.eng.orchLaunches[p.ID].startedAt = time.Now().Add(-2 * startGrace) // and then it never connects
	env.eng.mu.Unlock()
	watch()
	expect("stopped", "The orchestrator did not connect in time. Check Rex for details.")
}
