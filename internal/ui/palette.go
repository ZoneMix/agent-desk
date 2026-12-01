package ui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
)

// palette is ctrl+k: every chat and every action, filterable.
func (m *Model) palette() *Menu {
	menu := &Menu{Kind: "palette", Title: "Go to"}
	for _, it := range m.items() {
		menu.Items = append(menu.Items, MenuItem{it.Label, it.Tag, "open:" + it.Target.Key()})
	}
	archived := "Show archived"
	if m.showArchived {
		archived = "Hide archived"
	}
	tools := "Show tool details"
	if m.showTools {
		tools = "Hide tool details"
	}
	if p := m.panes[m.active]; p.target != nil {
		if it := m.item(p.target.Key()); it != nil {
			menu.Items = append(menu.Items, MenuItem{"Rename this chat…", it.Label, "rename:" + p.target.Key()})
		}
	}
	menu.Items = append(menu.Items,
		MenuItem{"New session…", "Start Claude Code or Grok in a folder", "act:new"},
		MenuItem{archived, "Archived chats", "act:archived"},
		MenuItem{"Open beside", "Show the selected chat in a second pane", "act:split"},
		MenuItem{"Close second pane", "", "act:close"},
		MenuItem{tools, "Each tool call and its diff", "act:tools"},
		MenuItem{"Quit", "", "act:quit"},
	)
	return menu
}

// rowMenu is what can be done with one chat in the list.
func rowMenu(it Item, archived bool) *Menu {
	key := it.Target.Key()
	menu := &Menu{Kind: "palette", Title: truncate(it.Label, 40), Items: []MenuItem{
		{"Open", "", "open:" + key},
		{"Open beside", "In a second pane", "beside:" + key},
	}}
	archive := "Archive"
	if archived {
		archive = "Unarchive"
	}
	menu.Items = append(menu.Items,
		MenuItem{"Rename…", "An empty name goes back to the automatic one", "rename:" + key},
		MenuItem{archive, "Hide it from the list", "archive:" + key})
	if it.Target.Kind == "agent" {
		menu.Items = append(menu.Items,
			MenuItem{"Helpers…", "Its subagents, read-only", "helpers:" + key},
			MenuItem{"Show in Rex", "Jump to its pane", "reveal:" + key},
			MenuItem{"Stop agent", "Close its Rex pane", "stop:" + key})
	}
	return menu
}

// chatMenu is the open chat's menu (click its title): the row menu without
// Open, since it is already open.
func (m *Model) chatMenu(key string) *Menu {
	it := m.item(key)
	if it == nil {
		m.say("That chat is no longer listed.")
		return nil
	}
	_, archived := m.archive[it.ArchiveKey]
	menu := rowMenu(*it, archived)
	items := make([]MenuItem, 0, len(menu.Items))
	for _, x := range menu.Items {
		if !strings.HasPrefix(x.Value, "open:") {
			items = append(items, x)
		}
	}
	return &Menu{Kind: menu.Kind, Title: menu.Title, Items: items}
}

func (m *Model) rowAction(v string) (tea.Cmd, bool) {
	i := strings.IndexByte(v, ':')
	if i < 0 {
		return nil, false
	}
	verb, key := v[:i], v[i+1:]
	switch verb {
	case "beside":
		return m.open(key, true), true
	case "rename":
		return m.startRename(key), true
	case "helpers":
		m.menu = m.helperMenu(key)
		return nil, true
	case helperKind:
		return m.openHelper(key), true
	case "archive":
		return m.archiveItem(key), true
	case "stop":
		return m.askStop(key), true
	case "reveal":
		cmd := m.open(key, false)
		return tea.Batch(cmd, m.reveal()), true
	}
	return nil, false
}

func (m *Model) paletteAction(v string) tea.Cmd {
	if cmd, ok := m.rowAction(v); ok {
		return cmd
	}
	switch v {
	case "act:new":
		return m.newSession()
	case "act:archived":
		m.showArchived = !m.showArchived
		m.reindex()
	case "act:split":
		return m.open(m.selected, true)
	case "act:close":
		m.closePane(len(m.panes) - 1)
	case "act:tools":
		m.showTools = !m.showTools
	case "act:quit":
		return m.quit()
	default:
		if len(v) > 5 && v[:5] == "open:" {
			return m.open(v[5:], false)
		}
	}
	return nil
}
