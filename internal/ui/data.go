package ui

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"agentdesk/internal/agents"
	"agentdesk/internal/transcript"
)

func (m *Model) onAgents(msg agentsMsg) tea.Cmd {
	if msg.err != nil {
		m.agentsErr = msg.err.Error()
		return nil
	}
	m.agentsErr = ""
	m.agents = msg.list
	if msg.hasArchive {
		m.archive = msg.archive
	}
	m.reindex()
	m.correctStates()
	var cmds []tea.Cmd
	for _, p := range m.panes {
		a := p.agent(m.agents)
		if a == nil || len(p.queue) == 0 || !a.Sendable() || p.prompt != nil {
			continue // a prompt on screen would take the queued text as an answer
		}
		key := p.target.Key()
		if m.inFlightQueue[key] > 0 || m.hasEngineQueue(key) {
			continue // wait for engine handoff / engine-owned queue so messages never double-send
		}
		text, agent := p.queue[0], *a // a copy: the command runs off the UI loop
		p.queue = p.queue[1:]
		p.pending = append(p.pending, transcript.Message{Kind: transcript.KindUser, Text: text, Pending: true})
		cmds = append(cmds, act("Send", func() error { return agents.Send(agent, text) }, ""))
	}
	if cmd := m.syncQueues(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	if m.anyWorking() && !m.spinning {
		m.spinning = true
		cmds = append(cmds, tea.Tick(spinInterval, func(time.Time) tea.Msg { return spinMsg{} }))
	}
	return tea.Batch(cmds...)
}

// reindex re-reads transcripts, rebuilds the sidebar, and updates panes.
func (m *Model) reindex() {
	var items []Item
	var watch []string
	for _, a := range m.agents {
		key := Target{"agent", a.BlockID}.Key()
		path := transcript.PathFor(a.Agent, a.Cwd, a.AgentSessionID, a.TranscriptPath)
		m.paths[key] = path
		t := m.read(key, path, a.Agent)
		items = append(items, agentItem(a, t))
		watch = append(watch, path)
	}
	for _, s := range m.sessions {
		key := Target{"desktop", s.ID}.Key()
		m.paths[key] = s.Path
		items = append(items, desktopItem(s, m.read(key, s.Path, "claude")))
	}
	for _, p := range m.panes {
		if p.target != nil && p.target.Kind == helperKind {
			watch = append(watch, p.target.ID) // a helper shown live updates
		}
	}
	items = m.withWaiting(items)
	items, m.names = withNames(items, m.names)
	m.groups, m.archivedCount = groupsOf(items, m.archive, m.showArchived)
	if m.hub != nil {
		m.hub.Watch(watch)
	}
	m.keepSelection()
	for _, p := range m.panes {
		m.syncPane(p)
	}
}

// correctStates fixes a stale "blocked": after the person answers a prompt
// no hook fires until the turn ends, but the transcript moves on.
func (m *Model) correctStates() {
	changed := false
	for i, a := range m.agents {
		if a.State != "blocked" {
			continue
		}
		t := m.scripts[Target{"agent", a.BlockID}.Key()]
		if last, at := parseTime(t.LastTS), parseTime(a.UpdatedAt); !last.IsZero() && last.After(at) {
			m.agents[i].State = "working"
			changed = true
		}
	}
	if changed {
		m.reindex()
	}
}

func (m *Model) read(key, path, kind string) transcript.Transcript {
	if path == "" {
		return transcript.Transcript{}
	}
	t, err := m.reader.Read(path, kind)
	if err != nil {
		return m.scripts[key]
	}
	m.scripts[key] = t
	return t
}

func (m *Model) syncPane(p *Pane) {
	if p.target == nil {
		return
	}
	t, ok := m.scripts[p.target.Key()]
	kind := "claude"
	if a := p.agent(m.agents); a != nil {
		kind = a.Agent
	}
	if ok && (t.Size != p.size || p.agentKind != kind) {
		p.setTranscript(t, kind)
	}
}

func (m *Model) onFile(path string) {
	for key, p := range m.paths {
		if p != path {
			continue
		}
		kind := "claude"
		if targetOf(key).Kind == helperKind {
			kind = transcript.HelperAgent // a helper's records are sidechain ones
		}
		for _, a := range m.agents {
			if (Target{"agent", a.BlockID}).Key() == key {
				kind = a.Agent
			}
		}
		m.read(key, path, kind)
	}
	m.reindex()
	m.correctStates()
}

// keepSelection keeps the selected row if it is still shown (a section
// header or an item). An item hidden in a collapsed section hands the
// selection to that section's header; anything gone selects the first row.
func (m *Model) keepSelection() {
	rows := m.rows()
	for _, key := range rows {
		if key == m.selected {
			return
		}
	}
	if g, ok := m.groupOf(m.selected); ok {
		m.selected = groupKey(g.Label)
		return
	}
	m.selected = ""
	for _, key := range rows {
		if !isGroupKey(key) {
			m.selected = key
			return
		}
	}
	if len(rows) > 0 {
		m.selected = rows[0]
	}
}

func (m *Model) anyWorking() bool {
	for _, p := range m.panes {
		if a := p.agent(m.agents); a != nil && a.State == "working" {
			return true
		}
	}
	return false
}

func (m *Model) onSpin() tea.Cmd {
	m.spin++
	if !m.anyWorking() {
		m.spinning = false
		return nil
	}
	return tea.Tick(spinInterval, func(time.Time) tea.Msg { return spinMsg{} })
}

// captures reads the screens that matter: agents waiting on a prompt, or
// shown as a terminal.
func (m *Model) captures() tea.Cmd {
	var cmds []tea.Cmd
	for i, p := range m.panes {
		a := p.agent(m.agents)
		if a == nil || !(p.terminal || a.State == "blocked" || a.State == "working") {
			if p.prompt != nil || p.screenText != "" {
				p.prompt, p.screenText = nil, ""
				p.renderKey = ""
			}
			continue
		}
		cmds = append(cmds, capture(i, *a, *p.target))
	}
	return tea.Batch(cmds...)
}

func (m *Model) onScreen(msg screenMsg) {
	if msg.pane >= len(m.panes) {
		return
	}
	p := m.panes[msg.pane]
	if p.target == nil || *p.target != msg.target {
		return
	}
	if (p.prompt == nil) != (msg.prompt == nil) || (msg.prompt != nil && len(msg.prompt.Options) != len(p.prompt.Options)) {
		p.optionIdx = 0
		if msg.prompt != nil {
			for i, o := range msg.prompt.Options {
				if o.Selected {
					p.optionIdx = i
				}
			}
		}
	}
	if msg.prompt == nil && p.answering {
		// The prompt went away: hand the keys back to the composer.
		p.answering = false
		if !m.focusList && m.panes[m.active] == p {
			p.input.Focus()
		}
	}
	p.prompt, p.screenText = msg.prompt, msg.text
}

func (m *Model) items() []Item {
	var out []Item
	for _, g := range m.groups {
		out = append(out, g.Items...)
	}
	return out
}

func (m *Model) item(key string) *Item {
	for _, it := range m.items() {
		if it.Target.Key() == key {
			return &it
		}
	}
	return nil
}

func (m *Model) agentByID(id string) *agents.Agent {
	for i := range m.agents {
		if m.agents[i].BlockID == id {
			return &m.agents[i]
		}
	}
	return nil
}
