package agents

import "time"

// ArchiveKey is the chat's stable key, under which its archived state and
// the name you gave it are saved: its agent session ID, which outlives a
// restart in a new pane, else its pane's block ID.
func (a Agent) ArchiveKey() string {
	if a.AgentSessionID != "" {
		return "agent:" + a.AgentSessionID
	}
	return "agent:" + a.BlockID
}

// Activity is when a chat last did something: its transcript's last
// timestamp, else the hook's last report (updated_at), whichever parses
// first. It returns that time and its text as given; a malformed time
// counts as none, so both are empty when neither parses.
func Activity(lastTS, updatedAt string) (string, time.Time) {
	for _, s := range []string{lastTS, updatedAt} {
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return s, t
		}
	}
	return "", time.Time{}
}
