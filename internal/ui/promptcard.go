package ui

import (
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"

	"agentdesk/internal/agents"
	"agentdesk/internal/screen"
)

// The prompt card is plain rows, no box or bar: the question in bold, then
// each option as a dim number badge and its label, with a description only
// when it adds something. Answering stays behind tab (see promptKey).

const (
	optionIndent    = 6 // pointer (2), badge (3), space (1)
	maxOptionLines  = 2 // per label, and per description
	promptLookback  = 40
	freeTextOption  = "type something"
	redundantVerbs  = "pick choose select use"
	descriptionGap  = "  "
	narrowCardWidth = 60
)

// optRow says which option a card line belongs to, for clicks.
type optRow struct{ line, n int }

// promptCard draws the waiting prompt w cells wide.
func (m *Model) promptCard(p *Pane, a *agents.Agent, w int) (string, []optRow) {
	t := m.theme
	on := t.on(t.Raised)
	q := p.prompt.Question
	if q == "" {
		who := "Claude"
		if a.Agent == "grok" {
			who = "Grok"
		} else if a.Agent == "agy" {
			who = "Antigravity"
		}
		q = who + " is waiting for your answer"
	}
	// The question wraps (up to a few lines) so it stays readable on a phone.
	var lines []string
	qLines := wrapLines(q, w)
	if len(qLines) > maxQuestionLines {
		qLines = append(qLines[:maxQuestionLines-1], truncate(strings.Join(qLines[maxQuestionLines-1:], " "), w))
	}
	for _, l := range qLines {
		lines = append(lines, fill(t.Raised, w, on.Foreground(t.Fg).Bold(true).Render(l)))
	}
	lines = append(lines, fill(t.Raised, w))
	var rows []optRow
	for i, o := range p.prompt.Options {
		for _, l := range m.optionLines(p, o, p.answering && i == p.optionIdx, w) {
			rows = append(rows, optRow{len(lines), o.N})
			lines = append(lines, l)
		}
	}
	lines = append(lines, fill(t.Raised, w), m.promptHint(p, w))
	return strings.Join(lines, "\n"), rows
}

// optionLines draws one option: "› 1  Label  description", wrapped under
// the label. The pointer shows only while the keys are on the card.
func (m *Model) optionLines(p *Pane, o screen.Option, chosen bool, w int) []string {
	t := m.theme
	row := t.on(t.Raised)
	label, desc := optionParts(p.screenText, o)
	label, desc = printable(label), printable(desc)
	labelStyle := row.Foreground(t.Fg)
	if strings.HasPrefix(strings.ToLower(label), freeTextOption) {
		labelStyle = row.Foreground(t.Faint)
	}
	if chosen {
		labelStyle = t.mark(labelStyle.Foreground(t.Fg))
	}
	pointer, badge := row.Render("  "), row.Foreground(t.Faint)
	if chosen {
		pointer, badge = row.Foreground(t.Needs).Render("› "), badge.Foreground(t.Fg).Bold(true)
	}
	avail := max(8, w-optionIndent)
	texts := capLines(wrapLines(label, avail), avail)
	var styled []string
	for _, l := range texts {
		styled = append(styled, labelStyle.Render(l))
	}
	if desc != "" {
		last := len(texts) - 1
		if lipgloss.Width(texts[last])+len(descriptionGap)+lipgloss.Width(desc) <= avail {
			styled[last] += row.Render(descriptionGap) + row.Foreground(t.Faint).Render(desc)
		} else {
			for _, l := range capLines(wrapLines(desc, avail), avail) {
				styled = append(styled, row.Foreground(t.Faint).Render(l))
			}
		}
	}
	out := make([]string, len(styled))
	for i, s := range styled {
		lead := row.Render(strings.Repeat(" ", optionIndent))
		if i == 0 {
			lead = pointer + badge.Render(" "+strconv.Itoa(o.N)+" ") + row.Render(" ")
		}
		out[i] = fill(t.Raised, w, lead, s)
	}
	return out
}

// promptHint is the last line: how to answer, by mode and width.
func (m *Model) promptHint(p *Pane, w int) string {
	t := m.theme
	hint, color := "tab to answer, or click an option   ctrl+g shows the terminal", t.Faint
	switch {
	case p.answering && w < narrowCardWidth:
		hint, color = "1-9 or ↑↓ enter answers   esc back", t.Fg
	case p.answering:
		hint, color = "1-9, or ↑↓ and enter answers   esc back to your message", t.Fg
	case w < narrowCardWidth:
		hint = "tab to answer, or tap an option"
	}
	return fill(t.Raised, w, t.on(t.Raised).Foreground(color).Render(truncate(hint, w)))
}

// capLines keeps at most maxOptionLines lines, ending the last with … when
// it cuts.
func capLines(lines []string, w int) []string {
	if len(lines) <= maxOptionLines {
		return lines
	}
	rest := strings.Join(lines[maxOptionLines-1:], " ")
	return append(lines[:maxOptionLines-1:maxOptionLines-1], truncate(rest, w))
}

// optionParts splits an option into its label and description. Claude Code
// puts the description on the lines under the label, and the parsed option
// joins them, so the label is the option's first screen line. A description
// that only repeats the label ("Red", "Pick Red.") is dropped.
func optionParts(screenText string, o screen.Option) (label, desc string) {
	lines := strings.Split(screenText, "\n")
	prefix := strconv.Itoa(o.N) + ". "
	for i := len(lines) - 1; i >= 0 && i >= len(lines)-promptLookback; i-- {
		l := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(lines[i]), "❯>›"))
		if !strings.HasPrefix(l, prefix) {
			continue
		}
		head := strings.TrimSpace(l[len(prefix):])
		if head != "" && strings.HasPrefix(o.Label, head) {
			label, desc = head, strings.TrimSpace(o.Label[len(head):])
			break
		}
	}
	if label == "" {
		return o.Label, ""
	}
	if essence(desc) == essence(label) {
		desc = ""
	}
	return label, desc
}

// essence is text without case, edge punctuation, or a leading "pick" style
// verb, to spot a description that repeats its label.
func essence(s string) string {
	s = strings.ToLower(strings.Trim(strings.TrimSpace(s), ".,!:;"))
	for _, v := range strings.Fields(redundantVerbs) {
		s = strings.TrimPrefix(s, v+" ")
	}
	return strings.TrimSpace(s)
}
