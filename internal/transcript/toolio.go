package transcript

import (
	"encoding/json"
	"strings"
)

// A tool's details for the expanded view: what it was given and what it
// returned. Claude records a tool's result later, in a user record whose
// tool_result block names the tool_use it answers.

const (
	maxToolInput  = 2000
	maxToolOutput = 4000
)

type resultBlock struct {
	Type      string          `json:"type"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
}

// inputOf shows a tool's input: a shell command as typed, otherwise its JSON.
func inputOf(raw json.RawMessage) string {
	var in struct {
		Command string `json:"command"`
	}
	if json.Unmarshal(raw, &in) == nil && in.Command != "" {
		return clipKeep(in.Command, maxToolInput)
	}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return ""
	}
	pretty, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return ""
	}
	return clipKeep(string(pretty), maxToolInput)
}

// clipKeep shortens long text, keeping its start and its end.
func clipKeep(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	head := n * 2 / 3
	return string(r[:head]) + "\n…\n" + string(r[len(r)-(n-head):])
}

func resultText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) != nil {
		return ""
	}
	var b strings.Builder
	for _, p := range parts {
		switch p.Type {
		case "text":
			b.WriteString(p.Text)
		case "image":
			b.WriteString("[image]")
		}
	}
	return b.String()
}

// attachResults copies tool results from a user record onto the tool calls
// they answer, looking back through recent messages. msgs is the caller's
// own copy; a message's Tools slice is copied before it changes, because
// older snapshots of the transcript may still be read elsewhere.
func attachResults(msgs []Message, content json.RawMessage) {
	var blocks []resultBlock
	if json.Unmarshal(content, &blocks) != nil {
		return
	}
	for _, b := range blocks {
		if b.Type != "tool_result" || b.ToolUseID == "" {
			continue
		}
		setResult(msgs, b)
	}
}

func setResult(msgs []Message, b resultBlock) {
	for i := len(msgs) - 1; i >= 0 && i >= len(msgs)-maxLookback; i-- {
		for j, t := range msgs[i].Tools {
			if t.ID != b.ToolUseID {
				continue
			}
			tools := append([]Tool(nil), msgs[i].Tools...)
			tools[j].Output = clipKeep(strings.TrimSpace(resultText(b.Content)), maxToolOutput)
			tools[j].Failed = b.IsError
			tools[j].Images = resultImages(b.Content)
			msgs[i].Tools = tools
			return
		}
	}
}

const maxLookback = 40 // tool results arrive soon after their call
