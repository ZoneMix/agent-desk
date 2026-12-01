package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"agentdesk/internal/store"
	"agentdesk/internal/transcript"
)

const (
	defaultNotifyDebounce = 30 * time.Millisecond
	maxPersistedRecords   = 50
)

var ErrNotFound = errors.New("acp session not found")

// Provider describes how to spawn one ACP-compatible agent binary.
type Provider struct {
	Name string
	Argv func(bypass bool) []string
}

// DefaultProviders returns the built-in ACP providers for agy and grok.
func DefaultProviders() map[string]Provider {
	return map[string]Provider{
		"agy": {
			Name: "agy",
			Argv: func(bypass bool) []string {
				if bypass {
					return []string{"agy", "acp", "--stdio", "--dangerously-skip-permissions"}
				}
				return []string{"agy", "acp", "--stdio"}
			},
		},
		"grok": {
			Name: "grok",
			Argv: func(bypass bool) []string {
				if bypass {
					return []string{"grok", "agent", "stdio", "--always-approve"}
				}
				return []string{"grok", "agent", "stdio"}
			},
		},
	}
}

// SessionRecord is lightweight persisted metadata for an active or recent ACP session.
type SessionRecord struct {
	Key            string `json:"key"`
	SessionID      string `json:"sessionId"`
	Agent          string `json:"agent"`
	Title          string `json:"title,omitempty"`
	Cwd            string `json:"cwd"`
	WorktreeBranch string `json:"worktreeBranch,omitempty"`
	Model          string `json:"model,omitempty"`
	Effort         string `json:"effort,omitempty"`
	Mode           string `json:"mode,omitempty"`
	Bypass         bool   `json:"bypass,omitempty"`
	State          string `json:"state"`
	CreatedAt      string `json:"createdAt"`
	UpdatedAt      string `json:"updatedAt"`
}

// Manager owns all live ACP sessions, provider lookup, debounced change
// notifications, and lightweight metadata persistence in acp.json.
type Manager struct {
	providers  map[string]Provider
	onChange   func(chatKey string)
	mcpBuilder func(chatKey, dir string) []MCPServer
	debounce   time.Duration
	statePath  string

	mu       sync.Mutex
	sessions map[string]*Session
	records  map[string]SessionRecord

	notifyMu     sync.Mutex
	notifyClosed bool
	timers       map[string]*time.Timer
	notifyWG     sync.WaitGroup
	persistMu    sync.Mutex
}

// NewManager creates a Manager with the built-in providers (agy, grok).
// mcpBuilder runs before session/new (chatKey is empty until sessionId exists).
func NewManager(onChange func(chatKey string), mcpBuilder func(chatKey, dir string) []MCPServer) *Manager {
	return NewManagerWithProviders(DefaultProviders(), onChange, mcpBuilder)
}

// NewManagerWithProviders creates a Manager with a custom provider map.
func NewManagerWithProviders(providers map[string]Provider, onChange func(chatKey string), mcpBuilder func(chatKey, dir string) []MCPServer) *Manager {
	copied := make(map[string]Provider, len(providers))
	maps.Copy(copied, providers)
	m := &Manager{
		providers: copied, onChange: onChange, mcpBuilder: mcpBuilder,
		debounce: defaultNotifyDebounce, statePath: filepath.Join(store.StateDir(), "acp.json"),
		sessions: map[string]*Session{}, records: map[string]SessionRecord{}, timers: map[string]*time.Timer{},
	}
	m.loadRecords()
	return m
}

// Supports reports whether agent has a registered ACP provider.
func (m *Manager) Supports(agent string) bool { _, ok := m.providers[agent]; return ok }

