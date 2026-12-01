package transcript

import (
	"encoding/json"
	"regexp"
)

var shellTags = regexp.MustCompile(`<(bash-input|bash-stdout|bash-stderr)\b`)

// shellText reports whether raw user text is a "!" shell command or its output.
func shellText(raw string) bool { return shellTags.MatchString(raw) }

// attachment is a record Claude Code adds beside the conversation. A message
// the person types while the agent is busy is one: a queued_command, never
// a user record of its own.
type attachment struct {
	Type        string          `json:"type"`
	Prompt      json.RawMessage `json:"prompt"`
	CommandMode string          `json:"commandMode"`
	HumanTurn   bool            `json:"humanTurn"`
	Origin      *struct {
		Kind string `json:"kind"`
	} `json:"origin"`
}

// queuedPrompt is a message the person typed mid-turn, from its attachment.
func queuedPrompt(rec record) (Message, bool) {
	a := rec.Attachment
	if rec.IsSidechain || a == nil || a.Type != "queued_command" || a.CommandMode != "prompt" {
		return Message{}, false
	}
	if !a.HumanTurn && (a.Origin == nil || a.Origin.Kind != "human") {
		return Message{}, false
	}
	blocks, text := blocksOf(a.Prompt)
	for _, b := range blocks {
		if b.Type == "text" {
			text += b.Text + "\n"
		}
	}
	clean, from := cleanUser(text)
	if clean == "" {
		return Message{}, false
	}
	return Message{Kind: KindUser, Text: clean, From: from, ID: rec.UUID, TS: rec.Timestamp, Shell: shellText(text)}, true
}

// IsRequest reports whether m is a message the person sent: something typed
// in the pane or sent from Agent Desk, not a peer's message, a tool result, a
// note Claude Code wrote, a compaction summary or a "!" shell command.
func IsRequest(m Message) bool {
	return realPrompt(m) && !m.Shell && !m.Compacted
}
