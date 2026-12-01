package ui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
)

func (m *Model) onKey(msg tea.KeyPressMsg) tea.Cmd {
	k := msg.String()
	if m.rename != nil {
		return m.renameKey(msg) // the editor takes every key while open
	}
	if m.help {
		m.help = false
		return nil
	}
	if m.confirm != nil {
		return m.onConfirm(k)
	}
	if k == "?" && m.menu == nil && (m.focusList || m.panes[m.active].input.Value() == "") {
		m.help = true
		return nil
	}
	if m.menu != nil {
		return m.menuKey(msg)
	}
	if cmd, ok := m.globalKey(k); ok {
		return cmd
	}
	if m.focusList {
		return m.listKey(k)
	}
	return m.paneKey(msg)
}

func (m *Model) onConfirm(k string) tea.Cmd {
	c := m.confirm
	m.confirm = nil
	switch strings.ToLower(k) {
	case "y":
		return c.yes()
	case "n":
		if c.no != nil {
			return c.no()
		}
	}
	return nil
}

func (m *Model) globalKey(k string) (tea.Cmd, bool) {
	switch k {
	case "ctrl+c":
		p := m.panes[m.active]
		switch {
		case !m.focusList && p.browsing:
			p.stopBrowsing(true) // back to the draft, never cleared by accident
			return nil, true
		case !m.focusList && p.input.Value() != "":
			p.input.Reset()
			return nil, true
		}
		return m.quit(), true
	case "ctrl+k":
		m.menu = m.palette()
		return nil, true
	case "ctrl+n":
		return m.newSession(), true
	case "ctrl+t":
		m.showTools = !m.showTools
		return nil, true
	case "ctrl+g":
		p := m.panes[m.active]
		p.terminal = !p.terminal
		return m.captures(), true
	case "ctrl+o":
		return m.reveal(), true
	case "ctrl+r":
		return m.continueDesktop(), true
	case "ctrl+x":
		return m.interrupt(), true
	case "ctrl+l":
		return m.openPicker("model")
	case "ctrl+e":
		return m.openPicker("effort")
	case "ctrl+p":
		return m.openPicker("mode")
	}
	return nil, false
}

// listKey moves and opens. Everything else about a row (open beside,
// archive, stop) is in its menu, so stray typing never runs a command.
func (m *Model) listKey(k string) tea.Cmd {
	if isGroupKey(m.selected) {
		return m.headerKey(k)
	}
	switch k {
	case "up", "k":
		m.moveSelection(-1)
	case "down", "j":
		m.moveSelection(1)
	case "enter", "right", "l":
		return m.open(m.selected, false)
	case "left":
		if g, ok := m.groupOf(m.selected); ok {
			m.selected = groupKey(g.Label)
		}
	case "r":
		return m.startRename(m.selected)
	case "h":
		m.menu = m.helperMenu(m.selected)
	case ".", "space":
		if it := m.item(m.selected); it != nil {
			_, archived := m.archive[it.ArchiveKey]
			m.menu = rowMenu(*it, archived)
		}
	case "tab":
		m.focusPane(m.active)
	}
	return nil
}

// headerKey handles a key on a section header: enter or space toggles it,
// left collapses, right expands.
func (m *Model) headerKey(k string) tea.Cmd {
	label := groupLabel(m.selected)
	switch k {
	case "up", "k":
		m.moveSelection(-1)
	case "down", "j":
		m.moveSelection(1)
	case "enter", "space", ".":
		m.setCollapsed(label, !m.collapsed[label])
	case "left":
		m.setCollapsed(label, true)
	case "right", "l":
		m.setCollapsed(label, false)
	case "tab":
		m.focusPane(m.active)
	}
	return nil
}

