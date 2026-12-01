package server

import (
	"slices"
	"testing"
)

func TestNewArgvAgy(t *testing.T) {
	if got := newArgv("agy", false); !slices.Equal(got, []string{"agy", "--model", "gemini-4-neon-xhigh"}) {
		t.Errorf("agy = %v", got)
	}
	if got := newArgv("agy", true); !slices.Equal(got, []string{"agy", "--model", "gemini-4-neon-xhigh", "--dangerously-skip-permissions"}) {
		t.Errorf("agy bypass = %v", got)
	}
	if got := newArgv("claude", true); !slices.Equal(got, []string{"claude", "--permission-mode", bypassMode}) {
		t.Errorf("claude bypass = %v", got)
	}
	for _, a := range []string{"claude", "grok", "agy"} {
		if !newAgents[a] {
			t.Errorf("%s cannot start", a)
		}
	}
	if newAgents["codex"] {
		t.Error("codex should not start")
	}
	if got := withBypass([]string{"agy", "--resume", "abc"}); !slices.Equal(got, []string{"agy", "--resume", "abc", "--dangerously-skip-permissions"}) {
		t.Errorf("withBypass agy = %v", got)
	}
	if got := withBypass([]string{"agy", "--dangerously-skip-permissions"}); !slices.Equal(got, []string{"agy", "--dangerously-skip-permissions"}) {
		t.Errorf("withBypass agy idempotent = %v", got)
	}
}
