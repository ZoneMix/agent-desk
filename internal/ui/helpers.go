package ui

import (
	"agentdesk/internal/agents"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"agentdesk/internal/transcript"
)

// Helpers are a chat's subagents. Their count shows on list rows and in the
// chat header while any run; h (or Helpers in a chat's menu) lists them, and
// one opens read-only in the pane until esc goes back to its chat.

const (
	helpersRefresh = 5 * time.Second
	helperKind     = "helper"
	helperIDCols   = 8
	minNarrowTitle = 16 // the phone header keeps this much room for the title
)

type helpersMsg struct {
	lists map[string][]transcript.Helper
}

// loadHelpers lists each agent chat's helpers (by target key) off the UI
// loop; the reader rereads only files that changed.
func (m *Model) loadHelpers() tea.Cmd {
	paths := map[string]string{}
	for _, a := range m.agents {
		if a.TranscriptPath != "" {
			paths[Target{"agent", a.BlockID}.Key()] = a.TranscriptPath
		}
	}
	hs := m.helperReader
	return func() tea.Msg {
		lists := map[string][]transcript.Helper{}
		for key, path := range paths {
			if l := hs.List(path); len(l) > 0 {
				lists[key] = l
			}
		}
		return helpersMsg{lists}
	}
}

// onHelpers stores the lists, refreshes any helper shown in a pane, and
// schedules the next look.
func (m *Model) onHelpers(msg helpersMsg) tea.Cmd {
	m.helperLists = msg.lists
	for _, p := range m.panes {
		if p.target != nil && p.target.Kind == helperKind {
			m.read(p.target.Key(), p.target.ID, transcript.HelperAgent)
			m.syncPane(p)
		}
	}
	return tea.Tick(helpersRefresh, func(time.Time) tea.Msg { return helpersTickMsg{} })
}

type helpersTickMsg struct{}

// runningHelpers is how many of a chat's helpers are working.
func (m *Model) runningHelpers(key string) int {
	n := 0
	for _, h := range m.helperLists[key] {
		if h.State == "running" {
			n++
		}
	}
	return n
}

// helpersLabel is "2 helpers" while any run, else "".
func (m *Model) helpersLabel(key string) string {
	switch n := m.runningHelpers(key); n {
	case 0:
		return ""
	case 1:
		return "1 helper"
	default:
		return strconv.Itoa(n) + " helpers"
	}
}

// helperMenu lists a chat's helpers, newest first.
func (m *Model) helperMenu(key string) *Menu {
	list := m.helperLists[key]
	if len(list) == 0 {
		m.say("This chat has no helpers yet.")
		return nil
	}
	title := "Helpers"
	if it := m.item(key); it != nil {
		title = "Helpers of " + truncate(it.Label, 30)
	}
	menu := &Menu{Kind: "palette", Title: title}
	for _, h := range list {
		detail := strings.TrimSpace(h.State + "  " + h.Type + "  " + ago(h.Active))
		menu.Items = append(menu.Items, MenuItem{helperName(h), detail, "helper:" + h.Path})
	}
	return menu
}

// openHelper shows a helper's conversation read-only in the active pane.
func (m *Model) openHelper(path string) tea.Cmd {
	parent, h, ok := m.helperByPath(path)
	if !ok {
		m.say("That helper is no longer listed.")
		return nil
	}
	t := Target{helperKind, path}
	m.paths[t.Key()] = path
	m.helperParent = withEntry(m.helperParent, t.Key(), parent)
	m.helperTitle = withEntry(m.helperTitle, t.Key(), helperName(h))
	m.read(t.Key(), path, transcript.HelperAgent)
	p := m.panes[m.active]
	m.showIn(p, t)
	m.syncPane(p)
	m.focusPane(m.active)
	return nil
}

// helperKey handles keys on a read-only helper view: esc or ← goes back to
// its chat, the page keys and arrows scroll, tab moves focus, and anything
// else is ignored (there is no composer).
func (m *Model) helperKey(p *Pane, k string) tea.Cmd {
	switch k {
	case "esc", "left":
		return m.backFromHelper(p)
	case "pgup":
		p.vp.ScrollUp(max(1, p.vp.Height()-2))
	case "pgdown":
		p.vp.ScrollDown(max(1, p.vp.Height()-2))
	case "up":
		p.vp.ScrollUp(1)
	case "down":
		p.vp.ScrollDown(1)
	case "tab":
		m.cycleFocus()
	}
	return nil
}

// paneTitle is what a pane's header calls it, and whether it is a listed
// chat (whose title opens the chat menu).
func (m *Model) paneTitle(p *Pane) (string, bool) {
	switch {
	case p.target == nil:
		return "Agent Desk", false
	case p.target.Kind == helperKind:
		return "↳ " + m.helperTitle[p.target.Key()], false
	}
	if it := m.item(p.target.Key()); it != nil {
		return it.Label, true
	}
	return "Session ended", false
}

// helperSubtitle says whose helper this is and how to leave.
func (m *Model) helperSubtitle(p *Pane) string {
	parent := "its chat"
	if it := m.item(m.helperParent[p.target.Key()]); it != nil {
		parent = it.Label
	}
	if len(p.messages) == 0 {
		return "Helper of " + parent + ". Nothing readable in it yet. esc goes back"
	}
	return "Helper of " + parent + ", read-only. esc goes back"
}

// backFromHelper reopens the chat a helper belongs to.
func (m *Model) backFromHelper(p *Pane) tea.Cmd {
	return m.open(m.helperParent[p.target.Key()], false)
}

func (m *Model) helperByPath(path string) (string, transcript.Helper, bool) {
	for key, list := range m.helperLists {
		for _, h := range list {
			if h.Path == path {
				return key, h, true
			}
		}
	}
	return "", transcript.Helper{}, false
}

func helperName(h transcript.Helper) string {
	if h.Description != "" {
		return h.Description
	}
	id := h.ID
	if len(id) > helperIDCols {
		id = id[:helperIDCols]
	}
	return "Helper " + id
}

// A chat whose agent finished its turn while helpers it started still run is
// waiting on them, not done: it stays with the working chats and says so.
func waitingOn(state string, helpers int) bool {
	return (state == "done" || state == "idle") && helpers > 0
}

// shownState is the state a pane shows for agent a.
func (m *Model) shownState(a agents.Agent) string {
	if waitingOn(a.State, m.runningHelpers(Target{"agent", a.BlockID}.Key())) {
		return "waiting"
	}
	return a.State
}

// withWaiting marks the chats waiting on their helpers.
func (m *Model) withWaiting(items []Item) []Item {
	out := make([]Item, len(items))
	for i, it := range items {
		if waitingOn(it.State, m.runningHelpers(it.Target.Key())) {
			it.State = "waiting"
		}
		out[i] = it
	}
	return out
}
