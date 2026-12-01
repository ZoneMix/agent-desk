package ui

import (
	"image/color"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"agentdesk/internal/agents"
)

const (
	chipGap          = "  "
	maxQuestionLines = 3
)

// chip is one clickable control: a label, its color, and what clicking it
// opens.
type chip struct {
	label, kind string
	color       color.Color
}

// chips are the model and effort (white) and the permission mode, in the
// color Claude Code gives that mode. compact uses short labels for narrow
// screens ("Opus", "Edits").
func (m *Model) chips(p *Pane, compact bool) []chip {
	t := m.theme
	mode := p.modeNow
	if mode == "" {
		mode = p.meta.Mode
	}
	if mode == "default" {
		mode = "manual"
	}
	model, modeLabel := orDash(modelName(p.meta.Model), "Model"), orDash(modeName(mode), "Mode")
	if compact {
		model = strings.Fields(model + " ")[0]
		if mode == "acceptEdits" {
			modeLabel = "Edits"
		}
	}
	return []chip{
		{model, "model", t.P.Text},
		{orDash(p.meta.Effort, "Effort"), "effort", t.P.Text},
		{modeLabel, "mode", t.modeColor(mode)},
	}
}

// headerNarrow is one line for phones: a back arrow, the title, the status
// and model, then a rule.
func (m *Model) headerNarrow(p *Pane, a *agents.Agent, w int) (string, []paneHit) {
	t := m.theme
	title, listed := m.paneTitle(p)
	right := ""
	if a != nil {
		right = m.pill(m.shownState(*a))
		// Extras go in while the title keeps room: helpers, then context.
		for _, x := range []string{m.helpersLabel(p.target.Key()), m.contextText(a, true)} {
			if x != "" && w-lipgloss.Width(right)-len(x)-2 >= minNarrowTitle {
				right += "  " + t.fg(t.P.Inactive).Render(x)
			}
		}
	}
	back := t.fg(t.P.Inactive).Render("‹ ")
	room := w - lipgloss.Width(right) - 6
	name := t.fg(t.P.Text).Bold(true).Render(truncate(title, max(4, room)))
	var hits []paneHit // the back arrow is handled in onClick
	if listed {
		// A listed chat's title (with ⌄) opens its menu.
		name += t.fg(t.P.Inactive).Render(" ⌄")
		hits = append(hits, paneHit{kind: "title", x0: 2, x1: 2 + lipgloss.Width(name), y: 0})
	}
	gap := strings.Repeat(" ", max(1, w-2-lipgloss.Width(name)-lipgloss.Width(right)))
	line := fill(nil, w, back, name, gap, right)
	return line + "\n" + t.fg(t.Border).Render(strings.Repeat("─", w)), hits
}

// chipRow draws chips from x=0 and records where each one sits on row y.
func (m *Model) chipRow(chips []chip, bg color.Color, y int) (string, []paneHit) {
	t := m.theme
	var parts []string
	var hits []paneHit
	x := 0
	for i, c := range chips {
		if i > 0 {
			parts = append(parts, t.on(bg).Render(chipGap))
			x += len(chipGap)
		}
		s := t.chip(c.label, c.color)
		if c.kind != "slash" {
			s += t.fg(t.P.Inactive).Render(" ⌄")
		}
		w := lipgloss.Width(s)
		parts = append(parts, s)
		hits = append(hits, paneHit{kind: c.kind, x0: x, x1: x + w, y: y})
		x += w
	}
	return strings.Join(parts, ""), hits
}

// pill is the status in its Claude Code color; Working shows the orange
// spinner glyph.
func (m *Model) pill(state string) string {
	t := m.theme
	glyph := "●"
	if state == "working" {
		glyph = m.spinFrame()
	}
	return t.fg(t.stateColor(state)).Bold(true).Render(glyph + " " + stateLabel[state])
}

func (m *Model) spinFrame() string {
	frames := []rune(spinnerFrames)
	return string(frames[m.spin%len(frames)])
}

