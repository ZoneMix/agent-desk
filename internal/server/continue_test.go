package server

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentdesk/internal/desktop"
)

// Continue in Rex forks a Claude Desktop chat once. Clicked again while that
// fork may still sit at a startup question (and so is not listed yet), it
// says where the first one went instead of opening another tab.
func TestContinueDesktopOnce(t *testing.T) {
	env := newTestEnv(t)
	dir := filepath.Join(env.home, "Study Notes") // a folder name with a space
	mkdir(t, dir)
	const id = "0f0e0d0c-0b0a-4908-8706-050403020100"
	env.eng.sessions = []desktop.Session{{ID: id, Cwd: dir, Project: "Study Notes", Modified: time.Now()}}
	opens := func() int { return strings.Count(env.calls(), "agentdesk open ") }

	status, first := env.call("POST", "/api/continue", cookieCred, map[string]any{"key": "desktop:" + id})
	if status != http.StatusOK || first["session"] != "Study Notes" || first["already"] != nil {
		t.Fatalf("first continue: %d %v", status, first)
	}
	if want := "agentdesk open " + dir + " claude --resume " + id; !strings.Contains(env.calls(), want) {
		t.Fatalf("calls %q lack %q", env.calls(), want)
	}
	status, again := env.call("POST", "/api/continue", cookieCred, map[string]any{"key": "desktop:" + id})
	if status != http.StatusOK || again["already"] != true || again["session"] != "Study Notes" || again["since"] != first["since"] {
		t.Fatalf("second continue: %d %v", status, again)
	}
	if n := opens(); n != 1 {
		t.Fatalf("%d forks opened, want 1:\n%s", n, env.calls())
	}
	if status, _ := env.call("POST", "/api/continue", cookieCred, map[string]any{"key": "desktop:not-a-session"}); status != http.StatusNotFound {
		t.Fatalf("unknown chat: status %d, want 404", status)
	}
}

// A start that fails holds nothing back: the next click tries again.
func TestContinueDesktopRetryAfterFailure(t *testing.T) {
	env := newTestEnv(t)
	const id = "1f0e0d0c-0b0a-4908-8706-050403020100"
	env.eng.sessions = []desktop.Session{{ID: id, Cwd: env.home, Project: "home", Modified: time.Now()}}
	bin := filepath.Join(env.home, ".local", "bin", "agentdesk")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho 'Error: rex is not running' >&2\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if status, body := env.call("POST", "/api/continue", cookieCred, map[string]any{"key": "desktop:" + id}); status != http.StatusConflict || body["error"] != "rex is not running" {
		t.Fatalf("failed start: %d %v", status, body)
	}
	if err := os.WriteFile(bin, []byte(fakeCLI), 0o700); err != nil {
		t.Fatal(err)
	}
	if status, body := env.call("POST", "/api/continue", cookieCred, map[string]any{"key": "desktop:" + id}); status != http.StatusOK || body["already"] != nil {
		t.Fatalf("retry: %d %v", status, body)
	}
	if n := strings.Count(env.calls(), "agentdesk open "); n != 1 {
		t.Fatalf("%d forks opened after the retry, want 1", n)
	}
}
