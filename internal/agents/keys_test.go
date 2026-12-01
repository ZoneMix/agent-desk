package agents

import "testing"

func TestArchiveKey(t *testing.T) {
	if k := (Agent{BlockID: "block:b", AgentSessionID: "s1"}).ArchiveKey(); k != "agent:s1" {
		t.Errorf("with a session: %q", k)
	}
	if k := (Agent{BlockID: "block:b"}).ArchiveKey(); k != "agent:block:b" {
		t.Errorf("without one: %q", k)
	}
}

// The engine and the terminal UI both order chats by Activity, so they agree
// on a malformed time: it counts as none.
func TestActivity(t *testing.T) {
	const ts, at = "2026-01-02T03:04:05.5Z", "2026-01-02T00:00:00Z"
	cases := []struct{ lastTS, updatedAt, want string }{
		{ts, at, ts}, {"", at, at}, {"garbage", at, at}, {"garbage", "also garbage", ""}, {"", "", ""},
	}
	for _, c := range cases {
		got, when := Activity(c.lastTS, c.updatedAt)
		if got != c.want || when.IsZero() != (c.want == "") {
			t.Errorf("Activity(%q, %q) = %q, %v; want %q", c.lastTS, c.updatedAt, got, when, c.want)
		}
	}
}