// header is a filled bar: the title and status pill, then the model,
// effort and mode chips, then a thin rule.
func (m *Model) header(p *Pane, a *agents.Agent, w int, focused bool) (string, []paneHit) {
	t := m.theme
	on := t.on(t.Surface)
	title, listed := m.paneTitle(p)
	pill := ""
	if a != nil {
		pill = m.pill(m.shownState(*a))
		if hl := m.helpersLabel(p.target.Key()); hl != "" {
			pill = on.Foreground(t.P.Inactive).Render("↳ "+hl) + on.Render("   ") + pill
		}
	}
	room := w - lipgloss.Width(pill) - 4
	if listed {
		room -= 2
	}
	name := on.Foreground(t.P.Text).Bold(true).Render(" " + truncate(title, room))
	if !focused {
		name = on.Foreground(t.P.Inactive).Render(" " + truncate(title, room))
	}
	var hits []paneHit
	if listed {
		// A listed chat's title (with ⌄) opens its menu.
		name += on.Foreground(t.P.Inactive).Render(" ⌄")
		hits = append(hits, paneHit{kind: "title", x0: 0, x1: lipgloss.Width(name), y: 0})
	}
	gap := on.Render(strings.Repeat(" ", max(1, w-lipgloss.Width(name)-lipgloss.Width(pill)-1)))
	top := fill(t.Surface, w, name, gap, pill, on.Render(" "))
	sub := fill(t.Surface, w, on.Foreground(t.Faint).Render(" Pick a chat on the left. Its . menu opens one beside this."))
	switch {
	case a != nil:
		row, h := m.chipRow(m.chips(p, w < 70), t.Surface, 1)
		for i := range h {
			h[i].x0, h[i].x1 = h[i].x0+1, h[i].x1+1
		}
		hits = append(hits, h...)
		extra := a.Project
		ctx := m.contextText(a, false)
		rest := w - lipgloss.Width(row) - 5
		if ctx != "" {
			rest -= lipgloss.Width(ctx) + 3
		}
		sub = fill(t.Surface, w, on.Render(" "), row, on.Foreground(t.Faint).Render("   "+truncate(extra, max(1, rest))), on.Render("   "), ctx)
	case p.target != nil && p.target.Kind == "desktop":
		sub = fill(t.Surface, w, on.Foreground(t.Faint).Render(" Claude Desktop, read-only"))
	case p.target != nil && p.target.Kind == helperKind:
		sub = fill(t.Surface, w, on.Foreground(t.Faint).Render(" "+truncate(m.helperSubtitle(p), w-2)))
	}
	return top + "\n" + sub + "\n" + t.fg(t.Border).Render(strings.Repeat("─", w)), hits
}