func (m *Model) paneKey(msg tea.KeyPressMsg) tea.Cmd {
	p := m.panes[m.active]
	k := msg.String()
	if p.target != nil && p.target.Kind == helperKind {
		return m.helperKey(p, k)
	}
	if cmd, ok := m.promptKey(p, k); ok {
		return cmd
	}
	if cmd, ok := m.historyKey(p, k); ok {
		return cmd
	}
	switch k {
	case "enter":
		return m.send()
	case "shift+tab":
		return m.cycleMode()
	case "esc":
		// Esc stops a working agent. On a narrow screen it otherwise goes
		// back to the list (list keys are only moves and opens, so typing
		// there is harmless); on a wide one it does nothing.
		if a := p.agent(m.agents); a != nil && a.State == "working" {
			return m.interrupt()
		}
		if m.narrow() {
			m.focusList = true
		}
		return nil
	case "left":
		if m.narrow() && p.input.Value() == "" {
			m.focusList = true
			return nil
		}
	case "tab":
		// With a prompt waiting, tab moves the keys onto its card first;
		// only there do digits and enter answer it.
		if p.prompt != nil && p.agent(m.agents) != nil {
			p.answering = true
			p.input.Blur()
			return nil
		}
		m.cycleFocus()
		return nil
	case "pgup":
		p.vp.ScrollUp(max(1, p.vp.Height()-2))
		return nil
	case "pgdown":
		p.vp.ScrollDown(max(1, p.vp.Height()-2))
		return nil
	case "ctrl+u":
		if p.input.Value() == "" && len(m.waitingTexts(p)) > 0 {
			return m.clearQueue(p)
		}
	case "/":
		if p.input.Value() == "" && p.agent(m.agents) != nil {
			a := p.agent(m.agents)
			return loadSlash(a.Agent, a.Cwd)
		}
	}
	var cmd tea.Cmd
	p.input, cmd = p.input.Update(msg)
	return cmd
}

// promptKey answers a waiting prompt, but only once tab has put the keys on
// its card: there 1-9, or arrows and enter, answer; esc goes back to the
// composer. Keys typed in the composer (or pasted) never answer a prompt.
func (m *Model) promptKey(p *Pane, k string) (tea.Cmd, bool) {
	if !p.answering {
		return nil, false
	}
	a := p.agent(m.agents)
	if a == nil || p.prompt == nil {
		m.leavePrompt(p)
		return nil, false
	}
	n := len(p.prompt.Options)
	switch {
	case len(k) == 1 && k[0] >= '1' && k[0] <= '9' && int(k[0]-'0') <= n:
		m.leavePrompt(p)
		return answer(*a, int(k[0]-'0')), true
	case k == "up":
		p.optionIdx = (p.optionIdx - 1 + n) % n
	case k == "down":
		p.optionIdx = (p.optionIdx + 1) % n
	case k == "enter":
		m.leavePrompt(p)
		return answer(*a, p.prompt.Options[p.optionIdx].N), true
	case k == "esc", k == "tab":
		m.leavePrompt(p)
	}
	// Anything else is ignored on the card, so stray typing does nothing.
	return nil, true
}

// leavePrompt hands the keys back from the prompt card to the composer.
func (m *Model) leavePrompt(p *Pane) {
	p.answering = false
	p.input.Focus()
}

func (m *Model) menuKey(msg tea.KeyPressMsg) tea.Cmd {
	k := msg.String()
	switch k {
	case "esc":
		m.menu = nil
	case "up", "ctrl+p":
		m.menu.move(-1)
	case "down", "ctrl+n", "tab":
		m.menu.move(1)
	case "enter":
		return m.pick()
	case "backspace":
		if r := []rune(m.menu.Filter); len(r) > 0 {
			m.menu.Filter = string(r[:len(r)-1])
			m.menu.Index = 0
		}
	default:
		if t := msg.Key().Text; t != "" {
			m.menu.Filter += t
			m.menu.Index = 0
		}
	}
	return nil
}

// moveSelection moves through the visible rows, section headers included.
func (m *Model) moveSelection(d int) {
	m.keepSelection()
	rows := m.rows()
	for i, key := range rows {
		if key == m.selected {
			m.selected = rows[max(0, min(len(rows)-1, i+d))]
			return
		}
	}
	if len(rows) > 0 {
		m.selected = rows[0]
	}
}

func (m *Model) focusPane(i int) {
	m.active = i
	m.focusList = false
	for n, p := range m.panes {
		p.answering = false // a pane always gets focus at its composer
		if n == i {
			p.input.Focus()
		} else {
			p.input.Blur()
		}
	}
}

func (m *Model) cycleFocus() {
	if m.narrow() {
		// One column at a time: tab flips between the list and the chat.
		if m.focusList && m.panes[m.active].target != nil {
			m.focusPane(m.active)
		} else {
			m.focusList = true
		}
		return
	}
	if m.focusList {
		m.focusPane(0)
	} else if m.active+1 < len(m.panes) {
		m.focusPane(m.active + 1)
	} else {
		m.focusList = true
	}
}
