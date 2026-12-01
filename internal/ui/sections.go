package ui

import (
	"strings"
)

// Sidebar sections (Needs you, Recent, ...) can be collapsed. Their header
// rows are selectable; a collapsed section still shows any chat that is open
// in a pane, and the collapsed set is remembered in tui.json.

const groupPrefix = "group:"

func groupKey(label string) string { return groupPrefix + label }

func isGroupKey(key string) bool { return strings.HasPrefix(key, groupPrefix) }

func groupLabel(key string) string { return strings.TrimPrefix(key, groupPrefix) }

// isOpen reports whether a chat is shown in any pane.
func (m *Model) isOpen(key string) bool {
	for _, p := range m.panes {
		if p.target != nil && p.target.Key() == key {
			return true
		}
	}
	return false
}

// shown is what a section lists: every item when expanded, only the open
// chats when collapsed.
func (m *Model) shown(g Group) []Item {
	if !m.collapsed[g.Label] {
		return g.Items
	}
	var out []Item
	for _, it := range g.Items {
		if m.isOpen(it.Target.Key()) {
			out = append(out, it)
		}
	}
	return out
}

// rows are the selectable sidebar rows in order: each section header, then
// the items it shows.
func (m *Model) rows() []string {
	var out []string
	for _, g := range m.groups {
		out = append(out, groupKey(g.Label))
		for _, it := range m.shown(g) {
			out = append(out, it.Target.Key())
		}
	}
	return out
}

// setCollapsed collapses or expands a section and remembers it.
func (m *Model) setCollapsed(label string, on bool) {
	if m.collapsed[label] == on {
		return
	}
	m.collapsed = withEntry(m.collapsed, label, on)
	m.persistNow()
}

// needsCount is how many items in a section are waiting on the person.
func needsCount(g Group) int {
	n := 0
	for _, it := range g.Items {
		if it.State == "blocked" {
			n++
		}
	}
	return n
}

// groupOf is the section an item is listed in.
func (m *Model) groupOf(key string) (Group, bool) {
	for _, g := range m.groups {
		for _, it := range g.Items {
			if it.Target.Key() == key {
				return g, true
			}
		}
	}
	return Group{}, false
}

// headerHints are the status-line keys while a section header is selected.
func (m *Model) headerHints() [][2]string {
	verb := "collapse"
	if m.collapsed[groupLabel(m.selected)] {
		verb = "expand"
	}
	return [][2]string{{"↑↓", "move"}, {"enter", verb}, {"?", "keys"}}
}

// sectionHeader is a section's selectable title row: a ▾ or ▸ marker, and
// when collapsed the item count, with anything waiting on the person kept
// visible in the needs color.
func (m *Model) sectionHeader(g Group, w int) string {
	t := m.theme
	selected := groupKey(g.Label) == m.selected
	on := t.on(t.Surface)
	bar, title := on.Render("  "), on.Foreground(t.Faint)
	if selected {
		bar, title = on.Foreground(t.P.Claude).Render("▌ "), on.Foreground(t.Fg).Bold(true)
	}
	collapsed := m.collapsed[g.Label]
	marker := "▾ "
	if collapsed {
		marker = "▸ "
	}
	segs := []string{bar, on.Foreground(t.Faint).Render(marker), title.Render(g.Label)}
	if collapsed {
		needs, n := needsCount(g), len(g.Items)
		if needs < n {
			segs = append(segs, on.Foreground(t.Faint).Render("  "+itoa(n)))
		}
		if needs > 0 {
			segs = append(segs, on.Foreground(t.Needs).Render("  ● "+itoa(needs)))
		}
	}
	return fill(t.Surface, w, segs...)
}