func orDash(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

// under is what sits below the conversation, with clickable spots (y
// relative to its first line) and where the message box's text starts.
type under struct {
	view    string
	height  int
	hits    []paneHit
	textTop int
}

func (u *under) add(block string) int {
	if u.view != "" {
		u.view += "\n"
	}
	top := u.height
	u.view += block
	u.height = lipgloss.Height(u.view)
	return top
}

func (m *Model) below(p *Pane, a *agents.Agent, w int, focused bool) under {
	t := m.theme
	u := under{}
	switch {
	case a != nil && p.prompt != nil:
		card, rows := m.promptCard(p, a, w)
		top := u.add(card)
		for _, r := range rows {
			u.hits = append(u.hits, paneHit{kind: "option", n: r.n, x0: 0, x1: w, y: top + r.line})
		}
	case a != nil && a.State == "working":
		// Claude Code's spinner: an orange glyph and shimmer-colored text.
		u.add(t.fg(t.P.Claude).Render(m.spinFrame()) + " " + t.fg(t.P.Shimmer).Render("Working…") + t.fg(t.P.Inactive).Render("  (esc to interrupt)"))
	}
	if waiting := m.waitingTexts(p); len(waiting) > 0 {
		u.add(t.fg(t.P.Warning).Render("Queued "+itoa(len(waiting))) + " " + t.fg(t.P.Text).Render(truncate(waiting[0], w-34)) + t.fg(t.P.Inactive).Render("   ctrl+u clears"))
	}
	if p.target != nil && p.target.Kind == "desktop" {
		u.add(t.fg(t.Muted).Render(truncate("Lives in Claude Desktop. ctrl+r continues it in Rex as a copy.", w)))
		return u
	}
	if a == nil {
		return u
	}
	box, textTop, hits := m.composer(p, a, w, focused)
	top := u.add(box)
	u.textTop = top + textTop
	for _, h := range hits {
		h.y += top
		u.hits = append(u.hits, h)
	}
	return u
}

// composer is a filled, rounded box: the text, then a row of chips (skills,
// model, effort, mode) and how to send, like the chat apps.
func (m *Model) composer(p *Pane, a *agents.Agent, w int, focused bool) (string, int, []paneHit) {
	t := m.theme
	inner := w - 4
	on := t.on(t.Surface)
	p.input.Placeholder = placeholderFor(a)
	text := p.input.View()
	// The full row when it fits; short labels ("+", "Opus", "Edits") when not.
	plus := chip{"+ Skills", "slash", t.P.Inactive}
	row, hits := m.chipRow(append([]chip{plus}, m.chips(p, false)...), t.Surface, 0)
	if lipgloss.Width(row) > inner {
		plus.label = "+"
		row, hits = m.chipRow(append([]chip{plus}, m.chips(p, true)...), t.Surface, 0)
	}
	send := "enter send"
	if !a.Sendable() {
		send = "enter queues"
	}
	gap := inner - lipgloss.Width(row) - lipgloss.Width(send)
	if gap < 1 {
		send, gap = "", max(0, inner-lipgloss.Width(row))
	}
	bar := fill(t.Surface, inner, row, on.Render(strings.Repeat(" ", gap)), on.Foreground(t.Faint).Render(send))
	// Claude Code's prompt box border is the rule color; focus shows as the
	// cursor and the bold title.
	box := t.box(t.P.Rule, t.Surface).Width(w).Render(text + "\n" + fill(t.Surface, inner) + "\n" + bar)
	barY := 1 + p.input.Height() + 1
	for i := range hits {
		hits[i].x0, hits[i].x1, hits[i].y = hits[i].x0+2, hits[i].x1+2, barY
	}
	if send != "" {
		x := 2 + lipgloss.Width(row) + gap
		hits = append(hits, paneHit{kind: "send", x0: x, x1: x + lipgloss.Width(send), y: barY})
	}
	return box, 1, hits
}

func placeholderFor(a *agents.Agent) string {
	switch {
	case !a.InPane:
		return "This agent is not at its prompt right now"
	case a.State == "working":
		return printable(a.Project) + " is working. Enter queues your message"
	case a.State == "blocked":
		return "Answer the prompt above, or type to queue"
	case a.FrontDesk:
		return "Ask the Front Desk"
	}
	return "Message"
}

// pane draws pane i at width w and height h. The cursor and the pane's
// click targets are relative to its left edge and the screen's top.
func (m *Model) pane(i int, p *Pane, w, h int) (string, *tea.Cursor) {
	a := p.agent(m.agents)
	focused := !m.focusList && i == m.active
	head, headHits := m.header(p, a, w, focused)
	if m.narrow() && p.target != nil {
		head, headHits = m.headerNarrow(p, a, w)
	}
	p.headH = lipgloss.Height(head)
	cw := min(w, chatMaxWidth)
	margin := (w - cw) / 2
	u := m.below(p, a, cw, focused)
	p.layout(u.height)
	p.refresh(m.r, m.showTools)
	body := p.vp.View()
	if p.target == nil {
		body = lipgloss.Place(w, p.vp.Height(), lipgloss.Center, lipgloss.Center,
			m.theme.fg(m.theme.Faint).Render("Pick a chat on the left, or press ctrl+n to start one."))
	}
	parts := []string{head, body}
	if u.view != "" {
		parts = append(parts, lipgloss.NewStyle().PaddingLeft(margin).Render(u.view))
	}
	view := lipgloss.NewStyle().Width(w).Height(h).MaxHeight(h).Render(strings.Join(parts, "\n"))
	top := h - u.height
	p.hits = headHits
	for _, x := range u.hits {
		x.y += top
		x.x0, x.x1 = x.x0+margin, x.x1+margin
		p.hits = append(p.hits, x)
	}
	var cursor *tea.Cursor
	if focused && a != nil && m.menu == nil && !m.help {
		if c := p.input.Cursor(); c != nil {
			c.X += 2 + margin
			c.Y += top + u.textTop
			cursor = c
		}
	}
	return view, cursor
}
