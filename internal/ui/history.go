package ui

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"agentdesk/internal/transcript"
)

// Prompt history in the composer, as in Claude Code and shells: up on the
// first row recalls the previous prompt, down on the last row goes forward,
// and going past the newest (or esc) brings back the draft from before.

const maxHistory = 100

// history is a chat's earlier prompts, newest first and without repeats:
// this run's (which may not be in the transcript yet), then the
// transcript's own, leaving out messages relayed from other sessions.
func (m *Model) history(p *Pane) []string {
	key := p.target.Key()
	var all []string
	sent := m.sent[key]
	for i := len(sent) - 1; i >= 0; i-- {
		all = append(all, sent[i])
	}
	for i := len(p.messages) - 1; i >= 0; i-- {
		msg := p.messages[i]
		if msg.Kind == transcript.KindUser && msg.From == "" {
			all = append(all, msg.Text)
		}
	}
	seen := map[string]bool{}
	var out []string
	for _, s := range all {
		s = promptText(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
		if len(out) == maxHistory {
			break
		}
	}
	return out
}

// promptText is a prompt without its image placeholder lines.
func promptText(s string) string {
	var keep []string
	for _, l := range strings.Split(s, "\n") {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "[Image:") || strings.HasPrefix(t, "[Image #") {
			continue
		}
		keep = append(keep, l)
	}
	return strings.TrimSpace(strings.Join(keep, "\n"))
}

// historyKey handles up, down and esc for history; ok is false when the key
// is the composer's own (moving between rows of a longer message).
func (m *Model) historyKey(p *Pane, k string) (tea.Cmd, bool) {
	if p.agent(m.agents) == nil {
		return nil, false
	}
	switch k {
	case "up":
		if !onFirstRow(p) {
			return nil, false
		}
		if !p.browsing {
			list := m.history(p)
			if len(list) == 0 {
				return nil, true // nothing earlier; up does nothing else here
			}
			p.browsing, p.histList, p.histIdx, p.histDraft = true, list, -1, p.input.Value()
		}
		if p.histIdx+1 < len(p.histList) {
			p.histIdx++
			p.input.SetValue(p.histList[p.histIdx])
		}
		return nil, true
	case "down":
		if !p.browsing || !onLastRow(p) {
			return nil, false
		}
		p.histIdx--
		if p.histIdx < 0 {
			p.stopBrowsing(true)
		} else {
			p.input.SetValue(p.histList[p.histIdx])
		}
		return nil, true
	case "esc":
		if p.browsing {
			p.stopBrowsing(true)
			return nil, true
		}
	}
	return nil, false
}

// recordSent remembers a prompt sent (or queued) this run for history.
func (m *Model) recordSent(key, text string) {
	list := append(append([]string(nil), m.sent[key]...), text)
	if len(list) > maxHistory {
		list = list[len(list)-maxHistory:]
	}
	m.sent = withEntry(m.sent, key, list)
}

func onFirstRow(p *Pane) bool {
	return p.input.Line() == 0 && p.input.LineInfo().RowOffset == 0
}

func onLastRow(p *Pane) bool {
	info := p.input.LineInfo()
	return p.input.Line() == p.input.LineCount()-1 && info.RowOffset >= info.Height-1
}

// stopBrowsing leaves history; restore puts the earlier draft back.
func (p *Pane) stopBrowsing(restore bool) {
	if restore && p.browsing {
		p.input.SetValue(p.histDraft)
	}
	p.browsing, p.histList, p.histIdx, p.histDraft = false, nil, -1, ""
}

// draft is the text that should survive: while browsing history that is the
// draft from before, not the recalled prompt on screen.
func (p *Pane) draft() string {
	if p.browsing {
		return p.histDraft
	}
	return p.input.Value()
}
