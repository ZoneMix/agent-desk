package server

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentdesk/internal/agents"
	"agentdesk/internal/transcript"
)

func TestStartOrchestratorDropsStaleAgentSessionID(t *testing.T) {
	env := newTestEnv(t)
	dir := filepath.Join(env.home, "proj-stale")
	mkdir(t, dir)

	p, err := env.eng.CreateProject("Stale", dir, false)
	if err != nil {
		t.Fatal(err)
	}
	env.eng.mu.Lock()
	p.Orchestrator.AgentSessionID = "missing-session-id"
	env.eng.saveProjectsLocked()
	env.eng.mu.Unlock()

	code, body := env.call(http.MethodPost, "/api/projects/start", cookieCred, map[string]any{"project": p.ID})
	if code != http.StatusOK {
		t.Fatalf("start returned %d: %v", code, body)
	}
	if calls := env.calls(); strings.Contains(calls, "--resume") {
		t.Fatalf("should drop --resume when transcript does not exist:\n%s", calls)
	}
	env.eng.mu.Lock()
	gotID := p.Orchestrator.AgentSessionID
	env.eng.mu.Unlock()
	if gotID != "" {
		t.Fatalf("stale AgentSessionID was not cleared: %q", gotID)
	}

	// When the transcript DOES exist on disk, --resume is passed.
	p2, err := env.eng.CreateProject("Saved", dir, false)
	if err != nil {
		t.Fatal(err)
	}
	savedPath := transcript.PathFor("claude", dir, "saved-session-id", "")
	mkdir(t, filepath.Dir(savedPath))
	if err := os.WriteFile(savedPath, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env.eng.mu.Lock()
	p2.Orchestrator.AgentSessionID = "saved-session-id"
	env.eng.saveProjectsLocked()
	env.eng.mu.Unlock()

	code, body = env.call(http.MethodPost, "/api/projects/start", cookieCred, map[string]any{"project": p2.ID})
	if code != http.StatusOK {
		t.Fatalf("start saved returned %d: %v", code, body)
	}
	if calls := env.calls(); !strings.Contains(calls, "--resume saved-session-id") {
		t.Fatalf("expected --resume saved-session-id when transcript exists:\n%s", calls)
	}
}

func TestStartOrchestratorPreventsDuplicateWhileStarting(t *testing.T) {
	env := newTestEnv(t)
	dir := filepath.Join(env.home, "proj-dup")
	mkdir(t, dir)
	p, err := env.eng.CreateProject("DupGuard", dir, false)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		code, body := env.call(http.MethodPost, "/api/projects/start", cookieCred, map[string]any{"project": p.ID})
		if code != http.StatusOK {
			t.Fatalf("start %d returned %d: %v", i, code, body)
		}
	}
	if n := strings.Count(env.calls(), "rex new "); n != 1 {
		t.Fatalf("expected 1 rex launch while starting, got %d:\n%s", n, env.calls())
	}
}

