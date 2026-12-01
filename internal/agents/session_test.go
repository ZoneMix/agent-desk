package agents

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// While Agent Desk drives a chat's /model picker, nothing else is typed into
// that pane: a queued message's Enter would save the choice as the default.
func TestNothingTypedWhilePicking(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	fake := "#!/bin/sh\necho \"$*\" >> \"$HOME/calls.log\"\n"
	if err := os.WriteFile(filepath.Join(bin, "agentdesk"), []byte(fake), 0o700); err != nil {
		t.Fatal(err)
	}
	a, other := Agent{BlockID: "block:p1", Agent: "claude"}, Agent{BlockID: "block:p2", Agent: "claude"}
	err := whilePicking(a, func() error {
		if err := Send(a, "a queued message"); !errors.Is(err, errPicking) {
			t.Errorf("Send while picking: %v", err)
		}
		if err := Key(a, "1"); !errors.Is(err, errPicking) {
			t.Errorf("Key while picking: %v", err)
		}
		if err := whilePicking(a, func() error { return nil }); !errors.Is(err, errPicking) {
			t.Errorf("a second switch ran at once: %v", err)
		}
		return Send(other, "another chat is not held up")
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := Send(a, "after"); err != nil {
		t.Fatalf("Send after picking: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(home, "calls.log"))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(data)); got != "send block:p2 -\nsend block:p1 -" {
		t.Errorf("calls:\n%s", got)
	}
}
