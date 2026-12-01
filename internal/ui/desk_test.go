package ui

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"agentdesk/internal/agents"
)

// The TUI is driven here the way Bubble Tea drives it: messages into
// Update, then View. Commands it returns run only when a test runs them.

const cmdWait = 2 * time.Second

// fakeHome isolates a test. HOME, AGENTDESK_PORT and the rex binary dir are
// temp stand-ins: rex capture prints screen.txt, agentdesk logs its arguments,
// and agentdesk-server fails fast so no real pane, agent, engine or file is touched.
func fakeHome(t *testing.T) string {
	t.Helper()
	home, rexDir := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("REX_BIN_DIR", rexDir)
	t.Setenv("AGENTDESK_PORT", closedPort(t))
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	script(t, filepath.Join(rexDir, "rex"), `cat "$(dirname "$0")/screen.txt"`)
	script(t, filepath.Join(bin, "agentdesk"), `echo "$*" >> "$(dirname "$0")/calls.log"`)
	script(t, filepath.Join(bin, "agentdesk-server"), `exit 1`)
	return home
}

func closedPort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return strconv.Itoa(port)
}

func script(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
}

// setScreen is what rex capture reports for every pane.
func setScreen(t *testing.T, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(os.Getenv("REX_BIN_DIR"), "screen.txt"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// agentCalls is every agentdesk command run so far (send, key, stop).
func agentCalls(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(os.Getenv("HOME"), ".local", "bin", "calls.log"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

// start opens the app at w x h with list as the running agents.
func start(t *testing.T, w, h int, list ...agents.Agent) *Model {
	t.Helper()
	m := New(nil)
	m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	m.Update(agentsMsg{list: list})
	return m
}

func agent(id, project, state string) agents.Agent {
	return agents.Agent{BlockID: id, SessionID: "s1", Agent: "claude", Project: project, State: state, InPane: true}
}

// keyPress builds a key press: a name such as "enter" or "ctrl+k", or one
// printable character.
func keyPress(name string) tea.KeyPressMsg {
	named := map[string]rune{"enter": tea.KeyEnter, "tab": tea.KeyTab, "esc": tea.KeyEscape,
		"up": tea.KeyUp, "down": tea.KeyDown, "left": tea.KeyLeft}
	if code, ok := named[name]; ok {
		return tea.KeyPressMsg{Code: code}
	}
	if c, ok := strings.CutPrefix(name, "ctrl+"); ok {
		return tea.KeyPressMsg{Code: []rune(c)[0], Mod: tea.ModCtrl}
	}
	return tea.KeyPressMsg{Code: []rune(name)[0], Text: name}
}

// press sends each key in turn and returns the commands they produced.
func press(m *Model, keys ...string) []tea.Cmd {
	var cmds []tea.Cmd
	for _, k := range keys {
		_, cmd := m.Update(keyPress(k))
		cmds = append(cmds, cmd)
	}
	return cmds
}

func typeText(m *Model, text string) {
	for _, r := range text {
		press(m, string(r))
	}
}

func paste(m *Model, text string) tea.Cmd {
	_, cmd := m.Update(tea.PasteMsg{Content: text})
	return cmd
}

// run executes the commands, and any they batch, returning their messages.
// A command still waiting after cmdWait is left behind.
func run(cmds ...tea.Cmd) []tea.Msg {
	var out []tea.Msg
	for _, cmd := range cmds {
		if cmd == nil {
			continue
		}
		done := make(chan tea.Msg, 1)
		go func() { done <- cmd() }()
		select {
		case msg := <-done:
			if batch, ok := msg.(tea.BatchMsg); ok {
				out = append(out, run(batch...)...)
			} else {
				out = append(out, msg)
			}
		case <-time.After(cmdWait):
		}
	}
	return out
}

// deliver runs the commands and hands their messages back to the app.
func deliver(m *Model, cmds ...tea.Cmd) {
	for _, msg := range run(cmds...) {
		m.Update(msg)
	}
}

// screenText is what the terminal would show, without styling.
func screenText(m *Model) string { return ansi.Strip(m.View().Content) }

// sidebarText is the screen left of the column rule.
func sidebarText(m *Model) string {
	var out []string
	for _, l := range strings.Split(screenText(m), "\n") {
		left, _, _ := strings.Cut(l, "│")
		out = append(out, left)
	}
	return strings.Join(out, "\n")
}

// composer is the text in the active chat's message box.
func composer(m *Model) string { return m.panes[m.active].input.Value() }
