// Package ui is Agent Desk's terminal interface, built on Bubble Tea.
package ui

import (
	"errors"
	"time"

	tea "charm.land/bubbletea/v2"

	"agentdesk/internal/agents"
	"agentdesk/internal/desktop"
	"agentdesk/internal/live"
	"agentdesk/internal/store"
	"agentdesk/internal/transcript"
	"agentdesk/internal/usage"
)

const noticeFor = 6 * time.Second

type confirm struct {
	text    string
	yes, no func() tea.Cmd
}

type hit struct {
	y   int
	key string
}

// Model is the whole app.
type Model struct {
	w, h           int
	theme          Theme
	r              *Renderer
	hub            *live.Hub
	reader         *transcript.Reader
	agents         []agents.Agent
	agentsErr      string
	sessions       []desktop.Session
	scripts        map[string]transcript.Transcript
	paths          map[string]string
	archive        store.Archive
	showArchived   bool
	collapsed      map[string]bool
	groups         []Group
	archivedCount  int
	selected       string
	focusList      bool
	active         int
	panes          []*Pane
	menu           *Menu
	rename         *renaming         // the open rename editor, if any
	renameInRow    bool              // this frame drew the editor in its list row
	names          map[string]string // names given here, until the saved names agree
	helperReader   *transcript.Helpers
	helperLists    map[string][]transcript.Helper // by chat target key, newest first
	helperParent   map[string]string              // helper target key -> its chat's key
	helperTitle    map[string]string              // helper target key -> its name
	drafts         map[string]string              // unsent text of chats not on screen
	queues         map[string][]string            // local fallback queued messages of chats not on screen
	engineQueues   map[string][]store.QueueItem   // engine-owned durable queues per chat key
	inFlightQueue  map[string]int                 // pending /api/queue/add calls per chat key
	sent           map[string][]string            // prompts sent this run, for history
	persisted      string                         // tui.json as last saved (JSON)
	persistPending string                         // a save scheduled for this state
	persistToken   int
	persistOff     bool            // tui.json could not be read, so it is never overwritten
	touched        map[string]bool // chats whose drafts this TUI has had on screen
	confirm        *confirm
	notice         string
	noticeAt       time.Time
	showTools      bool
	help           bool
	usage          map[string]usage.Session
	plan           usage.Plan
	spin           int
	spinning       bool
	token          int
	hits           []hit
}

// New builds the app; hub delivers Rex and file events.
func New(hub *live.Hub) *Model {
	t := NewTheme()
	a, err := store.LoadArchive()
	m := &Model{
		theme: t, r: NewRenderer(t), hub: hub, reader: transcript.NewReader(),
		scripts: map[string]transcript.Transcript{}, paths: map[string]string{},
		archive: a, focusList: true, panes: []*Pane{newPane(t)},
		helperReader: transcript.NewHelpers(),
	}
	if err != nil {
		m.archive = store.Archive{}
		m.say(err.Error())
	}
	p, err := loadPrefs()
	m.applyPrefs(p)
	switch {
	case errors.Is(err, errPrefsUnreadable):
		m.persistOff = true
		m.say("Drafts and settings will not be saved: " + err.Error())
	case err != nil:
		m.say(err.Error())
	}
	return m
}

func (m *Model) Init() tea.Cmd {
	return tea.Batch(loadAgents, waitHub(m.hub),
		tea.Tick(fallbackRefresh, func(time.Time) tea.Msg { return fallbackMsg{} }),
		tea.Tick(screenInterval, func(time.Time) tea.Msg { return screenTickMsg{} }),
		tea.Tick(desktopRefresh, func(time.Time) tea.Msg { return desktopTickMsg{} }),
		loadDesktop(nil), loadUsage,
		tea.Tick(helpersRefresh, func(time.Time) tea.Msg { return helpersTickMsg{} }))
}

func (m *Model) say(text string) {
	m.notice, m.noticeAt = text, time.Now()
}

