package server

import (
	"testing"

	"agentdesk/internal/agents"
	"agentdesk/internal/transcript"
)

// A malformed transcript time falls back to the hook's, as the terminal UI
// does; one that is malformed too leaves the chat with no activity time.
func TestAgentViewActivity(t *testing.T) {
	const at = "2026-01-02T03:04:05Z"
	for _, c := range []struct{ lastTS, updatedAt, want string }{
		{"garbage", at, at}, {"", "not a time", ""},
	} {
		v := agentView(agents.Agent{BlockID: "block:a1", UpdatedAt: c.updatedAt}, transcript.Transcript{LastTS: c.lastTS}, false, nil)
		if v.LastActivity != c.want {
			t.Errorf("last %q, updated %q: LastActivity %q, want %q", c.lastTS, c.updatedAt, v.LastActivity, c.want)
		}
	}
}
