package server

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"agentdesk/internal/agents"
)

// paneRuns makes the fake rex report pid as the program in every pane.
func paneRuns(t *testing.T, env *testEnv, pid int) {
	t.Helper()
	fake := fmt.Sprintf("#!/bin/sh\nif [ \"$1\" = api ]; then echo '{\"child\":{\"pid\":%d}}'; fi\n", pid)
	if err := os.WriteFile(filepath.Join(env.home, "rexbin", "rex"), []byte(fake), 0o700); err != nil {
		t.Fatal(err)
	}
}

// The own-chat check reads the real connection: a client process running
// under the agent's process is its own chat, and the same client checked
// against another process is not.
func TestCallerIsAgentFromConnection(t *testing.T) {
	if _, err := os.Stat("/usr/sbin/lsof"); err != nil {
		t.Skip("lsof is not installed")
	}
	env := newTestEnv(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	// The client is a child of this test process, which plays the agent.
	client := exec.Command("/usr/bin/nc", "127.0.0.1", fmt.Sprint(ln.Addr().(*net.TCPAddr).Port))
	stdin, err := client.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Start(); err != nil {
		t.Skip("nc did not start: ", err)
	}
	// Closing stdin ends nc; its exit status doesn't matter.
	defer func() { _ = stdin.Close(); _ = client.Wait() }()
	if err := ln.(*net.TCPListener).SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	conn, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	r := httptest.NewRequest("POST", "/api/send", nil)
	r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, conn.LocalAddr()))
	r.RemoteAddr = conn.RemoteAddr().String()
	a := agents.Agent{BlockID: "block:a1", SessionID: "rex-session"}

	paneRuns(t, env, os.Getpid())
	if !callerIsAgent(r, a) {
		t.Error("a client running under the agent was not its own chat")
	}
	other := exec.Command("/bin/sleep", "5")
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Process.Kill(); _ = other.Wait() }() // only a stand-in agent
	paneRuns(t, env, other.Process.Pid)
	if callerIsAgent(r, a) {
		t.Error("a client was taken for an agent it does not run under")
	}
}