// Create spawns an ACP subprocess, runs initialize and session/new, registers
// the live session, and persists metadata.
func (m *Manager) Create(ctx context.Context, agent, dir string, bypass bool, worktreeBranch string) (*Snapshot, error) {
	argv, err := m.resolveArgv(agent, bypass)
	if err != nil {
		return nil, err
	}
	sess := newSession(agent, dir, bypass, worktreeBranch, m.notify, m.onSessionExit)
	client, err := StartClient(dir, argv, ClientHandlers{
		OnNotify: sess.handleNotify, OnRequest: sess.handleRequest, OnExit: sess.handleExit,
	})
	if err != nil {
		return nil, err
	}
	sess.setClient(client)

	created, err := m.openSession(ctx, client, dir)
	if err != nil {
		_ = client.Close()
		return nil, err
	}
	snap := sess.attachNewSession(created)
	m.mu.Lock()
	m.sessions[snap.Key] = sess
	m.records[snap.Key] = recordFromSnapshot(snap, sess.createdAt.UTC().Format(time.RFC3339))
	recs := m.snapshotRecordsLocked()
	m.mu.Unlock()

	m.saveRecords(recs)
	m.notify(snap.Key)
	return &snap, nil
}

func (m *Manager) resolveArgv(agent string, bypass bool) ([]string, error) {
	prov, ok := m.providers[agent]
	if !ok {
		return nil, fmt.Errorf("unsupported ACP agent %q", agent)
	}
	if prov.Argv == nil {
		return nil, fmt.Errorf("ACP provider %q has no argv builder", agent)
	}
	argv := prov.Argv(bypass)
	if len(argv) == 0 {
		return nil, fmt.Errorf("ACP provider %q returned empty argv", agent)
	}
	return argv, nil
}

func (m *Manager) openSession(ctx context.Context, client *Client, dir string) (NewSessionResult, error) {
	var initRes InitializeResult
	initParams := InitializeParams{
		ProtocolVersion:    ProtocolVersion,
		ClientCapabilities: ClientCapabilities{},
		ClientInfo:         ClientInfo{Name: clientName, Version: clientVersion},
	}
	if err := client.Call(ctx, MethodInitialize, initParams, &initRes); err != nil {
		return NewSessionResult{}, fmt.Errorf("acp initialize: %w", err)
	}
	var servers []MCPServer
	if m.mcpBuilder != nil {
		servers = m.mcpBuilder("", dir)
	}
	if servers == nil {
		servers = []MCPServer{}
	}
	var created NewSessionResult
	if err := client.Call(ctx, MethodSessionNew, NewSessionParams{Cwd: dir, MCPServers: servers}, &created); err != nil {
		return NewSessionResult{}, fmt.Errorf("acp session/new: %w", err)
	}
	if created.SessionID == "" {
		return NewSessionResult{}, errors.New("acp session/new returned empty sessionId")
	}
	return created, nil
}

// List returns immutable snapshots for all managed sessions, newest activity first.
func (m *Manager) List() []Snapshot {
	m.mu.Lock()
	list := make([]*Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		list = append(list, s)
	}
	m.mu.Unlock()

	snaps := make([]Snapshot, 0, len(list))
	for _, s := range list {
		snaps = append(snaps, s.State())
	}
	sort.Slice(snaps, func(i, j int) bool {
		if snaps[i].LastActivity != snaps[j].LastActivity {
			return snaps[i].LastActivity > snaps[j].LastActivity
		}
		return snaps[i].Key < snaps[j].Key
	})
	return snaps
}

// Get looks up a live session by its chat key ("acp:<sessionId>").
func (m *Manager) Get(key string) (*Session, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[key]
	return s, ok
}

// Messages returns deep-copied messages and revision counter for key.
func (m *Manager) Messages(key string) ([]transcript.Message, int64, bool) {
	s, ok := m.Get(key)
	if !ok {
		return nil, 0, false
	}
	msgs, rev := s.Messages()
	return msgs, rev, true
}

// Stop terminates one session, removes it from active sessions, and updates acp.json.
func (m *Manager) Stop(key string) error {
	m.mu.Lock()
	sess, ok := m.sessions[key]
	if !ok {
		m.mu.Unlock()
		return ErrNotFound
	}
	delete(m.sessions, key)
	m.mu.Unlock()

	snap := sess.State()
	err := sess.Close()
	snap.State, snap.LastActivity = "stopped", time.Now().UTC().Format(time.RFC3339)

	m.mu.Lock()
	createdAt := firstNonEmpty(m.records[key].CreatedAt, sess.createdAt.UTC().Format(time.RFC3339))
	m.records[key] = recordFromSnapshot(snap, createdAt)
	recs := m.snapshotRecordsLocked()
	m.mu.Unlock()

	m.saveRecords(recs)
	m.notify(key)
	return err
}

