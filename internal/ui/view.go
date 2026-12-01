package ui

import (
	"image/color"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

const (
	sidebarMin       = 28
	sidebarMax       = 40
	sidebarMediumMin = 22
	sidebarMediumMax = 28
	narrowCols       = 90  // below this, one column at a time (phones)
	wideCols         = 120 // below this, a narrower sidebar
	menuWidth        = 64
	minTitleCols     = 22 // a sidebar title gets at least this much room
)

// geo is the screen layout: the sidebar width (0 in the narrow layout) and
// each pane's left edge and width. single means one column at a time.
type geo struct {
	side   int
	x, w   []int
	single bool
}

// narrow is the phone layout: the list or one chat, full width.
func (m *Model) narrow() bool { return m.w < narrowCols }

// showingList is true when the narrow layout shows the list, not a chat.
func (m *Model) showingList() bool {
	return m.focusList || m.panes[m.active].target == nil
}

func (m *Model) geometry() geo {
	g := geo{}
	n := len(m.panes)
	if m.narrow() {
		g.single = true
		for i := 0; i < n; i++ {
			g.x, g.w = append(g.x, 1), append(g.w, max(10, m.w-2))
		}
		return g
	}
	if m.w >= wideCols {
		g.side = max(sidebarMin, min(sidebarMax, m.w*22/100))
	} else {
		g.side = max(sidebarMediumMin, min(sidebarMediumMax, m.w*22/100))
	}
	start := 0
	if g.side > 0 {
		start = g.side + 1
	}
	each := (m.w - start - (n - 1)) / n
	for i := 0; i < n; i++ {
		g.x = append(g.x, start+i*(each+1)+1)
		g.w = append(g.w, each-2)
	}
	return g
}

func (m *Model) relayout() {
	g := m.geometry()
	for i, p := range m.panes {
		p.resize(g.w[i], m.h-1)
	}
}

func (m *Model) View() tea.View {
	v := tea.NewView("")
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.WindowTitle = "Agent Desk"
	if m.w == 0 {
		return v
	}
	g := m.geometry()
	m.renameInRow = false
	body, cursor := m.columns(g)
	if m.rename != nil {
		cursor = nil // the rename editor draws its own cursor
	}
	base := body + "\n" + m.status()
	if box := m.overlay(g); box != "" {
		w := lipgloss.Width(box)
		x := max(0, g.x[m.active]+(g.w[m.active]-w)/2)
		y := max(1, m.h-lipgloss.Height(box)-8)
		if m.help {
			x, y = max(0, (m.w-w)/2), max(1, (m.h-lipgloss.Height(box))/2)
		}
		base = lipgloss.NewCompositor(lipgloss.NewLayer(base), lipgloss.NewLayer(box).X(x).Y(y).Z(1)).Render()
		cursor = nil
	}
	v.SetContent(base)
	v.Cursor = cursor
	return v
}

// columns draws the sidebar and panes side by side, or, in the narrow
// layout, just the list or just the active chat.
func (m *Model) columns(g geo) (string, *tea.Cursor) {
	h := m.h - 1
	if g.single {
		if m.showingList() {
			return m.sidebar(m.w, h), nil
		}
		view, c := m.pane(m.active, m.panes[m.active], g.w[m.active], h)
		if c != nil {
			c.X += g.x[m.active]
		}
		return " " + strings.ReplaceAll(view, "\n", " \n ") + " ", c
	}
	cols := []string{m.sidebar(g.side, h), m.rule(h)}
	var cursor *tea.Cursor
	for i, p := range m.panes {
		view, c := m.pane(i, p, g.w[i], h)
		cols = append(cols, " "+strings.ReplaceAll(view, "\n", " \n ")+" ")
		if c != nil {
			c.X += g.x[i]
			cursor = c
		}
		if i < len(m.panes)-1 {
			cols = append(cols, m.rule(h))
		}
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, cols...), cursor
}

func (m *Model) overlay(g geo) string {
	switch {
	case m.help:
		return m.helpView(min(62, m.w-2))
	case m.menu != nil:
		return m.menu.view(m.theme, min(menuWidth, max(32, g.w[m.active]), m.w-2))
	}
	return ""
}

func (m *Model) rule(h int) string {
	return m.theme.fg(m.theme.Border).Render(strings.TrimSuffix(strings.Repeat("│\n", h), "\n"))
}

func (m *Model) status() string {
	t := m.theme
	switch {
	case m.confirm != nil:
		return t.fg(t.Needs).Render(truncate(" "+m.confirm.text, m.w))
	case m.notice != "" && time.Since(m.noticeAt) < noticeFor:
		return t.fg(t.Needs).Render(truncate(" "+m.notice, m.w))
	case m.agentsErr != "":
		return t.fg(t.Error).Render(truncate(" Could not list agents: "+m.agentsErr, m.w))
	}
	keys := [][2]string{{"enter", "send"}, {"/", "skills"}, {"ctrl+l", "model"}, {"esc", "stop"}, {"?", "all keys"}}
	switch {
	case m.rename != nil && !m.renameInRow:
		return m.renameStatus()
	case m.rename != nil:
		keys = renameHints
	case !m.focusList && m.panes[m.active].target != nil && m.panes[m.active].target.Kind == helperKind:
		keys = [][2]string{{"esc", "back to the chat"}, {"pgup pgdn", "scroll"}, {"?", "keys"}}
	case isGroupKey(m.selected) && (m.focusList || m.narrow() && m.showingList()):
		keys = m.headerHints()
	case m.narrow() && m.showingList():
		keys = [][2]string{{"↑↓", "move"}, {"enter", "open"}, {".", "more"}, {"?", "keys"}}
	case !m.focusList && m.panes[m.active].answering:
		keys = [][2]string{{"1-9", "answer"}, {"↑↓ enter", "pick"}, {"esc", "back"}}
	case !m.focusList && m.panes[m.active].prompt != nil:
		keys = [][2]string{{"tab", "answer the prompt"}, {"enter", "queue"}, {"?", "keys"}}
	case m.narrow():
		esc := "back" // Esc stops a working agent first (keys.go), so say so
		if a := m.panes[m.active].agent(m.agents); a != nil && a.State == "working" {
			esc = "stop"
		}
		keys = [][2]string{{"enter", "send"}, {"/", "skills"}, {"esc", esc}, {"?", "keys"}}
	case m.focusList:
		keys = [][2]string{{"↑↓", "move"}, {"enter", "open"}, {".", "more"}, {"ctrl+k", "go to"}, {"?", "all keys"}}
	}
	gap := "    "
	if m.narrow() {
		gap = "  "
	}
	var parts []string
	for _, k := range keys {
		parts = append(parts, t.fg(t.P.Text).Render(k[0])+" "+t.fg(t.P.Inactive).Render(k[1]))
	}
	return ansi.Truncate(" "+strings.Join(parts, gap), m.w, "…")
}

// fill renders one row of width w from styled segments, on background bg;
// with bg nil the row is padded with plain spaces on the default background.
func fill(bg color.Color, w int, segs ...string) string {
	s := lipgloss.NewStyle().Width(w).MaxWidth(w)
	if bg != nil {
		s = s.Background(bg)
	}
	// Cut, never wrap: a row is exactly one line.
	return s.Render(ansi.Truncate(strings.Join(segs, ""), w, "…"))
}

func (m *Model) sidebar(w, h int) string {
	t := m.theme
	on := t.on(t.Surface)
	count := ""
	if n := len(m.items()); n > 0 {
		count = on.Foreground(t.Faint).Render("  " + itoa(n))
	}
	lines := []string{fill(t.Surface, w), fill(t.Surface, w, on.Foreground(t.P.Text).Bold(true).Render("  Sessions"), count)}
	m.hits = nil
	for _, g := range m.groups {
		lines = append(lines, fill(t.Surface, w), m.sectionHeader(g, w))
		m.hits = append(m.hits, hit{y: len(lines) - 1, key: groupKey(g.Label)})
		for _, it := range m.shown(g) {
			lines = append(lines, m.sidebarRow(it, w))
			m.hits = append(m.hits, hit{y: len(lines) - 1, key: it.Target.Key()})
			if it.Preview != "" {
				lines = append(lines, fill(t.Surface, w, on.Foreground(t.Needs).Render("     "+truncate(it.Preview, w-6))))
			}
			if n := m.queuedFor(it.Target.Key()); n > 0 {
				lines = append(lines, fill(t.Surface, w, on.Foreground(t.P.Warning).Render("     "+itoa(n)+" queued")))
			}
		}
	}
	if len(m.groups) == 0 {
		lines = append(lines, fill(t.Surface, w), fill(t.Surface, w, on.Foreground(t.Faint).Render("  No agents yet. ctrl+n starts one.")))
	}
	label := "  ▣ " + itoa(m.archivedCount) + " archived"
	if m.showArchived {
		label += "  (showing)"
	}
	// The footer: the plan's usage when reported, then the archived count
	// (always the last line, which a click toggles).
	foot := []string{fill(t.Surface, w, on.Foreground(t.Faint).Render(label))}
	if plan := m.planText(w - 4); plan != "" {
		foot = append([]string{fill(t.Surface, w, on.Render("  "), plan)}, foot...)
	}
	room := h - len(foot)
	body := lines
	if len(body) > room {
		sel := 0
		for _, x := range m.hits {
			if x.key == m.selected {
				sel = x.y
			}
		}
		top := max(0, min(sel-room/2, len(body)-room))
		body = body[top : top+room]
		for i := range m.hits {
			m.hits[i].y -= top
		}
	}
	for _, x := range m.hits {
		if m.rename != nil && x.key == m.rename.key && x.y >= 0 && x.y < room {
			m.renameInRow = true
		}
	}
	for len(body) < room {
		body = append(body, fill(t.Surface, w))
	}
	return strings.Join(append(body, foot...), "\n")
}

// sidebarRow marks the selected row with a colored bar at the left edge and
// bold text.
func (m *Model) sidebarRow(it Item, w int) string {
	t := m.theme
	selected := it.Target.Key() == m.selected
	bg := t.Surface
	on := t.on(bg)
	bar := on.Render("  ")
	if selected {
		bar = on.Foreground(t.P.Claude).Render("▌ ")
	}
	if m.rename != nil && m.rename.key == it.Target.Key() {
		return fill(bg, w, bar, on.Foreground(t.P.Claude).Render("✎ "), m.renameView(w-5))
	}
	dot := on.Foreground(t.stateColor(it.State)).Render("●")
	if it.State == "desktop" {
		dot = on.Foreground(t.Faint).Render("◇")
	}
	// The project tag is dropped when it would squeeze the title.
	tag := ""
	if it.Tag != "" && it.Tag != it.Label && w-7-min(lipgloss.Width(it.Tag), w/3) >= minTitleCols {
		tag = truncate(it.Tag, w/3)
	}
	// A small ↳N after the title counts running helpers.
	helpers := ""
	if n := m.runningHelpers(it.Target.Key()); n > 0 {
		helpers = " ↳" + itoa(n)
	}
	label := truncate(it.Label, w-7-lipgloss.Width(tag)-lipgloss.Width(helpers))
	title := on.Foreground(t.Fg).Bold(selected)
	gap := max(1, w-5-lipgloss.Width(label)-lipgloss.Width(helpers)-lipgloss.Width(tag)-1)
	return fill(bg, w, bar, dot, on.Render(" "), title.Render(label), on.Foreground(t.P.Inactive).Render(helpers),
		on.Render(strings.Repeat(" ", gap)), on.Foreground(t.Faint).Render(tag))
}

var helpRows = [][2]string{
	{"In the list", ""}, {"↑ ↓  j k", "move"}, {"enter", "open the chat"}, {". or space", "open beside, archive, stop, show in Rex"},
	{"tab", "go to the chat"}, {"r", "rename (empty resets it)"}, {"h", "its helpers (subagents)"},
	{"enter  space  ← →", "collapse or expand a section"}, {"← on a chat", "go to its section title"},
	{"", ""},
	{"In a chat", ""}, {"enter", "send (queues while the agent works)"}, {"shift+enter  ctrl+j", "new line"},
	{"esc  ←", "back (phones, helper views)"},
	{"/", "skills and commands"}, {"ctrl+l  ctrl+e  ctrl+p", "model, effort, permission mode"},
	{"↑ ↓", "earlier prompts; esc: draft"},
	{"shift+tab", "next permission mode"}, {"tab", "answer a waiting prompt"}, {"1-9  ↑ ↓  enter", "on the prompt: pick, esc back"}, {"esc", "stop a working agent"},
	{"ctrl+u", "clear queued messages"}, {"pgup pgdn", "scroll"},
	{"click the title", "chat menu: rename, helpers"}, {"", ""},
	{"Anywhere", ""}, {"ctrl+k", "go to any chat or action"}, {"ctrl+n", "new session"}, {"ctrl+g", "show the agent's terminal"},
	{"ctrl+o", "jump to its Rex pane"}, {"ctrl+t", "tool details and diffs"}, {"ctrl+r", "continue a Claude Desktop chat"},
	{"ctrl+c", "quit"},
}

// helpView lists every key, fitted to width w.
func (m *Model) helpView(w int) string {
	t := m.theme
	on := t.on(t.Raised)
	keyCol := min(24, (w-4)/2)
	lines := []string{fill(t.Raised, w-4, on.Bold(true).Render("Keys"), on.Foreground(t.Faint).Render("   any key closes"))}
	for _, r := range helpRows {
		switch {
		case r[0] == "" && r[1] == "":
			lines = append(lines, fill(t.Raised, w-4))
		case r[1] == "":
			lines = append(lines, fill(t.Raised, w-4, on.Foreground(t.Faint).Render(strings.ToUpper(r[0]))))
		default:
			k := truncate(r[0], keyCol-1)
			lines = append(lines, fill(t.Raised, w-4, on.Foreground(t.Fg).Bold(true).Render(k+strings.Repeat(" ", max(1, keyCol-lipgloss.Width(k)))), on.Foreground(t.Muted).Render(r[1])))
		}
	}
	return t.box(t.Border, t.Raised).Render(strings.Join(lines, "\n"))
}