// refreshSoon coalesces a burst of events into one agent refresh.
func (m *Model) refreshSoon() tea.Cmd {
	m.token++
	tok := m.token
	return tea.Tick(refreshDebounce, func(time.Time) tea.Msg { return refreshNowMsg{tok} })
}

func (m *Model) liveSessions() map[string]bool {
	live := map[string]bool{}
	for _, a := range m.agents {
		if a.AgentSessionID != "" {
			live[a.AgentSessionID] = true
		}
	}
	return live
}

// Update handles one message, then schedules a save of tui.json when a
// draft, queue or setting changed.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if p, ok := msg.(persistMsg); ok {
		m.onPersist(p)
		return m, nil
	}
	model, cmd := m.update(msg)
	return model, tea.Batch(cmd, m.persistSoon())
}

func (m *Model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		m.relayout()
	case tea.KeyPressMsg:
		return m, m.onKey(msg)
	case renamedMsg:
		m.onRenamed(msg)
	case tea.PasteMsg:
		if m.rename != nil {
			return m, m.renamePaste(msg)
		}
		if p := m.panes[m.active]; !m.focusList && m.menu == nil && p.agent(m.agents) != nil {
			// A paste is always text for the composer, never a prompt answer.
			if p.answering {
				p.answering = false
				p.input.Focus()
			}
			p.input.InsertString(msg.String())
		}
	case tea.MouseWheelMsg:
		m.onWheel(msg)
	case tea.MouseClickMsg:
		return m, m.onClick(msg)
	default:
		return m, m.onData(msg)
	}
	return m, nil
}

// onData handles everything that is not input.
func (m *Model) onData(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case agentsMsg:
		return m.onAgents(msg)
	case helpersTickMsg:
		return m.loadHelpers()
	case helpersMsg:
		return m.onHelpers(msg)
	case usageMsg:
		if msg.err == nil {
			m.usage, m.plan = msg.sessions, msg.plan
		}
		return tea.Tick(usageRefresh, func(time.Time) tea.Msg { return loadUsage() })
	case desktopMsg:
		m.sessions = msg.sessions
		m.reindex()
	case live.RexEvent, live.RegistryChanged:
		return tea.Batch(m.refreshSoon(), waitHub(m.hub))
	case live.FileChanged:
		m.onFile(msg.Path)
		return waitHub(m.hub)
	case live.Err:
		m.say("Watching files: " + msg.Err.Error())
		return waitHub(m.hub)
	case refreshNowMsg:
		if msg.token == m.token {
			return loadAgents
		}
	case fallbackMsg:
		return tea.Batch(loadAgents, tea.Tick(fallbackRefresh, func(time.Time) tea.Msg { return fallbackMsg{} }))
	case desktopTickMsg:
		return tea.Batch(loadDesktop(m.liveSessions()), tea.Tick(desktopRefresh, func(time.Time) tea.Msg { return desktopTickMsg{} }))
	case screenTickMsg:
		return tea.Batch(m.captures(), tea.Tick(screenInterval, func(time.Time) tea.Msg { return screenTickMsg{} }))
	case screenMsg:
		m.onScreen(msg)
	case spinMsg:
		return m.onSpin()
	case noticeMsg:
		m.say(msg.text)
		if msg.refresh {
			return m.refreshSoon()
		}
	case modeMsg:
		if msg.err != nil {
			m.say("Permission mode: " + msg.err.Error())
		} else if msg.pane < len(m.panes) {
			m.panes[msg.pane].modeNow = msg.mode
			m.say("Permission mode: " + modeName(msg.mode) + ".")
		}
	case slashMsg:
		m.menu = slashMenu(msg.items)
	case archiveMsg:
		return m.onArchive(msg)
	case queueAddedMsg:
		m.onQueueAdded(msg)
	case queueSyncedMsg:
		m.onQueueSynced(msg)
	}
	return nil
}
