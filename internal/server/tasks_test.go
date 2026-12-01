package server

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A chat's background tasks reach its state as a count and GET /api/tasks as a list.
func TestTasksRouteAndCount(t *testing.T) {
	env := newTestEnv(t)
	key := env.agent("block:a")
	path := filepath.Join(env.home, "sess-a.jsonl")
	lines := []string{
		`{"type":"assistant","timestamp":"2026-01-02T10:00:00Z","message":{"content":[{"type":"tool_use","id":"tu1","name":"Bash","input":{"command":"npm run dev","description":"Start the dev server","run_in_background":true}}]}}`,
		`{"type":"user","timestamp":"2026-01-02T10:00:01Z","message":{"content":[{"tool_use_id":"tu1","type":"tool_result","content":"running"}]},"toolUseResult":{"backgroundTaskId":"b1"}}`,
		`{"type":"assistant","timestamp":"2026-01-02T10:01:00Z","message":{"content":[{"type":"tool_use","id":"tu2","name":"Bash","input":{"command":"go test ./...","description":"Run the tests","run_in_background":true}}]}}`,
		`{"type":"user","timestamp":"2026-01-02T10:01:01Z","message":{"content":[{"tool_use_id":"tu2","type":"tool_result","content":"running"}]},"toolUseResult":{"backgroundTaskId":"b2"}}`,
		`{"type":"queue-operation","operation":"enqueue","timestamp":"2026-01-02T10:02:00Z","content":"<task-notification>\n<task-id>b2</task-id>\n<status>completed</status>\n</task-notification>"}`,
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	e := env.eng
	e.mu.Lock()
	e.paths[key] = path
	e.reindexTasksLocked()
	e.mu.Unlock()

	code, out := env.call(http.MethodGet, "/api/tasks?key="+key, cookieCred, nil)
	if code != http.StatusOK {
		t.Fatalf("GET /api/tasks: %d %v", code, out)
	}
	list, _ := out["tasks"].([]any)
	if len(list) != 2 {
		t.Fatalf("want two tasks, got %v", out)
	}
	first, _ := list[0].(map[string]any)
	if first["id"] != "b1" || first["state"] != "running" || first["kind"] != "shell" || first["command"] != "npm run dev" || first["started"] != "2026-01-02T10:00:00Z" {
		t.Fatalf("running first: %v", first)
	}
	if second, _ := list[1].(map[string]any); second["state"] != "done" || second["ended"] != "2026-01-02T10:02:00Z" {
		t.Fatalf("then the finished one: %v", second)
	}
	// Another chat, or none, has no tasks.
	if code, out := env.call(http.MethodGet, "/api/tasks?key=agent:block:zz", cookieCred, nil); code != http.StatusOK || len(out["tasks"].([]any)) != 0 {
		t.Fatalf("unknown chat: %d %v", code, out)
	}
	chats, _ := env.state()["chats"].([]any)
	if len(chats) != 1 || chats[0].(map[string]any)["tasks"] != float64(1) {
		t.Fatalf("the chat's state counts one running task: %v", chats)
	}
}
