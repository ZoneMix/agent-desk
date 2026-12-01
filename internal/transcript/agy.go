package transcript

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"strings"
)

// AgyAgent is the Antigravity CLI (agy). It writes one step per line to
// brain/<conversation>/.system_generated/logs/transcript_full.jsonl: the
// person's input, the model's replies (with thinking and tool calls) and a
// GENERIC step with each tool's result.
const AgyAgent = "agy"

const (
	agyUserInput = "USER_INPUT"
	agyResponse  = "PLANNER_RESPONSE"
	agyResult    = "GENERIC"
	agyError     = "ERROR"
)

type agyToolCall struct {
	Name string          `json:"name"`
	Args json.RawMessage `json:"args"`
}

type agyStep struct {
	Type      string          `json:"type"`
	Status    string          `json:"status"`
	CreatedAt string          `json:"created_at"`
	Content   json.RawMessage `json:"content"`
	Thinking  string          `json:"thinking"`
	Error     string          `json:"error"`
	Model     string          `json:"model"`
	ToolCalls []agyToolCall   `json:"tool_calls"`
}

type agyArgs struct {
	CommandLine  string `json:"CommandLine"`
	ToolSummary  string `json:"toolSummary"`
	AbsolutePath string `json:"AbsolutePath"`
	TargetFile   string `json:"TargetFile"`
}

var (
	agyRequest = regexp.MustCompile(`(?s)<USER_REQUEST>\s*(.*?)\s*</USER_REQUEST>`)
	agyStamps  = regexp.MustCompile(`(?m)^(Created|Completed) At: .*\n?`)
)

// agyTranscript is where agy keeps a conversation's steps.
func agyTranscript(home, conversationID string) string {
	return filepath.Join(home, ".gemini/antigravity-cli/brain", conversationID, ".system_generated/logs/transcript_full.jsonl")
}

func agyText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return ""
}

// splitAgyModel separates an agy model ID like "gemini-4-neon-xhigh" into its
// base model ("gemini-4-neon") and effort ("xhigh"). Fixed-budget models such
// as "gemini-pro-orchestrator-neon" return an empty effort.
func splitAgyModel(raw string) (model, effort string) {
	for _, eff := range []string{"xhigh", "medium", "high", "low", "max"} {
		suffix := "-" + eff
		if strings.HasSuffix(raw, suffix) && len(raw) > len(suffix) {
			return strings.TrimSuffix(raw, suffix), eff
		}
	}
	return raw, ""
}

// parseAgyLine adds one agy step to t; a torn or foreign line adds nothing.
func parseAgyLine(line string, t Transcript, msgs []Message) (Transcript, []Message) {
	var st agyStep
	if json.Unmarshal([]byte(line), &st) != nil {
		return t, msgs
	}
	if st.Model != "" {
		t.Meta.Model, t.Meta.Effort = splitAgyModel(st.Model)
		t.Meta.ModelSeen++
		t.Meta.EffortSeen++
	}
	if st.Type == agyResult {
		return t, attachAgyResult(msgs, st)
	}
	items := agyMessages(st)
	if len(items) > 0 && st.CreatedAt != "" {
		t.LastTS = st.CreatedAt
	}
	for _, it := range items {
		it.TS = st.CreatedAt
		msgs = appendMessage(msgs, it)
	}
	return t, msgs
}

func agyMessages(st agyStep) []Message {
	text := agyText(st.Content)
	switch st.Type {
	case agyUserInput:
		if m := agyRequest.FindStringSubmatch(text); m != nil {
			text = m[1]
		}
		clean, from := cleanUser(text)
		if clean == "" {
			return nil
		}
		return []Message{{Kind: KindUser, Text: clean, From: from}}
	case agyResponse:
		var out []Message
		if s := strings.TrimSpace(st.Thinking); s != "" {
			out = append(out, Message{Kind: KindThinking, Text: s})
		}
		if strings.TrimSpace(text) != "" {
			out = append(out, Message{Kind: KindAssistant, Text: text})
		}
		for _, c := range st.ToolCalls {
			out = append(out, Message{Kind: KindTool, Tools: []Tool{agyTool(c)}})
		}
		return out
	}
	return nil
}

func agyTool(c agyToolCall) Tool {
	t := toolOf(c.Name, c.Args)
	var a agyArgs
	_ = json.Unmarshal(c.Args, &a) // other tools keep toolOf's summary
	if s := firstNonEmpty(a.ToolSummary, a.CommandLine, base(a.AbsolutePath), base(a.TargetFile)); s != "" && t.Summary == "" {
		t.Summary = clip(s, summaryChars)
	}
	if a.CommandLine != "" {
		t.Input = clipKeep(a.CommandLine, maxToolInput)
	} else {
		t.Input = inputOf(c.Args)
	}
	return t
}

// attachAgyResult puts a GENERIC step's output on the latest tool call that
// has none yet. msgs is the caller's copy; the Tools slice is copied first.
func attachAgyResult(msgs []Message, st agyStep) []Message {
	out := strings.TrimSpace(agyStamps.ReplaceAllString(agyText(st.Content), ""))
	if out == "" {
		out = st.Error
	}
	for i := len(msgs) - 1; i >= 0 && i >= len(msgs)-maxLookback; i-- {
		for j := len(msgs[i].Tools) - 1; j >= 0; j-- {
			if msgs[i].Tools[j].Output != "" {
				continue
			}
			tools := append([]Tool(nil), msgs[i].Tools...)
			tools[j].Output = clipKeep(out, maxToolOutput)
			tools[j].Failed = st.Status == agyError
			msgs[i].Tools = tools
			return msgs
		}
	}
	return msgs
}
