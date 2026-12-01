package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"time"

	tea "charm.land/bubbletea/v2"

	"agentdesk/internal/server"
)

// tui.json is what the terminal UI remembers across restarts: collapsed
// sidebar sections, and each chat's unsent draft and queued messages, so
// restarting never loses typed text. It is saved shortly after any change
// and again on quit.

const persistDelay = 400 * time.Millisecond

type prefs struct {
	Collapsed []string            `json:"collapsed"`
	Drafts    map[string]string   `json:"drafts,omitempty"`
	Queues    map[string][]string `json:"queues,omitempty"`
}

type persistMsg struct{ token int }

func prefsFile() string { return filepath.Join(server.StateDir(), "tui.json") }

// errPrefsUnreadable means the file exists but could not be read, so it
// must not be overwritten.
var errPrefsUnreadable = errors.New("unreadable")

// loadPrefs reads tui.json; a missing file is empty. A file that is not
// valid JSON is moved aside (never silently overwritten) and reported.
func loadPrefs() (prefs, error) {
	data, err := os.ReadFile(prefsFile())
	if errors.Is(err, fs.ErrNotExist) {
		return prefs{}, nil
	}
	if err != nil {
		return prefs{}, fmt.Errorf("%w: reading %s: %v", errPrefsUnreadable, prefsFile(), err)
	}
	var p prefs
	if err := json.Unmarshal(data, &p); err != nil {
		aside := prefsFile() + ".corrupt-" + time.Now().Format("20060102-150405")
		if rerr := os.Rename(prefsFile(), aside); rerr != nil {
			return prefs{}, fmt.Errorf("%w: %s is not valid JSON (%v) and could not be moved aside: %v", errPrefsUnreadable, prefsFile(), err, rerr)
		}
		return prefs{}, fmt.Errorf("%s was not valid JSON (%v); kept it as %s", prefsFile(), err, aside)
	}
	return p, nil
}

// savePrefs writes tui.json (mode 600, via a temp file).
func savePrefs(p prefs) error {
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(prefsFile()), 0o700); err != nil {
		return fmt.Errorf("saving %s: %w", prefsFile(), err)
	}
	tmp := fmt.Sprintf("%s.%d.tmp", prefsFile(), os.Getpid())
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("saving %s: %w", prefsFile(), err)
	}
	if err := os.Rename(tmp, prefsFile()); err != nil {
		_ = os.Remove(tmp) // best effort; the rename error is what matters
		return fmt.Errorf("saving %s: %w", prefsFile(), err)
	}
	return nil
}

// applyPrefs takes what was loaded at start.
func (m *Model) applyPrefs(p prefs) {
	m.collapsed = map[string]bool{}
	for _, label := range p.Collapsed {
		m.collapsed[label] = true
	}
	m.drafts, m.queues = p.Drafts, p.Queues
	m.persisted = m.snapshotJSON()
}

// snapshot is what tui.json should hold now: chats on screen from their
// panes, the rest from what was kept when they left the screen.
func (m *Model) snapshot() prefs {
	p := prefs{Collapsed: []string{}, Drafts: map[string]string{}, Queues: map[string][]string{}}
	for label, on := range m.collapsed {
		if on {
			p.Collapsed = append(p.Collapsed, label)
		}
	}
	sort.Strings(p.Collapsed)
	for k, v := range m.drafts {
		p.Drafts[k] = v
	}
	for k, v := range m.queues {
		p.Queues[k] = append([]string(nil), v...)
	}
	for _, pn := range m.panes {
		if pn.target == nil || pn.target.Kind != "agent" {
			continue
		}
		key := pn.target.Key()
		delete(p.Drafts, key)
		delete(p.Queues, key)
		if d := pn.draft(); d != "" {
			p.Drafts[key] = d
		}
		if len(pn.queue) > 0 {
			p.Queues[key] = append([]string(nil), pn.queue...)
		}
	}
	return p
}

func (m *Model) snapshotJSON() string {
	data, err := json.Marshal(m.snapshot())
	if err != nil {
		return "" // maps of strings always marshal; "" just forces a save
	}
	return string(data)
}