func TestStartOrchestratorDetectsTrustPromptAndConfirms(t *testing.T) {
	env := newTestEnv(t)
	dir := filepath.Join(env.home, "proj-trust")
	mkdir(t, dir)

	trustRex := `#!/bin/sh
echo "rex $*" >> "$HOME/calls.log"
cat >> "$HOME/calls.log"
echo >> "$HOME/calls.log"
case "$1" in
  list) echo '{"sessions":[]}' ;;
  new)  echo '{"session_id":"session:s1","initial_windows":[{"block_ids":["block:b1"]}]}' ;;
  capture)
    if [ -f "$HOME/trusted" ]; then
      echo "Claude Code ready"
    else
      printf ' Accessing workspace:\n\n %s\n\n Quick safety check: Is this a project you created or one you trust?\n\n ❯ No, exit\n   Yes, I trust this folder\n' "$HOME/proj-trust"
    fi
    ;;
  api)
    echo '{}'
    ;;
esac
exit 0
`
	rexPath := filepath.Join(env.home, "rexbin", "rex")
	if err := os.WriteFile(rexPath, []byte(trustRex), 0o700); err != nil {
		t.Fatal(err)
	}

	p, err := env.eng.CreateProject("TrustMe", dir, false)
	if err != nil {
		t.Fatal(err)
	}
	code, body := env.call(http.MethodPost, "/api/projects/start", cookieCred, map[string]any{"project": p.ID})
	if code != http.StatusOK {
		t.Fatalf("start returned %d: %v", code, body)
	}

	deadline := time.Now().Add(3 * time.Second)
	gotTrust := false
	for time.Now().Before(deadline) {
		_, res := env.call(http.MethodGet, "/api/projects", cookieCred, nil)
		projs, _ := res["projects"].([]any)
		if len(projs) == 1 {
			pv := projs[0].(map[string]any)
			if pv["orchestratorState"] == "needs_trust" && pv["orchestratorTrustDir"] == dir {
				gotTrust = true
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !gotTrust {
		t.Fatalf("expected project to transition to needs_trust for %s", dir)
	}

	// Bearer token must NEVER be allowed to confirm folder trust.
	code, _ = env.call(http.MethodPost, "/api/projects/trust", bearerCred, map[string]any{"project": p.ID})
	if code != http.StatusForbidden {
		t.Fatalf("bearer trust returned %d, want 403", code)
	}

	// App cookie confirms folder trust and writes Down + Enter to block:b1.
	code, body = env.call(http.MethodPost, "/api/projects/trust", cookieCred, map[string]any{"project": p.ID})
	if code != http.StatusOK {
		t.Fatalf("cookie trust returned %d: %v", code, body)
	}
	calls := env.calls()
	if !strings.Contains(calls, `"\u001b[B"`) || !strings.Contains(calls, `"\r"`) {
		t.Fatalf("expected trust confirmation to write Down then Enter, got:\n%s", calls)
	}
}

func TestStartOrchestratorReportsEarlyExitError(t *testing.T) {
	env := newTestEnv(t)
	dir := filepath.Join(env.home, "proj-exit")
	mkdir(t, dir)

	exitRex := `#!/bin/sh
echo "rex $*" >> "$HOME/calls.log"
case "$1" in
  list) echo '{"sessions":[]}' ;;
  new)  echo '{"session_id":"session:s2","initial_windows":[{"block_ids":["block:b2"]}]}' ;;
  capture)
    if [ ! -f "$HOME/seen" ]; then
      touch "$HOME/seen"
      echo "No conversation found with session ID: dead-id"
      exit 0
    fi
    echo "Error: block not found" >&2
    exit 1
    ;;
  api)
    echo "Error: block not found" >&2
    exit 1
    ;;
esac
exit 0
`
	if err := os.WriteFile(filepath.Join(env.home, "rexbin", "rex"), []byte(exitRex), 0o700); err != nil {
		t.Fatal(err)
	}
	p, err := env.eng.CreateProject("EarlyExit", dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if code, body := env.call(http.MethodPost, "/api/projects/start", cookieCred, map[string]any{"project": p.ID}); code != http.StatusOK {
		t.Fatalf("start returned %d: %v", code, body)
	}

	deadline := time.Now().Add(4 * time.Second)
	gotErr := ""
	for time.Now().Before(deadline) {
		_, res := env.call(http.MethodGet, "/api/projects", cookieCred, nil)
		projs, _ := res["projects"].([]any)
		if len(projs) == 1 {
			pv := projs[0].(map[string]any)
			if msg, _ := pv["orchestratorError"].(string); msg != "" {
				gotErr = msg
				break
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !strings.Contains(gotErr, "No conversation found with session ID") {
		t.Fatalf("orchestratorError = %q, want captured exit error", gotErr)
	}
}

func TestBypassFreshRestartClearsStaleAgentSessionID(t *testing.T) {
	env := newTestEnv(t)
	dir := filepath.Join(env.home, "proj-bypass")
	mkdir(t, dir)
	p, err := env.eng.CreateProject("BypassFresh", dir, false)
	if err != nil {
		t.Fatal(err)
	}
	env.eng.mu.Lock()
	p.Orchestrator.BlockID = "block:old"
	p.Orchestrator.AgentSessionID = "old-unsaved-id"
	env.eng.mu.Unlock()

	env.eng.recordOrchestrator(p.ID, "block:new", true)
	env.eng.mu.Lock()
	if p.Orchestrator.BlockID != "block:new" || p.Orchestrator.AgentSessionID != "" {
		env.eng.mu.Unlock()
		t.Fatalf("after fresh bypass restart: %+v", p.Orchestrator)
	}
	env.eng.agents = []agents.Agent{{
		BlockID: "block:new", Agent: "claude", Cwd: dir, State: "idle", InPane: true, AgentSessionID: "fresh-session-id",
	}}
	env.eng.mu.Unlock()

	env.eng.schedule()
	env.eng.mu.Lock()
	got := p.Orchestrator.AgentSessionID
	env.eng.mu.Unlock()
	if got != "fresh-session-id" {
		t.Fatalf("schedule did not adopt new session ID: got %q", got)
	}
}
