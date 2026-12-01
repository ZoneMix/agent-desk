package ui

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"agentdesk/internal/agents"
	"agentdesk/internal/desktop"
	"agentdesk/internal/transcript"
)

const maxPanes = 2

func targetOf(key string) Target {
	i := strings.IndexByte(key, ':')
	if i < 0 {
		return Target{}
	}
	return Target{key[:i], key[i+1:]}
}

func (m *Model) open(key string, beside bool) tea.Cmd {
	if key == "" || isGroupKey(key) {
		return nil // a section header is not a chat
	}
	i := m.active
	if beside {
		if len(m.panes) < maxPanes {
			m.panes = append(m.panes, newPane(m.theme))
			m.relayout()
		}
		i = len(m.panes) - 1
		if m.active == i && len(m.panes) == maxPanes {
			i = 0
		}
	}
	t := targetOf(key)
	m.showIn(m.panes[i], t)
	m.selected = key
	m.syncPane(m.panes[i])
	if t.Kind == "agent" {
		m.focusPane(i)
	} else {
		m.active = i
	}
	return tea.Batch(m.captures(), m.syncQueues())
}

func (m *Model) closePane(i int) {
	if len(m.panes) < 2 || i <= 0 {
		return
	}
	m.stash(m.panes[i]) // its draft and queue stay for when the chat reopens
	m.panes = append(m.panes[:i], m.panes[i+1:]...)
	m.active = 0
	m.relayout()
}

func (m *Model) activeAgent() (*Pane, *agents.Agent) {
	p := m.panes[m.active]
	return p, p.agent(m.agents)
}

// send types the message now, or queues it while the agent is busy.
func (m *Model) send() tea.Cmd {
	p, a := m.activeAgent()
	text := p.input.Value()
	if a == nil || strings.TrimSpace(text) == "" {
		return nil
	}
	// Once the text is on its way, the composer goes back to the draft from
	// before browsing history (if a recalled prompt was sent), or empty.
	done := func() {
		draft := ""
		if p.browsing {
			draft = p.histDraft
		}
		p.stopBrowsing(false)
		p.input.Reset()
		p.input.SetValue(draft)
		m.recordSent(p.target.Key(), text)
	}
	key := p.target.Key()
	enqueue := func(notice string) tea.Cmd {
		done()
		p.queue = append(p.queue, text)
		m.say(notice)
		if isCommandText(text) {
			return nil // / and ! commands stay local so Bearer guard stays intact
		}
		m.inFlightQueue = withEntry(m.inFlightQueue, key, m.inFlightQueue[key]+1)
		return queueAddCmd(key, text)
	}
	// Typed text never goes to a terminal showing a prompt (the registry's
	// state can lag the screen): its keys would answer the prompt.
	if p.prompt != nil && a.InPane {
		return enqueue("Queued. A prompt is waiting; tab answers it.")
	}
	if a.Sendable() && len(p.queue) == 0 && !m.hasEngineQueue(key) {
		done()
		p.pending = append(p.pending, transcript.Message{Kind: transcript.KindUser, Text: text, Pending: true})
		agent := *a
		return act("Send", func() error { return agents.Send(agent, text) }, "")
	}
	if a.InPane && (a.State == "working" || a.State == "blocked" || a.Sendable()) {
		return enqueue("Queued. It sends when " + a.Project + " is free.")
	}
	m.say(a.Project + " is not at its prompt right now.") // the text stays
	return nil
}

func (m *Model) interrupt() tea.Cmd {
	_, a := m.activeAgent()
	if a == nil || a.State != "working" {
		return nil
	}
	agent := *a
	return act("Interrupt", func() error { return agents.Key(agent, "escape") }, "Interrupted.")
}

func (m *Model) cycleMode() tea.Cmd {
	_, a := m.activeAgent()
	if a == nil {
		return nil
	}
	if a.Agent == "grok" {
		m.say("Grok: press / and pick Permission mode to turn plan mode on or off.")
		return nil
	}
	agent := *a
	return act("Permission mode", func() error { return agents.Key(agent, "shift+tab") }, "Switched permission mode.")
}

func (m *Model) reveal() tea.Cmd {
	_, a := m.activeAgent()
	if a == nil {
		return nil
	}
	agent := *a
	return func() tea.Msg {
		shown, err := agents.Focus(agent)
		switch {
		case err != nil:
			return noticeMsg{text: "Show in Rex: " + err.Error()}
		case !shown:
			return noticeMsg{text: "Rex focused that pane. Turn on Remote Control (Rex Settings > General) to switch to it."}
		}
		return noticeMsg{text: "Shown in Rex."}
	}
}

