package transcript

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var (
	injectedTags = []string{
		"system-reminder", "command-name", "command-message", "command-args", "local-command-stdout",
		"local-command-stderr", "task-notification", "user-prompt-submit-hook", "project", "channel-context", "context",
	}
	injected     []*regexp.Regexp
	wrapperTags  = regexp.MustCompile(`</?(wake|bash-input|bash-stdout|bash-stderr|pasted_content|user_query)\b[^>]*>`)
	crossSession = regexp.MustCompile(`(?s)<cross-session-message\b[^>]*from-name="([^"]*)"[^>]*>(.*?)</cross-session-message>`)
	spaces       = regexp.MustCompile(`\s+`)
)

const summaryChars = 90
const diffMaxLines = 40

func init() {
	for _, t := range injectedTags {
		injected = append(injected, regexp.MustCompile(`(?s)<`+t+`\b[^>]*>.*?</`+t+`>`))
	}
}

func clip(s string, n int) string {
	line := strings.TrimSpace(spaces.ReplaceAllString(s, " "))
	r := []rune(line)
	if len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return line
}

func cleanUser(text string) (string, string) {
	if m := crossSession.FindStringSubmatch(text); m != nil {
		return strings.TrimSpace(m[2]), m[1]
	}
	typed := typedCommand(text)
	for _, re := range injected {
		text = re.ReplaceAllString(text, "")
	}
	if clean := strings.TrimSpace(wrapperTags.ReplaceAllString(text, "")); clean != "" || typed == "" {
		return clean, ""
	}
	return typed, "" // a command typed with a request (commands.go)
}

type record struct {
	Type        string          `json:"type"`
	IsSidechain bool            `json:"isSidechain"`
	IsMeta      bool            `json:"isMeta"`
	Timestamp   string          `json:"timestamp"`
	Message     *claudeMessage  `json:"message"`
	Effort      string          `json:"effort"`
	CustomTitle string          `json:"customTitle"`
	AgentName   string          `json:"agentName"`
	Mode        string          `json:"permissionMode"`
	Content     json.RawMessage `json:"content"`
	ToolCalls   []grokToolCall  `json:"tool_calls"`
	ModelID     string          `json:"model_id"`
	Reasoning   string          `json:"reasoning_effort"`
	Synthetic   string          `json:"synthetic_reason"`
	UUID        string          `json:"uuid"`             // Claude's id for the record
	PromptIndex *int            `json:"prompt_index"`     // Grok's number for a prompt
	Compacted   bool            `json:"isCompactSummary"` // the summary a compaction starts the chat again with
	Attachment  *attachment     `json:"attachment"`
	Origin      *struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
		Body string `json:"body"`
	} `json:"origin"`
}

type claudeMessage struct {
	Model   string          `json:"model"`
	Content json.RawMessage `json:"content"`
}

type block struct {
	Type     string          `json:"type"`
	Text     string          `json:"text"`
	Thinking string          `json:"thinking"` // a thinking summary, when the session asked for them
	Name     string          `json:"name"`
	ID       string          `json:"id"`
	Input    json.RawMessage `json:"input"`
}

type grokToolCall struct {
	Name     string `json:"name"`
	Function *struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	} `json:"function"`
	Arguments json.RawMessage `json:"arguments"`
}

type toolInput struct {
	FilePath    string `json:"file_path"`
	Path        string `json:"path"`
	Description string `json:"description"`
	Command     string `json:"command"`
	Pattern     string `json:"pattern"`
	URL         string `json:"url"`
	Query       string `json:"query"`
	Prompt      string `json:"prompt"`
	OldString   string `json:"old_string"`
	NewString   string `json:"new_string"`
	Content     string `json:"content"`
	Edits       []struct {
		OldString string `json:"old_string"`
		NewString string `json:"new_string"`
	} `json:"edits"`
	Questions []struct {
		Question string `json:"question"`
		Options  []struct {
			Label string `json:"label"`
		} `json:"options"`
	} `json:"questions"`
}

func diffLines(old, neu string) []DiffLine {
	var out []DiffLine
	for _, l := range strings.Split(old, "\n") {
		out = append(out, DiffLine{Op: '-', Text: l})
	}
	for _, l := range strings.Split(neu, "\n") {
		out = append(out, DiffLine{Op: '+', Text: l})
	}
	if len(out) > diffMaxLines {
		out = append(out[:diffMaxLines], DiffLine{Op: ' ', Text: "…"})
	}
	return out
}

func toolOf(name string, raw json.RawMessage) Tool {
	var in toolInput
	_ = json.Unmarshal(raw, &in) // tools without these fields just get a bare name
	file := in.FilePath
	if file == "" {
		file = in.Path
	}
	summary := firstNonEmpty(in.Description, in.Command, base(file), in.Pattern, in.URL, in.Query, in.Prompt)
	t := Tool{Name: name, Summary: clip(summary, summaryChars)}
	switch {
	case in.OldString != "" || in.NewString != "":
		t.Diff = diffLines(in.OldString, in.NewString)
		t.Added, t.Removed = lineChanges(in.OldString, in.NewString)
	case len(in.Edits) > 0:
		for _, e := range in.Edits {
			t.Diff = append(t.Diff, diffLines(e.OldString, e.NewString)...)
			add, del := lineChanges(e.OldString, e.NewString)
			t.Added, t.Removed = t.Added+add, t.Removed+del
		}
	case name == "Write" && in.Content != "":
		t.Diff = diffLines("", in.Content)[1:]
		t.Added = len(splitLines(in.Content))
	}
	return t
}

