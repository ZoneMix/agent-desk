package ui

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"agentdesk/internal/agents"
	"agentdesk/internal/usage"
)

const (
	usageRefresh = 5 * time.Second
	usageWarnPct = 80
)

// usageMsg carries what Claude Code's status line last reported: each
// session's context fill and the plan's limits.
type usageMsg struct {
	sessions map[string]usage.Session
	plan     usage.Plan
	err      error
}

func loadUsage() tea.Msg {
	s, p, err := usage.Load()
	return usageMsg{sessions: s, plan: p, err: err}
}

// contextFor is the agent's context fill, if its status line reported one.
func (m *Model) contextFor(a *agents.Agent) (int, bool) {
	if a == nil || a.AgentSessionID == "" {
		return 0, false
	}
	s, ok := m.usage[a.AgentSessionID]
	if !ok || s.ContextSize == 0 {
		return 0, false
	}
	return s.ContextPct, true
}

// contextText is "context 25%" (or "25%" when short), in the warning color
// from 80%.
func (m *Model) contextText(a *agents.Agent, short bool) string {
	pct, ok := m.contextFor(a)
	if !ok {
		return ""
	}
	t := m.theme
	c := t.P.Inactive
	if pct >= usageWarnPct {
		c = t.P.Warning
	}
	label := "context " + itoa(pct) + "%"
	if short {
		label = "ctx " + itoa(pct) + "%"
	}
	return t.fg(c).Render(label)
}

// shortLimit names a plan limit briefly: "5h", "week", "week opus".
func shortLimit(key string) string {
	switch key {
	case "five_hour":
		return "5h"
	case "seven_day":
		return "week"
	}
	if rest, ok := strings.CutPrefix(key, "seven_day_"); ok {
		return "week " + rest
	}
	return strings.ReplaceAll(key, "_", " ")
}

// planText is the plan's most-used limit, such as
// "Ultra  week 34%, resets Fri 10:00 AM" (local time), or "" if unreported.
func (m *Model) planText(w int) string {
	if len(m.plan.Limits) == 0 {
		return ""
	}
	top := m.plan.Limits[0]
	for _, l := range m.plan.Limits[1:] {
		if l.Pct > top.Pct || (l.Pct == top.Pct && l.Key == "seven_day") {
			top = l
		}
	}
	t := m.theme
	c := t.P.Inactive
	if top.Pct >= usageWarnPct {
		c = t.P.Warning
	}
	text := strings.TrimSpace(m.plan.Name + "  " + shortLimit(top.Key) + " " + itoa(top.Pct) + "%")
	if top.ResetsAt > 0 {
		reset := ", resets " + time.Unix(top.ResetsAt, 0).Local().Format("Mon 3:04 PM")
		if lipgloss.Width(text+reset) <= w {
			text += reset
		}
	}
	return t.fg(c).Render(truncate(text, w))
}
