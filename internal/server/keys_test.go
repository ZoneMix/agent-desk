package server

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"agentdesk/internal/projects"
	"agentdesk/internal/transcript"
)

// threadProject is one project with a thread "t1" running in block.
func threadProject(home, block string) []*projects.Project {
	started := time.Now().UTC()
	return []*projects.Project{{ID: "p1", Name: "proj", Dir: filepath.Join(home, "proj"), MaxThreads: 1, Threads: []*projects.Thread{
		{ID: "t1", Title: "Ship it", Agent: "claude", Prompt: "p", Ref: projects.Ref{BlockID: block}, StartedAt: started, Delivered: true, Ran: true},
	}}}
}

// A thread's chat key is its agent's while it runs, thread:<project>/<thread>
// once its agent is closed (read only, from its transcript), and none before
// it starts. Agent-only routes refuse any other kind of key.
func TestChatKeys(t *testing.T) {
	env := newTestEnv(t)
	running := env.agent("block:r1")
	p := threadProject(env.home, "block:r1")[0]
	p.Threads = append(p.Threads,
		&projects.Thread{ID: "t2", Title: "Closed", Agent: "claude", Prompt: "p", Resolved: true, StartedAt: time.Now().UTC(), Ref: projects.Ref{AgentSessionID: "sess-closed"}},
		&projects.Thread{ID: "t3", Title: "Waiting", Agent: "claude", Prompt: "p", After: []string{"t1"}})
	env.eng.projects = []*projects.Project{p}
	writeTranscript(t, p.Dir, "sess-closed", `{"type":"assistant","timestamp":"2026-01-02T03:04:05Z","message":{"content":[{"type":"text","text":"All done."}]}}`)

	_, body := env.call("GET", "/api/projects", bearerCred, nil)
	threads := body["projects"].([]any)[0].(map[string]any)["threads"].([]any)
	for i, want := range []struct {
		key    string
		closed bool
	}{{running, false}, {"thread:p1/t2", true}, {"", false}} {
		th := threads[i].(map[string]any)
		if got, closed := th["key"], th["closed"] == true; got != want.key || closed != want.closed {
			t.Errorf("thread %s: key %q closed %v, want %q %v", th["id"], got, closed, want.key, want.closed)
		}
	}

	status, msgs := env.call("GET", "/api/messages?key="+url.QueryEscape("thread:p1/t2"), bearerCred, nil)
	list, _ := msgs["messages"].([]any)
	if status != http.StatusOK || msgs["closed"] != true || len(list) != 1 || list[0].(map[string]any)["text"] != "All done." {
		t.Fatalf("closed thread messages: status %d, body %v", status, msgs)
	}
	for _, key := range []string{"thread:p1", "thread:p1/none", "thread:none/t2", "thread:p1/t3", "agent:block:none"} {
		if status, _ := env.call("GET", "/api/messages?key="+url.QueryEscape(key), bearerCred, nil); status != http.StatusNotFound {
			t.Errorf("messages for %q: status %d, want 404", key, status)
		}
	}
	for _, key := range []string{"thread:p1/t2", "desktop:x", "agent:r1"} {
		if status, _ := env.call("POST", "/api/stop", bearerCred, map[string]any{"key": key}); status != http.StatusBadRequest {
			t.Errorf("stop %q: status %d, want 400", key, status)
		}
	}
}

func writeTranscript(t *testing.T, dir, session, line string) {
	t.Helper()
	path := transcript.PathFor("claude", dir, session, "")
	mkdir(t, filepath.Dir(path))
	if err := os.WriteFile(path, []byte(line+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}
