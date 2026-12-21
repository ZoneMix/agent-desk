package server

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A worktree is not taken away from an agent in the middle of its work, by
// either action that deletes the folder.
func TestWorktreeStaysWhileAnAgentWorksInIt(t *testing.T) {
	env := newTestEnv(t)
	wireFakeACP(t, env)
	repo := filepath.Join(env.home, "repo")
	initGitRepo(t, repo)
	status, created := env.call("POST", "/api/new", cookieCred, map[string]any{"agent": "agy", "dir": repo, "transport": "acp", "worktree": true})
	if status != http.StatusOK {
		t.Fatalf("new chat in a worktree: %d %v", status, created)
	}
	key := created["key"].(string)
	snap, _ := env.eng.acpManager().Snapshot(key)
	refused := func(who string) {
		t.Helper()
		for path, body := range map[string]map[string]any{
			"/api/worktree/remove": {"key": key, "force": true},
			"/api/worktree/merge":  {"key": key, "remove": true},
		} {
			status, res := env.call("POST", path, cookieCred, body)
			if msg, _ := res["error"].(string); status != http.StatusConflict || !strings.Contains(msg, "working in this worktree") {
				t.Errorf("%s while %s works: %d %v, want a 409 that says so", path, who, status, res)
			}
		}
		if _, err := os.Stat(snap.Cwd); err != nil {
			t.Fatalf("the folder is gone while %s works: %v", who, err)
		}
	}

	if status, res := env.call("POST", "/api/send", cookieCred, map[string]any{"key": key, "text": "slow_cancel"}); status != http.StatusOK {
		t.Fatalf("send: %d %v", status, res)
	}
	waitACPState(t, env, key, "working")
	refused("the chat's own agent")

	if status, res := env.call("POST", "/api/key", cookieCred, map[string]any{"key": key, "name": "escape"}); status != http.StatusOK {
		t.Fatalf("interrupt: %d %v", status, res)
	}
	waitACPState(t, env, key, "done")
	env.agent("block:other")
	env.eng.agents[0].Cwd, env.eng.agents[0].State = filepath.Join(snap.Cwd, "docs"), "working"
	refused("another agent")

	env.eng.agents[0].State = "idle"
	if status, res := env.call("POST", "/api/worktree/remove", cookieCred, map[string]any{"key": key, "force": true}); status != http.StatusOK {
		t.Fatalf("remove once nobody works there: %d %v", status, res)
	}
	if _, err := os.Stat(snap.Cwd); !os.IsNotExist(err) {
		t.Errorf("the folder is still there: %v", err)
	}
}