func base(p string) string {
	if p == "" {
		return ""
	}
	return filepath.Base(p)
}

func firstNonEmpty(xs ...string) string {
	for _, x := range xs {
		if strings.TrimSpace(x) != "" {
			return x
		}
	}
	return ""
}

func questionsOf(raw json.RawMessage) []Question {
	var in toolInput
	_ = json.Unmarshal(raw, &in) // a malformed question shows as empty
	var qs []Question
	for _, q := range in.Questions {
		item := Question{Question: q.Question}
		for _, o := range q.Options {
			item.Options = append(item.Options, o.Label)
		}
		qs = append(qs, item)
	}
	return qs
}

func blocksOf(raw json.RawMessage) ([]block, string) {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return nil, s
	}
	var bs []block
	_ = json.Unmarshal(raw, &bs) // unknown shapes contribute nothing
	return bs, ""
}

func parseClaude(rec record) []Message {
	if rec.IsSidechain || rec.Message == nil {
		return nil
	}
	blocks, text := blocksOf(rec.Message.Content)
	switch rec.Type {
	case "user":
		// A message from another Claude session (say, a thread reporting to
		// its orchestrator) is a hidden record with a peer origin.
		if rec.Origin != nil && rec.Origin.Kind == "peer" && strings.TrimSpace(rec.Origin.Body) != "" {
			return []Message{{Kind: KindUser, Text: strings.TrimSpace(rec.Origin.Body), From: rec.Origin.Name}}
		}
		if rec.IsMeta {
			return nil
		}
		images := 0
		for _, b := range blocks {
			if b.Type == "text" {
				text += b.Text + "\n"
			} else if b.Type == "image" {
				images++
			}
		}
		clean, from := cleanUser(text)
		if clean == "" && images == 0 {
			return nil
		}
		return []Message{{Kind: KindUser, Text: clean, Images: images, From: from, ID: rec.UUID, Shell: shellText(text), Compacted: rec.Compacted}}
	case "assistant":
		var out []Message
		for _, b := range blocks {
			switch {
			case b.Type == "thinking" && strings.TrimSpace(b.Thinking) != "":
				out = append(out, Message{Kind: KindThinking, Text: strings.TrimSpace(b.Thinking)})
			case b.Type == "text" && strings.TrimSpace(b.Text) != "":
				out = append(out, Message{Kind: KindAssistant, Text: b.Text})
			case b.Type == "tool_use" && b.Name == "AskUserQuestion":
				out = append(out, Message{Kind: KindQuestion, Questions: questionsOf(b.Input)})
			case b.Type == "tool_use":
				t := toolOf(b.Name, b.Input)
				t.ID, t.Input = b.ID, inputOf(b.Input)
				out = append(out, Message{Kind: KindTool, Tools: []Tool{t}})
			}
		}
		return out
	}
	return nil
}

func parseGrok(rec record) []Message {
	switch rec.Type {
	case "user":
		if rec.Synthetic != "" {
			return nil
		}
		blocks, text := blocksOf(rec.Content)
		for _, b := range blocks {
			text += b.Text + "\n"
		}
		clean, from := cleanUser(text)
		if clean == "" {
			return nil
		}
		id := ""
		if rec.PromptIndex != nil {
			id = "p" + strconv.Itoa(*rec.PromptIndex)
		}
		return []Message{{Kind: KindUser, Text: clean, From: from, ID: id, Shell: shellText(text)}}
	case "assistant":
		var out []Message
		var s string
		if json.Unmarshal(rec.Content, &s) == nil && strings.TrimSpace(s) != "" {
			out = append(out, Message{Kind: KindAssistant, Text: s})
		}
		for _, c := range rec.ToolCalls {
			name, args := c.Name, c.Arguments
			if c.Function != nil {
				name, args = c.Function.Name, c.Function.Arguments
			}
			var str string
			if json.Unmarshal(args, &str) == nil {
				args = json.RawMessage(str)
			}
			out = append(out, Message{Kind: KindTool, Tools: []Tool{toolOf(name, args)}})
		}
		return out
	}
	return nil
}

func metaOf(rec record, m Meta) Meta {
	switch {
	case rec.Type == "custom-title" && rec.CustomTitle != "":
		m.CustomTitle = rec.CustomTitle
	case rec.Type == "agent-name" && rec.AgentName != "":
		m.AgentName = rec.AgentName
	case rec.Type == "permission-mode" && rec.Mode != "":
		m.Mode = rec.Mode
	case rec.Type == "assistant" && rec.Message != nil && rec.Message.Model != "":
		m.Model = rec.Message.Model
		m.ModelSeen++
		if rec.Effort != "" {
			m.Effort = rec.Effort
			m.EffortSeen++
		}
	case rec.Type == "user" && rec.Message != nil && interrupted(rec.Message.Content):
		m.InterruptedAt = rec.Timestamp
	case rec.Type == "assistant" && rec.ModelID != "":
		m.Model = rec.ModelID
		m.ModelSeen++
		if rec.Reasoning != "" {
			m.Effort = rec.Reasoning
			m.EffortSeen++
		}
	}
	return m
}

// interrupted reports whether a user record is Claude Code's note that the
// person stopped the turn with Esc.
func interrupted(content json.RawMessage) bool {
	blocks, text := blocksOf(content)
	for _, b := range blocks {
		if b.Type == "text" {
			text += b.Text
		}
	}
	return strings.HasPrefix(strings.TrimSpace(text), "[Request interrupted by user")
}
