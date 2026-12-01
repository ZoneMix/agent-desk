package ui

import (
	"errors"
	"time"

	tea "charm.land/bubbletea/v2"

	"agentdesk/internal/agents"
	"agentdesk/internal/desktop"
	"agentdesk/internal/live"
	"agentdesk/internal/screen"
	"agentdesk/internal/store"
)

const (
	refreshDebounce = 120 * time.Millisecond
	fallbackRefresh = 15 * time.Second
	desktopRefresh  = 30 * time.Second
	screenInterval  = time.Second
	spinInterval    = 120 * time.Millisecond
)

type agentsMsg struct {
	list       []agents.Agent
	archive    store.Archive
	hasArchive bool
	err        error
}
type desktopMsg struct{ sessions []desktop.Session }
type refreshNowMsg struct{ token int }
type fallbackMsg struct{}
type desktopTickMsg struct{}
type spinMsg struct{}
type screenTickMsg struct{}
type screenMsg struct {
	pane   int
	target Target
	text   string
	prompt *screen.Prompt
}
type noticeMsg struct {
	text    string
	refresh bool
}
type modeMsg struct {
	pane int
	mode string
	err  error
}
type slashMsg struct{ items []store.Slash }

func loadAgents() tea.Msg {
	list, err := agents.List()
	arch, archErr := store.LoadArchive()
	return agentsMsg{list: list, archive: arch, hasArchive: archErr == nil, err: err}
}

func loadDesktop(live map[string]bool) tea.Cmd {
	return func() tea.Msg { return desktopMsg{desktop.Sessions(live)} }
}

func waitHub(h *live.Hub) tea.Cmd {
	return func() tea.Msg { return <-h.C }
}

func capture(i int, a agents.Agent, t Target) tea.Cmd {
	return func() tea.Msg {
		text, err := agents.Capture(a)
		if err != nil {
			return screenMsg{pane: i, target: t}
		}
		return screenMsg{pane: i, target: t, text: text, prompt: screen.ParsePrompt(text)}
	}
}

// act runs a write and reports its outcome as a notice.
func act(label string, fn func() error, done string) tea.Cmd {
	return func() tea.Msg {
		if err := fn(); err != nil {
			return noticeMsg{text: label + ": " + err.Error(), refresh: true}
		}
		return noticeMsg{text: done, refresh: true}
	}
}

// answer presses option n after checking the prompt is still on screen.
func answer(a agents.Agent, n int) tea.Cmd {
	return act("Answer", func() error {
		text, err := agents.Capture(a)
		if err != nil {
			return err
		}
		p := screen.ParsePrompt(text)
		if p == nil || n > len(p.Options) {
			return errors.New("that prompt is no longer on screen")
		}
		return agents.Key(a, itoa(n))
	}, "Answered "+itoa(n)+".")
}

// setMode switches the permission mode; on failure it returns to the mode
// it started in (see agents.SetMode).
func setMode(i int, a agents.Agent, want string) tea.Cmd {
	return func() tea.Msg {
		mode, err := agents.SetMode(a, want)
		return modeMsg{pane: i, mode: mode, err: err}
	}
}

func loadSlash(agent, cwd string) tea.Cmd {
	return func() tea.Msg { return slashMsg{store.SlashItems(agent, cwd)} }
}