// persistSoon schedules a save when what tui.json should hold changed.
func (m *Model) persistSoon() tea.Cmd {
	s := m.snapshotJSON()
	if m.persistOff || s == m.persisted || s == m.persistPending {
		return nil
	}
	m.persistPending = s
	m.persistToken++
	tok := m.persistToken
	return tea.Tick(persistDelay, func(time.Time) tea.Msg { return persistMsg{tok} })
}

func (m *Model) onPersist(msg persistMsg) {
	if msg.token == m.persistToken {
		m.persistNow() // an older tick is skipped: a newer change saves later
	}
}

// persistNow writes tui.json if it changed (on quit, after a section
// toggles, and after the debounce).
func (m *Model) persistNow() {
	if m.persistOff {
		return
	}
	s := m.snapshotJSON()
	if s == m.persisted {
		return
	}
	merged, err := mergeOthers(m.snapshot(), m.touched)
	if err != nil {
		m.say("Could not save drafts and settings: " + err.Error())
		return
	}
	if err := savePrefs(merged); err != nil {
		m.say("Could not save drafts and settings: " + err.Error())
		return
	}
	m.persisted, m.persistPending = s, ""
}

// mergeOthers keeps, from the file as it is now, the drafts and queues of
// chats this TUI never showed: another TUI may be running and own them.
func mergeOthers(mine prefs, touched map[string]bool) (prefs, error) {
	disk, err := loadPrefs()
	if err != nil {
		return prefs{}, err
	}
	out := prefs{Collapsed: mine.Collapsed, Drafts: copyMap(mine.Drafts), Queues: copyQueues(mine.Queues)}
	for k, v := range disk.Drafts {
		if !touched[k] {
			out.Drafts[k] = v
		}
	}
	for k, v := range disk.Queues {
		if !touched[k] {
			out.Queues[k] = append([]string(nil), v...)
		}
	}
	return out, nil
}

// touch marks a chat whose draft and queue this TUI now owns.
func (m *Model) touch(key string) {
	if !m.touched[key] {
		m.touched = withEntry(m.touched, key, true)
	}
}

// quit saves first, so a draft typed a moment ago survives.
func (m *Model) quit() tea.Cmd {
	m.persistNow()
	return tea.Quit
}

// showIn points pane p at t. The chat leaving keeps its draft and queue
// here (and in tui.json); the chat arriving gets its own back.
func (m *Model) showIn(p *Pane, t Target) {
	m.stash(p)
	drafts, queues := copyMap(m.drafts), copyQueues(m.queues)
	p.show(t)
	key := t.Key()
	if t.Kind == "agent" {
		m.touch(key)
	}
	if d, ok := drafts[key]; ok {
		p.input.SetValue(d)
		delete(drafts, key)
	}
	if q, ok := queues[key]; ok {
		p.queue = q
		delete(queues, key)
	}
	m.drafts, m.queues = drafts, queues
}

// stash keeps the draft and queue of the chat pane p shows, as it leaves
// the screen (another chat replaces it, or the pane closes).
func (m *Model) stash(p *Pane) {
	if p.target == nil || p.target.Kind != "agent" {
		return
	}
	drafts, queues := copyMap(m.drafts), copyQueues(m.queues)
	key := p.target.Key()
	delete(drafts, key)
	delete(queues, key)
	if d := p.draft(); d != "" {
		drafts[key] = d
	}
	if len(p.queue) > 0 {
		queues[key] = append([]string(nil), p.queue...)
	}
	m.drafts, m.queues = drafts, queues
}

// queuedFor is how many messages wait to be sent to a chat.
func (m *Model) queuedFor(key string) int {
	n := len(m.engineWaiting(key))
	for _, p := range m.panes {
		if p.target != nil && p.target.Key() == key {
			return n + len(p.queue)
		}
	}
	return n + len(m.queues[key])
}

// copyMap is a shallow copy that is never nil, so it can be written to.
func copyMap[V any](in map[string]V) map[string]V {
	out := make(map[string]V, len(in))
	maps.Copy(out, in)
	return out
}

// withEntry returns a copy of in with k set to v.
func withEntry[V any](in map[string]V, k string, v V) map[string]V {
	out := copyMap(in)
	out[k] = v
	return out
}

func copyQueues(in map[string][]string) map[string][]string {
	out := make(map[string][]string, len(in))
	for k, v := range in {
		out[k] = append([]string(nil), v...)
	}
	return out
}
