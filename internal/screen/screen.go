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

// AgyFooter holds the mode, canonical model ID, and effort parsed from
// Antigravity CLI's bottom status bar.
type AgyFooter struct {
	Mode   string
	Model  string
	Effort string
}

var (
	agyMultiSpace = regexp.MustCompile(`\s{2,}`)
	agyModelNames = map[string]string{
		"gemini 4 neon":         "gemini-4-neon",
		"gemini 4 carbon":       "gemini-4-carbon",
		"gemini 4 argon":        "gemini-4-argon",
		"gemini 4 hydrogen":     "gemini-4-hydrogen",
		"gemini 3.8 flash":      "gemini-3.8-flash",
		"claude opus 5.5":       "claude-opus-5-5",
		"claude sonnet 5.5":     "claude-sonnet-5-5",
		"gpt-oss 120b":          "gpt-oss-120b",
		"orchestrator (neon)":   "gemini-pro-orchestrator-neon",
		"orchestrator (carbon)": "gemini-pro-orchestrator",
		"orchestrator (argon)":  "gemini-pro-orchestrator-argon",
		"orchestrator":          "gemini-pro-orchestrator",
	}
)

// ParseAgyFooter reads Antigravity CLI's bottom status bar from the last 4 lines.
func ParseAgyFooter(text string) AgyFooter {
	lines := strings.Split(text, "\n")
	if len(lines) > 4 {
		lines = lines[len(lines)-4:]
	}
	const sep = " \u00b7 "
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if !strings.Contains(line, sep) {
			continue
		}
		if f, ok := parseAgyFooterLine(line, sep); ok {
			return f
		}
	}
	return AgyFooter{}
}

func parseAgyFooterLine(line, sep string) (AgyFooter, bool) {
	parts := strings.Split(line, sep)
	head := lastSegment(parts[0])
	if mode := agyModeName(head); mode != "" {
		var modelPart, effortPart string
		if len(parts) > 1 {
			modelPart = parts[1]
		}
		if len(parts) > 2 {
			effortPart = parts[2]
		}
		model, embedded := parseAgyModelLabel(modelPart)
		effort := agyEffortName(effortPart)
		if effort == "" {
			effort = embedded
		}
		return AgyFooter{Mode: mode, Model: model, Effort: effort}, true
	}
	model, embedded := parseAgyModelLabel(head)
	effort := ""
	if len(parts) > 1 {
		effort = agyEffortName(parts[1])
	}
	if effort == "" {
		effort = agyEffortName(parts[len(parts)-1])
	}
	if effort == "" {
		effort = embedded
	}
	lower := strings.ToLower(line)
	hasHint := strings.HasPrefix(lower, "? for shortcuts") || strings.HasPrefix(lower, "esc to cancel")
	if model == "" && effort == "" && !hasHint {
		return AgyFooter{}, false
	}
	return AgyFooter{Mode: "manual", Model: model, Effort: effort}, true
}

func lastSegment(s string) string {
	segs := agyMultiSpace.Split(strings.TrimSpace(s), -1)
	for i := len(segs) - 1; i >= 0; i-- {
		if t := strings.TrimSpace(segs[i]); t != "" {
			return t
		}
	}
	return ""
}

func agyModeName(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "auto":
		return "auto"
	case "plan":
		return "plan"
	case "accept-edits":
		return "acceptEdits"
	}
	return ""
}

func agyEffortName(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "low", "medium", "high", "xhigh", "max":
		return strings.ToLower(strings.TrimSpace(s))
	}
	return ""
}

func parseAgyModelLabel(s string) (model, effort string) {
	norm := strings.ToLower(strings.TrimSpace(s))
	for _, eff := range []string{"low", "medium", "high", "xhigh", "max"} {
		suffix := " (" + eff + ")"
		if strings.HasSuffix(norm, suffix) {
			norm = strings.TrimSpace(strings.TrimSuffix(norm, suffix))
			effort = eff
			break
		}
	}
	return agyModelNames[norm], effort
}

// agyFooterMode reads Antigravity CLI's bottom status bar mode via ParseAgyFooter.
func agyFooterMode(lines []string) string {
	return ParseAgyFooter(strings.Join(lines, "\n")).Mode
}

// TrustPrompt represents Claude Code's workspace folder trust confirmation
// shown before SessionStart hooks run in a newly opened directory.
type TrustPrompt struct {
	Folder      string
	TrustIdx    int
	SelectedIdx int
}

// ConfirmKeys returns the terminal keystrokes required to choose "Yes, I trust
// this folder" and press Enter from the current cursor position.
func (tp *TrustPrompt) ConfirmKeys() []string {
	if tp == nil {
		return nil
	}
	var keys []string
	diff := tp.TrustIdx - tp.SelectedIdx
	for i := 0; i < diff; i++ {
		keys = append(keys, "\x1b[B")
	}
	for i := 0; i < -diff; i++ {
		keys = append(keys, "\x1b[A")
	}
	return append(keys, "\r")
}

// ParseTrustPrompt detects Claude Code's folder trust gate on screen, returning
// nil unless both the trust heading and a cursor-marked option list are present.
func ParseTrustPrompt(text string) *TrustPrompt {
	lower := strings.ToLower(text)
	if !strings.Contains(lower, "yes, i trust this folder") {
		return nil
	}
	if !strings.Contains(lower, "quick safety check") &&
		!strings.Contains(lower, "accessing workspace") &&
		!strings.Contains(lower, "do you trust the files in this folder") {
		return nil
	}
	lines := strings.Split(text, "\n")
	folder := extractTrustFolder(lines)
	trustIdx, exitIdx, selIdx := -1, -1, -1
	optCount := 0
	for _, raw := range lines {
		l := strings.ToLower(strings.TrimSpace(raw))
		if l == "" {
			continue
		}
		isTrust := strings.Contains(l, "yes, i trust this folder")
		isExit := strings.Contains(l, "no, exit")
		if !isTrust && !isExit {
			continue
		}
		if selected.MatchString(raw) {
			selIdx = optCount
		}
		if isTrust {
			trustIdx = optCount
		} else {
			exitIdx = optCount
		}
		optCount++
	}
	if trustIdx < 0 || exitIdx < 0 || selIdx < 0 {
		return nil
	}
	return &TrustPrompt{Folder: folder, TrustIdx: trustIdx, SelectedIdx: selIdx}
}

func extractTrustFolder(lines []string) string {
	seenHeader := false
	for _, raw := range lines {
		t := strings.TrimSpace(raw)
		if t == "" {
			continue
		}
		if strings.EqualFold(t, "accessing workspace:") {
			seenHeader = true
			continue
		}
		if seenHeader {
			if strings.HasPrefix(t, "/") || strings.HasPrefix(t, "~") {
				return t
			}
			return ""
		}
	}
	return ""
}
