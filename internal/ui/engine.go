package ui

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"

	"agentdesk/internal/agents"
	"agentdesk/internal/server"
	"agentdesk/internal/store"
)

// Shared HTTP client for agentdesk-server. All engine-backed actions (rename,
// archive, durable message queue) go through this boundary using the local
// Bearer token, falling back cleanly to local state when no engine is running.

const engineTimeout = 10 * time.Second

type engineDown struct{ err error }

func (e *engineDown) Error() string { return e.err.Error() }

func engineDo(method, path string, in, out any, ensure bool) error {
	err := engineTry(method, path, in, out)
	var down *engineDown
	if !errors.As(err, &down) || !ensure {
		return err
	}
	if e := exec.Command("agentdesk-server", "ensure").Run(); e != nil {
		return &engineDown{fmt.Errorf("the Agent Desk engine is not running (agentdesk-server ensure: %v): %w", e, down.err)}
	}
	return engineTry(method, path, in, out)
}

func engineTry(method, path string, in, out any) error {
	tok, err := server.Token()
	if err != nil {
		return fmt.Errorf("reading the engine token: %w", err)
	}
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, server.BaseURL()+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := (&http.Client{Timeout: engineTimeout}).Do(req)
	if err != nil {
		return &engineDown{err}
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		return fmt.Errorf("reading the engine's reply: %w", err)
	}
	if res.StatusCode != http.StatusOK {
		var e struct{ Error string }
		_ = json.Unmarshal(data, &e) // non-JSON replies fall back to HTTP status
		if e.Error == "" {
			e.Error = res.Status
		}
		return errors.New(e.Error)
	}
	if out != nil && len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("decoding the engine's reply: %w", err)
		}
	}
	return nil
}

func engineRename(key, title string) error {
	return engineDo(http.MethodPost, "/api/rename", map[string]string{"key": key, "title": title}, nil, true)
}

func engineArchive(key string, stop bool) error {
	return engineDo(http.MethodPost, "/api/archive", map[string]any{"key": key, "stop": stop}, nil, false)
}

type queueReply struct {
	Items []store.QueueItem `json:"items"`
}

func engineQueueList(key string) ([]store.QueueItem, error) {
	var out queueReply
	err := engineDo(http.MethodGet, "/api/queue?key="+url.QueryEscape(key), nil, &out, false)
	return out.Items, err
}

func engineQueueAdd(key, text string) ([]store.QueueItem, error) {
	var out queueReply
	err := engineDo(http.MethodPost, "/api/queue/add", map[string]string{"key": key, "text": text}, &out, true)
	return out.Items, err
}

func engineQueueClear(key string, ids []string) ([]store.QueueItem, error) {
	var last []store.QueueItem
	var firstErr error
	anyFailed := false
	for _, id := range ids {
		var out queueReply
		if err := engineDo(http.MethodPost, "/api/queue/remove", map[string]string{"key": key, "id": id}, &out, false); err != nil {
			anyFailed = true
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		last = out.Items
	}
	if anyFailed {
		if fresh, err := engineQueueList(key); err == nil {
			last = fresh
		}
	}
	return last, firstErr
}

// isCommandText matches the engine's guard rule (leading / or ! after control
// chars and leading spaces). The engine intentionally refuses Bearer-token
// callers from queueing slash/shell commands to other agents, so the TUI keeps
// those in its local queue instead of sending them over Bearer auth.
func isCommandText(text string) bool {
	typed := strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\t' && r != '\n' || r == 0x7f {
			return -1
		}
		return r
	}, text)
	typed = strings.TrimLeftFunc(typed, func(r rune) bool { return unicode.IsSpace(r) || unicode.Is(unicode.Cf, r) })
	return strings.HasPrefix(typed, "/") || strings.HasPrefix(typed, "!")
}

type archiveMsg struct {
	archiveKey  string
	wasArchived bool
	prevStamp   string
	stopped     bool
	revert      bool
	err         error
}

type queueAddedMsg struct {
	key, text string
	items     []store.QueueItem
	err       error
}

type queueSyncedMsg struct {
	key   string
	items []store.QueueItem
	clear bool
	err   error
}

func archiveCmd(targetKey, archiveKey string, wasArchived bool, prevStamp string, stop bool, fallback *agents.Agent) tea.Cmd {
	return func() tea.Msg {
		err := engineArchive(targetKey, stop)
		if err == nil {
			return archiveMsg{archiveKey: archiveKey, stopped: stop}
		}
		var down *engineDown
		if !errors.As(err, &down) {
			return archiveMsg{archiveKey: archiveKey, wasArchived: wasArchived, prevStamp: prevStamp, revert: true, err: err}
		}
		// Standalone fallback when agentdesk-server is not running.
		arch, loadErr := store.LoadArchive()
		if loadErr != nil {
			arch = store.Archive{}
		}
		if saveErr := arch.Toggled(archiveKey).Save(); saveErr != nil {
			return archiveMsg{archiveKey: archiveKey, wasArchived: wasArchived, prevStamp: prevStamp, revert: true, err: saveErr}
		}
		if stop && fallback != nil {
			if stopErr := agents.Stop(*fallback); stopErr != nil {
				return archiveMsg{archiveKey: archiveKey, err: stopErr}
			}
		}
		return archiveMsg{archiveKey: archiveKey, stopped: stop}
	}
}

func queueAddCmd(key, text string) tea.Cmd {
	return func() tea.Msg {
		items, err := engineQueueAdd(key, text)
		return queueAddedMsg{key: key, text: text, items: items, err: err}
	}
}

