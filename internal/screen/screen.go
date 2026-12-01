// Package screen reads a waiting prompt (a permission request or a question)
// and the permission mode off an agent's screen text.
package screen

import (
	"regexp"
	"strconv"
	"strings"
)

const lookback = 40

var (
	option       = regexp.MustCompile(`^\s*(?:[❯>›]\s*)?([1-9])\.\s+(.*\S)\s*$`)
	selected     = regexp.MustCompile(`^\s*[❯>›]`)
	continuation = regexp.MustCompile(`^\s{4,}(\S.*)$`)
	rule         = regexp.MustCompile(`^[╌─\-\s]+$`)
)

type Option struct {
	N        int
	Label    string
	Selected bool
}

type Prompt struct {
	Question string
	Options  []Option
}

func optionStart(lines []string) int {
	for i := len(lines) - 1; i >= 0; i-- {
		if m := option.FindStringSubmatch(lines[i]); m != nil && m[1] == "1" {
			return i
		}
	}
	return -1
}

// ParsePrompt returns the numbered prompt at the bottom of the screen, or nil.
func ParsePrompt(text string) *Prompt {
	lines := strings.Split(text, "\n")
	if len(lines) > lookback {
		lines = lines[len(lines)-lookback:]
	}
	start := optionStart(lines)
	if start < 0 {
		return nil
	}
	var opts []Option
	for _, l := range lines[start:] {
		if m := option.FindStringSubmatch(l); m != nil {
			n, _ := strconv.Atoi(m[1])
			if n == len(opts)+1 {
				opts = append(opts, Option{N: n, Label: m[2], Selected: selected.MatchString(l)})
				continue
			}
		}
		if c := continuation.FindStringSubmatch(l); c != nil && len(opts) > 0 {
			opts[len(opts)-1].Label += " " + c[1]
			continue
		}
		if strings.TrimSpace(l) != "" {
			break
		}
	}
	// A real prompt marks its current choice (❯); a numbered list in a reply
	// does not, and must never capture keys.
	marked := false
	for _, o := range opts {
		marked = marked || o.Selected
	}
	if len(opts) < 2 || !marked {
		return nil
	}
	question := ""
	for i := start - 1; i >= 0 && i >= start-6; i-- {
		l := strings.TrimSpace(lines[i])
		if l != "" && !rule.MatchString(l) {
			question = l
			break
		}
	}
	return &Prompt{Question: question, Options: opts}
}

// FooterMode is the permission mode an agent's footer names (Claude Code or
// Antigravity CLI).
func FooterMode(text string) string {
	lines := strings.Split(text, "\n")
	if len(lines) > 4 {
		lines = lines[len(lines)-4:]
	}
	tail := strings.ToLower(strings.Join(lines, " "))
	for _, m := range [][2]string{
		{"accept edits on", "acceptEdits"}, {"plan mode on", "plan"}, {"auto mode on", "auto"},
		{"bypass permissions on", "bypassPermissions"}, {"manual mode on", "manual"},
	} {
		if strings.Contains(tail, m[0]) {
			return m[1]
		}
	}
	return agyFooterMode(lines)
}

// agyFooterMode reads Antigravity CLI's bottom status bar, e.g.:
// "auto <sep> Gemini 4 Neon <sep> xhigh" or "Gemini 4 Neon <sep> xhigh" (manual/default).
func agyFooterMode(lines []string) string {
	const sep = " \u00b7 "
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if !strings.Contains(line, sep) {
			continue
		}
		parts := strings.Split(line, sep)
		leftFields := strings.Fields(strings.ToLower(parts[0]))
		if len(leftFields) > 0 {
			switch leftFields[len(leftFields)-1] {
			case "auto":
				return "auto"
			case "plan":
				return "plan"
			case "accept-edits":
				return "acceptEdits"
			}
		}
		last := strings.ToLower(strings.TrimSpace(parts[len(parts)-1]))
		switch last {
		case "low", "medium", "high", "xhigh", "max":
			return "manual"
		}
		lower := strings.ToLower(line)
		if strings.HasPrefix(lower, "? for shortcuts") || strings.HasPrefix(lower, "esc to cancel") {
			return "manual"
		}
	}
	return ""
}
