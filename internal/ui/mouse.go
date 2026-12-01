package ui

import (
	tea "charm.land/bubbletea/v2"
)

const wheelLines = 3

func (m *Model) paneAt(x int) int {
	g := m.geometry()
	if g.single {
		return m.active // one column: whatever is shown is the active pane
	}
	for i := range m.panes {
		if x >= g.x[i]-1 && x < g.x[i]+g.w[i]+1 {
			return i
		}
	}
	return -1
}

func (m *Model) onWheel(msg tea.MouseWheelMsg) {
	i := m.paneAt(msg.X)
	if i < 0 {
		return
	}
	p := m.panes[i]
	if msg.Button == tea.MouseWheelUp {
		p.vp.ScrollUp(wheelLines)
	} else {
		p.vp.ScrollDown(wheelLines)
	}
}

func (m *Model) onClick(msg tea.MouseClickMsg) tea.Cmd {
	if m.rename != nil {
		m.rename = nil // a click cancels the rename and does nothing else
		return nil
	}
	if m.menu != nil {
		m.menu = nil
		return nil
	}
	g := m.geometry()
	inList := (g.side > 0 && msg.X < g.side) || (g.single && m.showingList())
	if inList {
		if msg.Y == m.h-2 {
			m.showArchived = !m.showArchived
			m.reindex()
			return nil
		}
		for _, h := range m.hits {
			if h.y == msg.Y && isGroupKey(h.key) {
				label := groupLabel(h.key)
				m.selected, m.focusList = h.key, true
				m.setCollapsed(label, !m.collapsed[label])
				return nil
			}
			if h.y == msg.Y {
				m.selected = h.key
				return m.open(h.key, false)
			}
		}
		m.focusList = true
		return nil
	}
	i := m.paneAt(msg.X)
	if i < 0 {
		return nil
	}
	p := m.panes[i]
	if g.single && msg.Y == 0 && msg.X < 3 {
		// The narrow header's back arrow: a helper goes back to its chat.
		if p.target != nil && p.target.Kind == helperKind {
			return m.backFromHelper(p)
		}
		m.focusList = true
		return nil
	}
	x := msg.X - g.x[i]
	for _, h := range p.hits {
		if h.kind == "title" && h.y == msg.Y && x >= h.x0 && x < h.x1 && p.target != nil {
			m.active = i
			m.menu = m.chatMenu(p.target.Key())
			return nil
		}
	}
	if p.target == nil || p.target.Kind != "agent" {
		m.active = i
		return nil
	}
	m.focusPane(i)
	for _, h := range p.hits {
		if h.y == msg.Y && x >= h.x0 && x < h.x1 {
			return m.clickHit(p, h)
		}
	}
	return nil
}

func (m *Model) clickHit(p *Pane, h paneHit) tea.Cmd {
	a := p.agent(m.agents)
	if a == nil {
		return nil
	}
	switch h.kind {
	case "option":
		return answer(*a, h.n)
	case "send":
		return m.send()
	}
	cmd, _ := m.openPicker(h.kind)
	return cmd
}

// openPicker opens the model, effort, or mode picker, or the "/" menu, for
// the active chat.
func (m *Model) openPicker(kind string) (tea.Cmd, bool) {
	p, a := m.activeAgent()
	if a == nil {
		m.say("Open an agent's chat first.")
		return nil, true
	}
	switch kind {
	case "model":
		m.menu = modelMenu(a.Agent)
	case "effort":
		m.menu = effortMenu(a.Agent, p.meta.Model)
	case "mode":
		m.menu = modeMenu(a.Agent)
	case "slash":
		return loadSlash(a.Agent, a.Cwd), true
	default:
		return nil, false
	}
	return nil, true
}
