package server

import (
	"net/http"
	"path/filepath"
	"testing"

	"agentdesk/internal/projects"
)

func threadOf(env *testEnv, p *projects.Project, id string) *projects.Thread {
	env.eng.mu.Lock()
	defer env.eng.mu.Unlock()
	return p.Thread(id)
}

// Dragging a running chat onto a project makes it a thread there without
// launching anything or typing a task into it.
func TestAdoptChatJoinsProject(t *testing.T) {
	env := newTestEnv(t)
	p := env.project(filepath.Join(env.home, "demo"))
	key := env.agent("block:c1")
	status, body := env.call("POST", "/api/projects/adopt", cookieCred, map[string]any{"project": p.ID, "key": key})
	if status != http.StatusOK {
		t.Fatalf("adopt: status %d (%v)", status, body)
	}
	th := threadOf(env, p, body["thread"].(string))
	if th == nil || !th.Adopted || !th.Delivered || !th.Ran || th.StartedAt.IsZero() || th.Prompt != "" {
		t.Fatalf("adopted thread = %+v, want a running thread with no task", th)
	}
	if th.Ref.BlockID != "block:c1" || th.Dir != env.home || th.Agent != "claude" {
		t.Fatalf("adopted thread ref/dir/agent = %+v", th)
	}
	env.eng.mu.Lock()
	m := env.eng.membershipsLocked()[key]
	env.eng.mu.Unlock()
	if m[0] != p.ID || m[2] != "thread" {
		t.Fatalf("membership = %v, want thread of %s", m, p.ID)
	}
	// Dropping it on the same project again changes nothing.
	if status, again := env.call("POST", "/api/projects/adopt", cookieCred, map[string]any{"project": p.ID, "key": key}); status != http.StatusOK || again["thread"] != body["thread"] {
		t.Fatalf("re-adopt: status %d (%v)", status, again)
	}
	if n := len(p.Threads); n != 1 {
		t.Fatalf("threads = %d, want 1", n)
	}
}

// Dropping a project thread on another project moves it, and threads that
// waited on it in the old project stop waiting.
func TestAdoptMovesThreadBetweenProjects(t *testing.T) {
	env := newTestEnv(t)
	from := env.project(filepath.Join(env.home, "from"))
	to := env.project(filepath.Join(env.home, "to"))
	key := env.agent("block:t1")
	env.eng.mu.Lock()
	from.Threads = append(from.Threads,
		&projects.Thread{ID: "t1", Title: "One", Agent: "claude", Prompt: "task", Ref: projects.Ref{BlockID: "block:t1"}},
		&projects.Thread{ID: "t2", Title: "Two", Agent: "claude", Prompt: "next", Parent: "t1", After: []string{"t1"}})
	env.eng.mu.Unlock()
	if status, body := env.call("POST", "/api/projects/adopt", cookieCred, map[string]any{"project": to.ID, "key": key}); status != http.StatusOK || body["thread"] != "t1" {
		t.Fatalf("move: status %d (%v)", status, body)
	}
	moved := threadOf(env, to, "t1")
	if moved == nil || moved.Dir != from.Dir {
		t.Fatalf("moved thread = %+v, want it in the new project keeping its folder", moved)
	}
	if threadOf(env, from, "t1") != nil {
		t.Fatal("thread still in the old project")
	}
	if left := threadOf(env, from, "t2"); left.Parent != "" || len(left.After) != 0 {
		t.Fatalf("t2 still waits on the moved thread: %+v", left)
	}
}

func TestAdoptRefusesWhatCannotMove(t *testing.T) {
	env := newTestEnv(t)
	p := env.project(filepath.Join(env.home, "demo"))
	orch := env.agent("block:o1")
	env.eng.mu.Lock()
	p.Orchestrator = projects.Ref{BlockID: "block:o1"}
	env.eng.mu.Unlock()
	other := env.project(filepath.Join(env.home, "other"))
	for name, body := range map[string]map[string]any{
		"orchestrator": {"project": other.ID, "key": orch},
		"desktop chat": {"project": p.ID, "key": "desktop:abc"},
		"not running":  {"project": p.ID, "key": "agent:block:gone"},
		"no project":   {"project": "none", "key": env.agent("block:c2")},
	} {
		if status, out := env.call("POST", "/api/projects/adopt", cookieCred, body); status != http.StatusBadRequest {
			t.Errorf("%s: status %d (%v), want 400", name, status, out)
		}
	}
}

// Removing a thread from its project leaves its agent running as a chat.
func TestDetachThread(t *testing.T) {
	env := newTestEnv(t)
	p := env.project(filepath.Join(env.home, "demo"))
	key := env.agent("block:c1")
	_, body := env.call("POST", "/api/projects/adopt", cookieCred, map[string]any{"project": p.ID, "key": key})
	tid := body["thread"].(string)
	if status, out := env.call("POST", "/api/threads/detach", cookieCred, map[string]any{"project": p.ID, "thread": tid}); status != http.StatusOK {
		t.Fatalf("detach: status %d (%v)", status, out)
	}
	env.eng.mu.Lock()
	_, member := env.eng.membershipsLocked()[key]
	running := env.eng.agentByBlockLocked("block:c1") != nil
	env.eng.mu.Unlock()
	if member || !running {
		t.Fatalf("after detach: member %v, running %v; want a plain running chat", member, running)
	}
}