func queueListCmd(key string) tea.Cmd {
	return func() tea.Msg {
		items, err := engineQueueList(key)
		return queueSyncedMsg{key: key, items: items, err: err}
	}
}

func queueClearCmd(key string, ids []string) tea.Cmd {
	return func() tea.Msg {
		items, err := engineQueueClear(key, ids)
		return queueSyncedMsg{key: key, items: items, clear: true, err: err}
	}
}

// hasEngineQueue reports whether the engine has any queued item for key,
// including waiting, sending, or recently sent items still awaiting pickup.
func (m *Model) hasEngineQueue(key string) bool {
	return len(m.engineQueues[key]) > 0
}

// engineWaiting returns engine-managed queued items that are still waiting.
func (m *Model) engineWaiting(key string) []store.QueueItem {
	var out []store.QueueItem
	for _, it := range m.engineQueues[key] {
		if it.State == store.ItemWaiting {
			out = append(out, it)
		}
	}
	return out
}

// waitingTexts lists waiting queued messages for pane p (engine-backed first,
// then any local fallback items).
func (m *Model) waitingTexts(p *Pane) []string {
	var out []string
	if p.target != nil {
		for _, it := range m.engineWaiting(p.target.Key()) {
			out = append(out, it.Text)
		}
	}
	out = append(out, p.queue...)
	return out
}

// syncQueues refreshes the engine queue for every open agent pane.
func (m *Model) syncQueues() tea.Cmd {
	var cmds []tea.Cmd
	seen := map[string]bool{}
	for _, p := range m.panes {
		if p.target == nil || p.target.Kind != "agent" {
			continue
		}
		key := p.target.Key()
		if !seen[key] {
			seen[key] = true
			cmds = append(cmds, queueListCmd(key))
		}
	}
	return tea.Batch(cmds...)
}

func (m *Model) onArchive(msg archiveMsg) tea.Cmd {
	if msg.err != nil {
		if msg.revert {
			next := copyMap(m.archive)
			if msg.wasArchived {
				next[msg.archiveKey] = msg.prevStamp
			} else {
				delete(next, msg.archiveKey)
			}
			m.archive = next
			m.reindex()
		}
		m.say("Archive: " + msg.err.Error())
		return nil
	}
	if msg.stopped {
		m.say("Stopped.")
		return m.refreshSoon()
	}
	return nil
}

func (m *Model) onQueueAdded(msg queueAddedMsg) {
	if n := m.inFlightQueue[msg.key]; n > 1 {
		m.inFlightQueue = withEntry(m.inFlightQueue, msg.key, n-1)
	} else if n == 1 {
		next := copyMap(m.inFlightQueue)
		delete(next, msg.key)
		m.inFlightQueue = next
	}
	if msg.err == nil {
		m.dropLocalQueued(msg.key, msg.text)
		m.engineQueues = withEntry(m.engineQueues, msg.key, msg.items)
		return
	}
	var down *engineDown
	if errors.As(msg.err, &down) {
		return // standalone mode: keep in local fallback queue
	}
	m.dropLocalQueued(msg.key, msg.text)
	for _, p := range m.panes {
		if p.target != nil && p.target.Key() == msg.key && p.input.Value() == "" {
			p.input.SetValue(msg.text)
			break
		}
	}
	m.say("Queue: " + msg.err.Error())
}

func (m *Model) onQueueSynced(msg queueSyncedMsg) {
	if msg.err != nil {
		var down *engineDown
		if !msg.clear && errors.As(msg.err, &down) {
			if _, ok := m.engineQueues[msg.key]; ok {
				next := copyMap(m.engineQueues)
				delete(next, msg.key)
				m.engineQueues = next
			}
			return
		}
		if msg.clear {
			if msg.items != nil {
				m.engineQueues = withEntry(m.engineQueues, msg.key, msg.items)
			}
			if !errors.As(msg.err, &down) {
				m.say("Clear queue: " + msg.err.Error())
			}
		}
		return
	}
	m.engineQueues = withEntry(m.engineQueues, msg.key, msg.items)
}

func (m *Model) clearQueue(p *Pane) tea.Cmd {
	p.queue = nil
	m.say("Cleared the queue.")
	if p.target == nil {
		return nil
	}
	key := p.target.Key()
	var ids []string
	var keep []store.QueueItem
	for _, it := range m.engineQueues[key] {
		if it.State == store.ItemWaiting {
			ids = append(ids, it.ID)
		} else {
			keep = append(keep, it)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	m.engineQueues = withEntry(m.engineQueues, key, keep)
	return queueClearCmd(key, ids)
}

func (m *Model) dropLocalQueued(key, text string) {
	for _, p := range m.panes {
		if p.target != nil && p.target.Key() == key {
			if next, ok := removeFirst(p.queue, text); ok {
				p.queue = next
				return
			}
		}
	}
	if list, ok := m.queues[key]; ok {
		if next, found := removeFirst(list, text); found {
			queues := copyQueues(m.queues)
			if len(next) == 0 {
				delete(queues, key)
			} else {
				queues[key] = next
			}
			m.queues = queues
		}
	}
}

func removeFirst(list []string, target string) ([]string, bool) {
	for i, s := range list {
		if s == target {
			out := make([]string, 0, len(list)-1)
			out = append(out, list[:i]...)
			out = append(out, list[i+1:]...)
			return out, true
		}
	}
	return list, false
}
