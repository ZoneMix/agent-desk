package screen

import (
	"regexp"
	"strconv"
	"strings"
)

// Claude Code's /model picker: a list of models (one of them under a "More
// models" row that expands), the effort for the highlighted model, and a
// footer that offers "s to use this session only". Agent Desk drives it
// with arrow keys and s, so a choice never becomes the person's default.

const (
	pickerTitle  = "Select model"
	sessionOnly  = "s to use this session only"
	enterSaves   = "Enter to save"
	enterExpands = "Enter to expand"
	switchTitle  = "Switch model?"
	moreModels   = "More models"
)

var (
	pickerRow  = regexp.MustCompile(`^\s*(❯)?\s*(\d+)\.\s+(.*\S)\s*$`)
	moreRow    = regexp.MustCompile(`^\s*(❯)?\s*([▸▾])\s+More models\s*$`)
	effortLine = regexp.MustCompile(`([A-Za-z]+) effort(?: \(default\))?\s+←/→ to adjust`)
	columnGap  = regexp.MustCompile(`\s{2,}`)
	switchYes  = regexp.MustCompile(`^\s*❯\s*1\.\s+Yes, switch`)
	resultLine = regexp.MustCompile(`⎿\s+((?:Set model to|Kept model as|Set effort level to) .*\S)\s*$`)
)

// PickerRow is one model in the picker.
type PickerRow struct {
	Number  int
	Label   string // "Sonnet 5.5": the check mark and description dropped
	Current bool   // marked ✔, the session's model
}

// ModelPicker is the open picker as the screen shows it.
type ModelPicker struct {
	Rows        []PickerRow // the numbered rows on screen, top to bottom
	Cursor      int         // index into Rows of the highlighted row, or -1
	OnMore      bool        // the highlight is on the "More models" row
	MoreOpen    bool        // that row is expanded
	Effort      string      // low, medium, high, xhigh or max; "" when none is shown
	SessionOnly bool        // the footer offers s for this session only
	Expandable  bool        // the footer offers Enter to expand, and not to save
}

// CursorRow is the highlighted model, if the highlight is on one.
func (p *ModelPicker) CursorRow() (PickerRow, bool) {
	if p.Cursor < 0 || p.Cursor >= len(p.Rows) {
		return PickerRow{}, false
	}
	return p.Rows[p.Cursor], true
}

// screenLines splits a capture into lines. Claude Code pads some lines with
// no-break spaces (after ⎿), which read as plain spaces here.
func screenLines(text string) []string {
	return strings.Split(strings.TrimRight(strings.ReplaceAll(text, "\u00a0", " "), "\n"), "\n")
}

// lastIndex is the index of the last line containing s, or -1.
func lastIndex(lines []string, s string) int {
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.Contains(lines[i], s) {
			return i
		}
	}
	return -1
}

// ParseModelPicker returns the picker open at the bottom of the screen, or
// nil. Only the last "Select model" counts, and its footer must follow it, so
// text in the conversation above never reads as an open picker.
func ParseModelPicker(text string) *ModelPicker {
	lines := screenLines(text)
	start := lastIndex(lines, pickerTitle)
	if start < 0 {
		return nil
	}
	footer := -1
	for i := start + 1; i < len(lines); i++ {
		if strings.Contains(lines[i], "Esc to cancel") {
			footer = i
		}
	}
	if footer < 0 {
		return nil
	}
	p := &ModelPicker{Cursor: -1}
	for _, l := range lines[start+1 : footer] {
		p.readLine(l)
	}
	foot := lines[footer]
	p.SessionOnly = strings.Contains(foot, sessionOnly)
	p.Expandable = strings.Contains(foot, enterExpands) && !strings.Contains(foot, enterSaves)
	return p
}

func (p *ModelPicker) readLine(l string) {
	if m := moreRow.FindStringSubmatch(l); m != nil {
		p.OnMore = p.OnMore || m[1] != ""
		p.MoreOpen = m[2] == "▾"
		return
	}
	if m := effortLine.FindStringSubmatch(l); m != nil {
		p.Effort = strings.ToLower(m[1])
		return
	}
	m := pickerRow.FindStringSubmatch(l)
	if m == nil {
		return
	}
	n, err := strconv.Atoi(m[2])
	if err != nil {
		return // the regexp matched digits; too many of them is not a row
	}
	label := columnGap.Split(m[3], 2)[0]
	current := strings.Contains(label, "✔")
	label = strings.TrimSpace(strings.ReplaceAll(label, "✔", ""))
	if m[1] != "" {
		p.Cursor = len(p.Rows)
	}
	p.Rows = append(p.Rows, PickerRow{Number: n, Label: label, Current: current})
}

// SwitchConfirm reports whether Claude Code is asking "Switch model?" (the
// conversation is cached for the old model) with "Yes, switch" highlighted.
func SwitchConfirm(text string) bool {
	lines := screenLines(text)
	start := lastIndex(lines, switchTitle)
	if start < 0 || start < lastIndex(lines, pickerTitle) {
		return false
	}
	for _, l := range lines[start+1:] {
		if switchYes.MatchString(l) {
			return true
		}
	}
	return false
}

// ModelResults lists what Claude Code said after each model or effort
// change on screen ("Set model to Sonnet 5.5 for this session only"),
// oldest first.
func ModelResults(text string) []string {
	var out []string
	for _, l := range screenLines(text) {
		if m := resultLine.FindStringSubmatch(l); m != nil {
			out = append(out, m[1])
		}
	}
	return out
}