// Shutdown stops all sessions and cancels pending notification timers.
func (m *Manager) Shutdown() {
	m.stopNotify()
	m.mu.Lock()
	sessions := make([]*Session, 0, len(m.sessions))
	now := time.Now().UTC().Format(time.RFC3339)
	for key, s := range m.sessions {
		sessions = append(sessions, s)
		rec := m.records[key]
		rec.State, rec.UpdatedAt = "stopped", now
		m.records[key] = rec
	}
	m.sessions = map[string]*Session{}
	recs := m.snapshotRecordsLocked()
	m.mu.Unlock()

	var wg sync.WaitGroup
	for _, s := range sessions {
		wg.Add(1)
		go func(sess *Session) { defer wg.Done(); _ = sess.Close() }(s)
	}
	wg.Wait()
	m.saveRecords(recs)
}

// Recent returns persisted metadata for active and recent ACP sessions.
func (m *Manager) Recent() []SessionRecord {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.snapshotRecordsLocked()
}

func (m *Manager) onSessionExit(key string, _ error) {
	m.mu.Lock()
	sess, ok := m.sessions[key]
	createdAt := m.records[key].CreatedAt
	m.mu.Unlock()
	if !ok {
		return
	}
	snap := sess.State()
	m.mu.Lock()
	m.records[key] = recordFromSnapshot(snap, firstNonEmpty(createdAt, sess.createdAt.UTC().Format(time.RFC3339)))
	recs := m.snapshotRecordsLocked()
	m.mu.Unlock()
	m.saveRecords(recs)
}

func (m *Manager) notify(key string) {
	if m.onChange == nil || key == "" {
		return
	}
	m.notifyMu.Lock()
	defer m.notifyMu.Unlock()
	if m.notifyClosed {
		return
	}
	if _, armed := m.timers[key]; armed {
		return
	}
	m.timers[key] = time.AfterFunc(m.debounce, func() {
		m.notifyMu.Lock()
		delete(m.timers, key)
		closed := m.notifyClosed
		if !closed {
			m.notifyWG.Add(1)
		}
		m.notifyMu.Unlock()
		if closed {
			return
		}
		defer m.notifyWG.Done()
		m.onChange(key)
	})
}

func (m *Manager) stopNotify() {
	m.notifyMu.Lock()
	m.notifyClosed = true
	for k, t := range m.timers {
		t.Stop()
		delete(m.timers, k)
	}
	m.notifyMu.Unlock()
	m.notifyWG.Wait()
}

func (m *Manager) loadRecords() {
	data, err := os.ReadFile(m.statePath)
	if errors.Is(err, fs.ErrNotExist) || err != nil {
		return
	}
	var list []SessionRecord
	if json.Unmarshal(data, &list) != nil {
		return
	}
	for _, r := range list {
		if r.Key == "" {
			continue
		}
		if r.State != "stopped" && r.State != "error" {
			r.State = "stopped"
		}
		m.records[r.Key] = r
	}
}

func (m *Manager) snapshotRecordsLocked() []SessionRecord {
	list := make([]SessionRecord, 0, len(m.records))
	for _, r := range m.records {
		list = append(list, r)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].UpdatedAt != list[j].UpdatedAt {
			return list[i].UpdatedAt > list[j].UpdatedAt
		}
		return list[i].Key < list[j].Key
	})
	if len(list) > maxPersistedRecords {
		list = list[:maxPersistedRecords]
	}
	return list
}

func (m *Manager) saveRecords(list []SessionRecord) {
	m.persistMu.Lock()
	defer m.persistMu.Unlock()
	_ = store.WriteJSON(m.statePath, list)
}

func recordFromSnapshot(s Snapshot, createdAt string) SessionRecord {
	return SessionRecord{
		Key: s.Key, SessionID: s.SessionID, Agent: s.Agent, Title: s.Title,
		Cwd: s.Cwd, WorktreeBranch: s.WorktreeBranch, Model: s.Model, Effort: s.Effort,
		Mode: s.Mode, Bypass: s.Bypass, State: s.State, CreatedAt: createdAt, UpdatedAt: s.LastActivity,
	}
}