func (m *Model) continueDesktop() tea.Cmd {
	p := m.panes[m.active]
	if p.target == nil || p.target.Kind != "desktop" {
		return nil
	}
	for _, s := range m.sessions {
		if s.ID == p.target.ID {
			sess := s
			return act("Continue in Rex", func() error { return agents.Open(sess.Cwd, "claude", sess.ID) },
				"Started a copy in Rex. It appears in the list in a moment.")
		}
	}
	return nil
}

func (m *Model) newSession() tea.Cmd {
	var first []string
	for _, a := range m.agents {
		first = append(first, a.Cwd)
	}
	projects := desktop.Projects(first)
	m.say("Choose a folder and agent in Rex's command palette.")
	return act("New session", func() error { return agents.NewSession(projects) }, "Starting. It appears in the list once it is ready.")
}

func (m *Model) toggleArchive(targetKey, archiveKey string, stop bool) tea.Cmd {
	prevStamp, wasArchived := m.archive[archiveKey]
	m.archive = m.archive.Toggled(archiveKey)
	m.reindex()
	var fallback *agents.Agent
	if stop && targetOf(targetKey).Kind == "agent" {
		if a := m.agentByID(targetOf(targetKey).ID); a != nil {
			cp := *a
			fallback = &cp
		}
	}
	return archiveCmd(targetKey, archiveKey, wasArchived, prevStamp, stop, fallback)
}

func (m *Model) archiveItem(key string) tea.Cmd {
	it := m.item(key)
	if it == nil {
		return nil
	}
	targetKey, archiveKey := it.Target.Key(), it.ArchiveKey
	if _, archived := m.archive[archiveKey]; archived || it.Target.Kind != "agent" {
		return m.toggleArchive(targetKey, archiveKey, false)
	}
	label := it.Label
	m.confirm = &confirm{
		text: "Archive \"" + label + "\". Also stop the agent and close its Rex pane?   y stop   n just hide   esc cancel",
		yes:  func() tea.Cmd { return m.toggleArchive(targetKey, archiveKey, true) },
		no:   func() tea.Cmd { return m.toggleArchive(targetKey, archiveKey, false) },
	}
	return nil
}

func (m *Model) askStop(key string) tea.Cmd {
	it := m.item(key)
	if it == nil || it.Target.Kind != "agent" {
		return nil
	}
	id := it.Target.ID
	m.confirm = &confirm{text: "Stop \"" + it.Label + "\" and close its Rex pane?   y stop   esc cancel", yes: func() tea.Cmd { return m.stop(id) }}
	return nil
}

func (m *Model) stop(id string) tea.Cmd {
	a := m.agentByID(id)
	if a == nil {
		return nil
	}
	agent := *a
	return act("Stop", func() error { return agents.Stop(agent) }, "Stopped.")
}

// pick runs the chosen menu item.
func (m *Model) pick() tea.Cmd {
	menu := m.menu
	item := menu.picked()
	m.menu = nil
	if item == nil {
		return nil
	}
	if menu.Kind == "palette" {
		return m.paletteAction(item.Value)
	}
	p, a := m.activeAgent()
	if a == nil {
		return nil
	}
	switch {
	case item.Value == "picker:model":
		m.menu = modelMenu(a.Agent)
	case item.Value == "picker:effort":
		m.menu = effortMenu(a.Agent, p.meta.Model)
	case item.Value == "picker:mode":
		m.menu = modeMenu(a.Agent)
	case strings.HasPrefix(item.Value, "insert:"):
		p.input.SetValue(strings.TrimPrefix(item.Value, "insert:") + " ")
		p.input.CursorEnd()
	default:
		return m.applyChoice(menu.Kind, item, *a)
	}
	return nil
}

func (m *Model) applyChoice(kind string, item *MenuItem, a agents.Agent) tea.Cmd {
	if !a.Sendable() {
		m.say(a.Project + " is busy. Try again when it is at its prompt.")
		return nil
	}
	switch kind {
	case "model":
		return act("Model", func() error { return agents.SetModel(a, item.Value) }, "Model: "+item.Label+" (this chat only).")
	case "effort":
		return act("Effort", func() error { return agents.SetEffort(a, item.Value) }, "Effort: "+item.Value+" (this chat only).")
	}
	if item.Value == "plan-toggle" {
		return act("Plan mode", func() error { return agents.Send(a, "/plan") }, "Toggled plan mode.")
	}
	return setMode(m.active, a, item.Value)
}
