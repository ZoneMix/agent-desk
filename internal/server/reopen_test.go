package server

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentdesk/internal/agents"
	"agentdesk/internal/projects"
	"agentdesk/internal/transcript"
)

// Reopening a thread resumes its conversation. When that conversation is no
// longer on disk the new agent starts empty, so it is given the task again.
func TestReopenedThreadHasItsTask(t *testing.T) {
	for _, c := range []struct {
		name      string
		prompt    string
		saved     bool // the conversation is still on disk
		wantSent  bool
		wantState string
	}{
		{"conversation gone", "write the migration", false, true, "starting"},
		{"conversation saved", "write the migration", true, false, "idle"},
		{"a chat moved into the project, with no task", "", false, false, "idle"},
	} {
		t.Run(c.name, func(t *testing.T) {
			env := newTestEnv(t)
			dir := filepath.Join(env.home, "proj")
			mkdir(t, dir)
			p, err := env.eng.CreateProject("Reopen", dir, false)
			if err != nil {
				t.Fatal(err)
			}
			const oldSession = "old-session"
			if c.saved {
				path := transcript.PathFor("claude", dir, oldSession, "")
				mkdir(t, filepath.Dir(path))
				if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			long := time.Now().Add(-time.Hour)
			env.eng.mu.Lock()
			p.Threads = append(p.Threads, &projects.Thread{
				ID: "t1", Title: "Migration", Agent: "claude", Prompt: c.prompt, Adopted: c.prompt == "",
				CreatedAt: long, StartedAt: long, Delivered: true, Ran: true, Resolved: true,
				Ref: projects.Ref{BlockID: "block:old", AgentSessionID: oldSession},
			})
			env.eng.mu.Unlock()

			code, body := env.call(http.MethodPost, "/api/threads/resolve", cookieCred, map[string]any{"project": p.ID, "thread": "t1", "resolved": false})
			if code != http.StatusOK {
				t.Fatalf("reopen: %d %v", code, body)
			}
			if got := strings.Contains(env.calls(), "--resume "+oldSession); got != c.saved {
				t.Errorf("resumed = %v, want %v:\n%s", got, c.saved, env.calls())
			}
			env.eng.mu.Lock()
			env.eng.agents = []agents.Agent{{BlockID: "block:fake", Agent: "claude", Cwd: dir, State: "idle", InPane: true, SessionID: "rex-session", AgentSessionID: "new-session"}}
			env.eng.mu.Unlock()
			env.eng.schedule()
			env.eng.WaitBackground()

			if got := strings.Contains(env.calls(), "agentdesk send block:fake"); got != c.wantSent {
				t.Errorf("task sent = %v, want %v:\n%s", got, c.wantSent, env.calls())
			}
			if c.wantSent && !strings.Contains(env.calls(), c.prompt) {
				t.Errorf("the agent was not sent %q:\n%s", c.prompt, env.calls())
			}
			_, list := env.call(http.MethodGet, "/api/projects", cookieCred, nil)
			thread := list["projects"].([]any)[0].(map[string]any)["threads"].([]any)[0].(map[string]any)
			if thread["state"] != c.wantState {
				t.Errorf("state = %v, want %s", thread["state"], c.wantState)
			}
		})
	}
}
