package server

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// One pane, open while $HOME/open exists, that waits at the trust question.
const onePaneRex = `#!/bin/sh
echo "rex $*" >> "$HOME/calls.log"
case "$1" in
  list) echo '{"sessions":[{"session_id":"session:s1","label":"Restarted"}]}' ;;
  run|new) touch "$HOME/open"; echo '{"session_id":"session:s1","block_ids":["block:b1"]}' ;;
  capture)
    [ -f "$HOME/open" ] || exit 1
    printf ' Accessing workspace:\n\n /x\n\n Quick safety check\n\n ❯ No, exit\n   Yes, I trust this folder\n' ;;
  *) exit 1 ;;
esac
`

// Start after a server restart goes on with the pane that is still waiting,
// and opens a new one only when that pane is gone.
func TestStartAfterARestartReusesTheWaitingPane(t *testing.T) {
	for _, c := range []struct {
		name  string
		open  bool
		panes int
	}{{"pane still open", true, 1}, {"pane closed", false, 2}} {
		t.Run(c.name, func(t *testing.T) {
			env := newTestEnv(t)
			if err := os.WriteFile(filepath.Join(env.home, "rexbin", "rex"), []byte(onePaneRex), 0o700); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(env.home, "proj")
			mkdir(t, dir)
			p, err := env.eng.CreateProject("Restarted", dir, false)
			if err != nil {
				t.Fatal(err)
			}
			start := func() {
				t.Helper()
				if code, body := env.call(http.MethodPost, "/api/projects/start", cookieCred, map[string]any{"project": p.ID}); code != http.StatusOK {
					t.Fatalf("start: %d %v", code, body)
				}
			}
			start()
			env.restart()
			if !c.open {
				if err := os.Remove(filepath.Join(env.home, "open")); err != nil {
					t.Fatal(err)
				}
			}
			start()
			if n := strings.Count(env.calls(), "rex run ") + strings.Count(env.calls(), "rex new "); n != c.panes {
				t.Errorf("panes opened = %d, want %d:\n%s", n, c.panes, env.calls())
			}

			state := func() any {
				_, res := env.call(http.MethodGet, "/api/projects", cookieCred, nil)
				return res["projects"].([]any)[0].(map[string]any)["orchestratorState"]
			}
			for deadline := time.Now().Add(5 * time.Second); state() != "needs_trust"; time.Sleep(20 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatalf("state = %v, want needs_trust so the question can be answered here", state())
				}
			}

			// A pane that never connects is given up on: the next Start opens a new one.
			env.eng.finishOrchLaunchError(p.ID, "block:b1", "The orchestrator did not connect in time.")
			start()
			if n := strings.Count(env.calls(), "rex run "); n != c.panes+1 {
				t.Errorf("panes opened after a failed start = %d, want %d", n, c.panes+1)
			}
		})
	}
}
