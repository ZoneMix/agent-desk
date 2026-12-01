package ui

import (
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"agentdesk/internal/naming"
	"agentdesk/internal/store"
)

// Renaming a chat: r on a row, or Rename in a row's or the chat's menu,
// opens a one-line editor prefilled with the name. Enter saves, esc cancels,
// and an empty name goes back to the automatic one. While it is open every
// key and paste goes to it, never to a prompt or the composer. The engine
// saves names (it is the only writer of titles.json), so this asks its API.

const minRenameCols = 20 // below this the status-line editor drops its hint

type renaming struct {
	key   string // the chat's target key, which is also the API's key
	input textinput.Model
}

type renamedMsg struct {
	key, title string
	err        error
}

// startRename opens the editor for the chat with target key.
func (m *Model) startRename(key string) tea.Cmd {
	it := m.item(key)
	if it == nil {
		m.say("That chat is no longer listed.")
		return nil
	}
	t := m.theme
	in := textinput.New()
	in.Prompt = ""
	in.CharLimit = store.MaxTitle // the engine keeps no more
	st := textinput.DefaultStyles(t.Dark)
	st.Focused.Text = t.fg(t.Fg)
	st.Cursor.Color, st.Cursor.Blink = t.P.Claude, false
	in.SetStyles(st)
	in.SetValue(it.Label)
	in.CursorEnd()
	m.menu, m.selected = nil, key
	m.rename = &renaming{key: key, input: in}
	return m.rename.input.Focus()
}

// renameKey handles every key while the editor is open.
func (m *Model) renameKey(msg tea.KeyPressMsg) tea.Cmd {
	r := m.rename
	switch msg.String() {
	case "enter":
		m.rename = nil
		return renameCmd(r.key, strings.TrimSpace(r.input.Value()))
	case "esc", "ctrl+c":
		m.rename = nil
		return nil
	}
	var cmd tea.Cmd
	r.input, cmd = r.input.Update(msg)
	return cmd
}

// renamePaste puts pasted text in the editor (one line).
func (m *Model) renamePaste(msg tea.PasteMsg) tea.Cmd {
	var cmd tea.Cmd
	m.rename.input, cmd = m.rename.input.Update(tea.PasteMsg{Content: strings.Join(strings.Fields(msg.Content), " ")})
	return cmd
}

// renameView is the editor, w cells wide.
func (m *Model) renameView(w int) string {
	m.rename.input.SetWidth(max(4, w-1))
	return m.rename.input.View()
}

// renameHints are the status-line keys while the editor is open.
var renameHints = [][2]string{{"enter", "save"}, {"esc", "cancel"}, {"empty", "automatic name"}}

// renameStatus is the editor in the status line, for when its list row is
// not on screen (a phone showing the chat, or a row scrolled away).
func (m *Model) renameStatus() string {
	t := m.theme
	label := t.fg(t.P.Claude).Render(" ✎ ")
	hint := t.fg(t.P.Inactive).Render("   enter saves  esc cancels")
	room := m.w - lipgloss.Width(label) - lipgloss.Width(hint)
	if room < minRenameCols {
		hint, room = "", m.w-lipgloss.Width(label)
	}
	return fill(nil, m.w, label, m.renameView(room), hint)
}

func renameCmd(key, title string) tea.Cmd {
	return func() tea.Msg {
		return renamedMsg{key: key, title: title, err: engineRename(key, title)}
	}
}

// onRenamed shows the new name at once: the cached names are dropped so
// the list rereads them, and the name is also kept here, since a project
// thread's name lives in its project rather than titles.json.
func (m *Model) onRenamed(msg renamedMsg) {
	if msg.err != nil {
		m.say("Could not rename: " + msg.err.Error())
		return
	}
	naming.Forget()
	title := store.CleanTitle(msg.title)
	next := copyMap(m.names)
	if title == "" {
		delete(next, msg.key)
		m.say("Back to the automatic name.")
	} else {
		next[msg.key] = title
		m.say("Renamed to " + title + ".")
	}
	m.names = next
	m.reindex()
}

// withNames applies names given in this session over the computed labels
// and returns the names still needed: one drops out once the saved names
// agree with it, so a later rename made elsewhere still shows.
func withNames(items []Item, names map[string]string) ([]Item, map[string]string) {
	if len(names) == 0 {
		return items, names
	}
	out := make([]Item, len(items))
	keep := map[string]string{}
	for i, it := range items {
		if n, ok := names[it.Target.Key()]; ok && n != it.Label {
			it.Label = n
			keep[it.Target.Key()] = n
		}
		out[i] = it
	}
	return out, keep
}
