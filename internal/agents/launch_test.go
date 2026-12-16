package agents

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFakeRex(t *testing.T, script string) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("REX_BIN_DIR", dir)
	bin := filepath.Join(dir, "rex")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"+script), 0o700); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "calls.log")
}

func TestLaunchBlockResolvesExistingSessionByID(t *testing.T) {
	logPath := writeFakeRex(t, `
echo "$*" >> "$(dirname "$0")/calls.log"
if [ "$1" = list ] && [ "$2" = --json ]; then
  echo '{"sessions":[{"session_id":"session:s1","label":"homelab"},{"session_id":"session:s2","label":"homelab"}]}'
  exit 0
fi
if [ "$1" = run ]; then
  echo '{"block_ids":["block:b99"]}'
  exit 0
fi
exit 1
`)
	sid, bid, err := LaunchBlock("Homelab", "orchestrator", "/tmp/work", []string{"claude", "-n", "homelab-orchestrator"})
	if err != nil {
		t.Fatalf("LaunchBlock: %v", err)
	}
	if sid != "session:s1" || bid != "block:b99" {
		t.Fatalf("got (%q, %q), want (session:s1, block:b99)", sid, bid)
	}
	callsBytes, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	calls := string(callsBytes)
	if !strings.Contains(calls, "run -s session:s1 --json --focus=false --label orchestrator --cwd /tmp/work -- claude --settings") {
		t.Fatalf("expected rex run targeting session_id session:s1, got:\n%s", calls)
	}
	if strings.Contains(calls, "\nnew ") {
		t.Fatalf("should not create a duplicate session with rex new:\n%s", calls)
	}
}

func TestLaunchBlockCreatesNewSessionWhenMissing(t *testing.T) {
	logPath := writeFakeRex(t, `
echo "$*" >> "$(dirname "$0")/calls.log"
if [ "$1" = list ] && [ "$2" = --json ]; then
  echo '{"sessions":[{"session_id":"session:other","label":"Other"}]}'
  exit 0
fi
if [ "$1" = new ]; then
  echo '{"session_id":"session:new1","initial_windows":[{"block_ids":["block:b1"]}]}'
  exit 0
fi
exit 1
`)
	sid, bid, err := LaunchBlock("My Project", "orchestrator", "/tmp/proj", []string{"claude", "-n", "my-project-orchestrator"})
	if err != nil {
		t.Fatalf("LaunchBlock: %v", err)
	}
	if sid != "session:new1" || bid != "block:b1" {
		t.Fatalf("got (%q, %q), want (session:new1, block:b1)", sid, bid)
	}
	callsBytes, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(callsBytes), "new --json --cwd /tmp/proj --window orchestrator My Project -- claude --settings") {
		t.Fatalf("unexpected rex new invocation:\n%s", string(callsBytes))
	}
}
