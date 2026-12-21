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
					return []string{"grok", "agent", "--always-approve", "stdio"}
				}
				return []string{"grok", "agent", "stdio"}
			},
		},
	}
}

// SessionRecord is persisted metadata for an active, dormant, or stopped ACP session.
type SessionRecord struct {
	Key            string         `json:"key"`
	SessionID      string         `json:"sessionId"`
	Agent          string         `json:"agent"`
	Title          string         `json:"title,omitempty"`
	Cwd            string         `json:"cwd"`
	WorktreeBranch string         `json:"worktreeBranch,omitempty"`
	Model          string         `json:"model,omitempty"`
	Effort         string         `json:"effort,omitempty"`
	Mode           string         `json:"mode,omitempty"`
	Bypass         bool           `json:"bypass,omitempty"`
	State          string         `json:"state"`
	Preview        string         `json:"preview,omitempty"`
	Size           int64          `json:"size,omitempty"`
	ConfigOptions  []ConfigOption `json:"configOptions,omitempty"`
	Models         *ModelsState   `json:"models,omitempty"`
	Modes          *ModesState    `json:"modes,omitempty"`
	CreatedAt      string         `json:"createdAt"`
	UpdatedAt      string         `json:"updatedAt"`
}

// Manager owns all live ACP sessions, dormant session recovery, provider lookup,
// debounced change notifications, and metadata/history persistence.
type Manager struct {
	providers  map[string]Provider
	onChange   func(chatKey string)
	mcpBuilder func(chatKey, dir string) []MCPServer
	debounce   time.Duration
	statePath  string
	historyDir string

	mu       sync.Mutex
	sessions map[string]*Session
	records  map[string]SessionRecord
	resuming map[string]chan struct{}

	notifyMu     sync.Mutex
	notifyClosed bool
	timers       map[string]*time.Timer
	notifyWG     sync.WaitGroup
	persistMu    sync.Mutex
}

// NewManager creates a Manager with the built-in providers (agy, grok).
func NewManager(onChange func(chatKey string), mcpBuilder func(chatKey, dir string) []MCPServer) *Manager {
	return NewManagerWithProviders(DefaultProviders(), onChange, mcpBuilder)
}

// NewManagerWithProviders creates a Manager with a custom provider map.
func NewManagerWithProviders(providers map[string]Provider, onChange func(chatKey string), mcpBuilder func(chatKey, dir string) []MCPServer) *Manager {
	copied := make(map[string]Provider, len(providers))
	maps.Copy(copied, providers)
	stateDir := store.StateDir()
	m := &Manager{
		providers: copied, onChange: onChange, mcpBuilder: mcpBuilder,
		debounce: defaultNotifyDebounce,
		statePath: filepath.Join(stateDir, "acp.json"),
		historyDir: filepath.Join(stateDir, "acp-history"),
		sessions: map[string]*Session{}, records: map[string]SessionRecord{},
		resuming: map[string]chan struct{}{}, timers: map[string]*time.Timer{},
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

// GetOrResume returns a live session for key, or lazily spawns and resumes a
// dormant session via session/load -> session/resume -> session/new fallback.
func (m *Manager) GetOrResume(ctx context.Context, key string) (*Session, error) {
	for {
		m.mu.Lock()
		if sess, ok := m.sessions[key]; ok && !sess.isClosed() {
			m.mu.Unlock()
			return sess, nil
		}
		if waitCh, busy := m.resuming[key]; busy {
			m.mu.Unlock()
			select {
			case <-waitCh:
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		rec, ok := m.records[key]
		if !ok || rec.State == "stopped" {
			m.mu.Unlock()
			return nil, ErrNotFound
		}
		waitCh := make(chan struct{})
		m.resuming[key] = waitCh
		m.mu.Unlock()

		sess, err := m.resumeRecord(ctx, rec)

		m.mu.Lock()
		delete(m.resuming, key)
		close(waitCh)
		m.mu.Unlock()
		return sess, err
	}
}

func (m *Manager) resumeRecord(ctx context.Context, rec SessionRecord) (*Session, error) {
	argv, err := m.resolveArgv(rec.Agent, rec.Bypass)
	if err != nil {
		return nil, err
	}
	savedMsgs, savedRev := m.readHistoryFile(rec.Key)

	sess := newSession(rec.Agent, rec.Cwd, rec.Bypass, rec.WorktreeBranch, m.notify, m.onSessionExit)
	sess.restoreRecordMeta(rec)
	client, err := StartClient(rec.Cwd, argv, ClientHandlers{
		OnNotify: sess.handleNotify, OnRequest: sess.handleRequest, OnExit: sess.handleExit,
	})
	if err != nil {
		return nil, err
	}
	sess.setClient(client)

	res, err := m.openResumedSession(ctx, client, sess, rec)
	if err != nil {
		_ = client.Close()
		return nil, err
	}
	sess.finalizeResumeHistory(savedMsgs, savedRev)
	snap := sess.attachSession(rec.Key, res)

	m.mu.Lock()
	if m.records[rec.Key].State == "stopped" { // stopped while it was starting
		m.mu.Unlock()
		_ = sess.Close()
		return nil, ErrNotFound
	}
	m.sessions[rec.Key] = sess
	createdAt := firstNonEmpty(rec.CreatedAt, sess.createdAt.UTC().Format(time.RFC3339))
	m.records[rec.Key] = recordFromSnapshot(snap, createdAt)
	recs := m.snapshotRecordsLocked()
	m.mu.Unlock()

	m.saveSessionHistory(rec.Key, sess)
	m.saveRecords(recs)
	m.notify(rec.Key)
	return sess, nil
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

func (m *Manager) initializeClient(ctx context.Context, client *Client) (InitializeResult, error) {
	var initRes InitializeResult
	initParams := InitializeParams{
		ProtocolVersion:    ProtocolVersion,
		ClientCapabilities: ClientCapabilities{},
		ClientInfo:         ClientInfo{Name: clientName, Version: clientVersion},
	}
	if err := client.Call(ctx, MethodInitialize, initParams, &initRes); err != nil {
		return InitializeResult{}, fmt.Errorf("acp initialize: %w", err)
	}
	return initRes, nil
}

func isAuthRequired(err error) bool {
	var rpcErr *RPCError
	return errors.As(err, &rpcErr) && rpcErr.Code == RPCAuthRequired
}

func (m *Manager) authenticateForRetry(ctx context.Context, client *Client, initRes InitializeResult, callErr error) (bool, error) {
	if !isAuthRequired(callErr) {
		return false, nil
	}
	methodID := ""
	for _, am := range initRes.AuthMethods {
		if am.ID != "" {
			methodID = am.ID
			break
		}
	}
	if methodID == "" {
		return false, nil
	}
	if err := client.Call(ctx, MethodAuthenticate, AuthenticateParams{MethodID: methodID}, nil); err != nil {
		return true, fmt.Errorf("acp authenticate (%s): %w", methodID, err)
	}
	return true, nil
}

func (m *Manager) mcpServersFor(chatKey, dir string) []MCPServer {
	var servers []MCPServer
	if m.mcpBuilder != nil {
		servers = m.mcpBuilder(chatKey, dir)
	}
	if servers == nil {
		servers = []MCPServer{}
	}
	return servers
}

func (m *Manager) openSession(ctx context.Context, client *Client, dir string) (NewSessionResult, error) {
	initRes, err := m.initializeClient(ctx, client)
	if err != nil {
		return NewSessionResult{}, err
	}
	params := NewSessionParams{Cwd: dir, MCPServers: m.mcpServersFor("", dir)}
	var created NewSessionResult
	if err := client.Call(ctx, MethodSessionNew, params, &created); err != nil {
		authed, aerr := m.authenticateForRetry(ctx, client, initRes, err)
		if aerr != nil {
			return NewSessionResult{}, aerr
		}
		if !authed {
			return NewSessionResult{}, fmt.Errorf("acp session/new: %w", err)
		}
		if err := client.Call(ctx, MethodSessionNew, params, &created); err != nil {
			return NewSessionResult{}, fmt.Errorf("acp session/new: %w", err)
		}
	}
	if created.SessionID == "" {
		return NewSessionResult{}, errors.New("acp session/new returned empty sessionId")
	}
	return created, nil
}

func (m *Manager) openResumedSession(ctx context.Context, client *Client, sess *Session, rec SessionRecord) (NewSessionResult, error) {
	initRes, err := m.initializeClient(ctx, client)
	if err != nil {
		return NewSessionResult{}, err
	}
	servers := m.mcpServersFor(rec.Key, rec.Cwd)
	authed := false
	callWithAuth := func(method string, params, out any) error {
		err := client.Call(ctx, method, params, out)
		if err == nil || authed {
			return err
		}
		didAuth, aerr := m.authenticateForRetry(ctx, client, initRes, err)
		if aerr != nil {
			return aerr
		}
		if !didAuth {
			return err
		}
		authed = true
		return client.Call(ctx, method, params, out)
	}
	if rec.SessionID != "" {
		var loaded NewSessionResult
		err := callWithAuth(MethodSessionLoad, LoadSessionParams{
			SessionID: rec.SessionID, Cwd: rec.Cwd, MCPServers: servers,
		}, &loaded)
		if err == nil {
			if loaded.SessionID == "" {
				loaded.SessionID = rec.SessionID
			}
			return loaded, nil
		}
		if ctx.Err() != nil {
			return NewSessionResult{}, ctx.Err()
		}
		sess.clearReplayedMessages()

		var resumed NewSessionResult
		err = callWithAuth(MethodSessionResume, ResumeSessionParams{
			SessionID: rec.SessionID, Cwd: rec.Cwd, MCPServers: servers,
		}, &resumed)
		if err == nil {
			if resumed.SessionID == "" {
				resumed.SessionID = rec.SessionID
			}
			return resumed, nil
		}
		if ctx.Err() != nil {
			return NewSessionResult{}, ctx.Err()
		}
		sess.clearReplayedMessages()
	}

	var created NewSessionResult
	if err := callWithAuth(MethodSessionNew, NewSessionParams{Cwd: rec.Cwd, MCPServers: servers}, &created); err != nil {
		return NewSessionResult{}, fmt.Errorf("acp session/new fallback: %w", err)
	}
	if created.SessionID == "" {
		return NewSessionResult{}, errors.New("acp session/new returned empty sessionId")
	}
	return created, nil
}

// List returns immutable snapshots for all live and dormant managed sessions,
// newest activity first. Explicitly stopped sessions are excluded.
func (m *Manager) List() []Snapshot {
	m.mu.Lock()
	live := make([]*Session, 0, len(m.sessions))
	liveKeys := make(map[string]bool, len(m.sessions))
	for key, s := range m.sessions {
		live = append(live, s)
		liveKeys[key] = true
	}
	dormant := make([]SessionRecord, 0, len(m.records))
	for key, rec := range m.records {
		if !liveKeys[key] && rec.State != "stopped" {
			dormant = append(dormant, rec)
		}
	}
	m.mu.Unlock()

	snaps := make([]Snapshot, 0, len(live)+len(dormant))
	for _, s := range live {
		snaps = append(snaps, s.State())
	}
	for _, rec := range dormant {
		snaps = append(snaps, snapshotFromRecord(rec))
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

// Snapshot returns an immutable view for either a live or dormant session
// without spawning a child process.
func (m *Manager) Snapshot(key string) (Snapshot, bool) {
	m.mu.Lock()
	if s, ok := m.sessions[key]; ok {
		m.mu.Unlock()
		return s.State(), true
	}
	rec, ok := m.records[key]
	m.mu.Unlock()
	if !ok || rec.State == "stopped" {
		return Snapshot{}, false
	}
	return snapshotFromRecord(rec), true
}

// Messages returns deep-copied messages and revision counter for key, reading
// disk passively for dormant sessions without spawning a subprocess.
func (m *Manager) Messages(key string) ([]transcript.Message, int64, bool) {
	if s, ok := m.Get(key); ok {
		msgs, rev := s.Messages()
		return msgs, rev, true
	}
	m.mu.Lock()
	rec, ok := m.records[key]
	m.mu.Unlock()
	if !ok || rec.State == "stopped" {
		return nil, 0, false
	}
	msgs, rev := m.readHistoryFile(key)
	if rec.Size > rev {
		rev = rec.Size
	}
	return msgs, rev, true
}

// TakeDelta returns and clears pending message deltas for a live session.
func (m *Manager) TakeDelta(key string) *MessageDelta {
	s, ok := m.Get(key)
	if !ok {
		return nil
	}
	return s.TakeDelta()
}

// Stop terminates a live or dormant session, removes its persisted history, and
// records it as stopped in acp.json.
func (m *Manager) Stop(key string) error {
	m.mu.Lock()
	sess, live := m.sessions[key]
	rec, hasRec := m.records[key]
	if !live && (!hasRec || rec.State == "stopped") {
		m.mu.Unlock()
		return ErrNotFound
	}
	if live {
		delete(m.sessions, key)
	}
	// Stopped from here on: closing takes a moment, and a queued message or a
	// resume already under way must not start it again meanwhile.
	stopping := rec
	stopping.State = "stopped"
	m.records[key] = stopping
	m.mu.Unlock()

	var err error
	var snap Snapshot
	var createdAt string
	if live {
		snap = sess.State()
		err = sess.Close()
		snap.State, snap.LastActivity = "stopped", time.Now().UTC().Format(time.RFC3339)
		createdAt = firstNonEmpty(rec.CreatedAt, sess.createdAt.UTC().Format(time.RFC3339))
	} else {
		snap = snapshotFromRecord(rec)
		snap.State, snap.Dormant, snap.LastActivity = "stopped", false, time.Now().UTC().Format(time.RFC3339)
		createdAt = rec.CreatedAt
	}

	m.mu.Lock()
	m.records[key] = recordFromSnapshot(snap, createdAt)
	recs := m.snapshotRecordsLocked()
	m.mu.Unlock()

	m.deleteHistoryFile(key)
	m.saveRecords(recs)
	m.notify(key)
	return err
}

// Shutdown persists all active session histories, marks them dormant for lazy
// resume on the next startup, stops child processes, and drains timers.
func (m *Manager) Shutdown() {
	m.stopNotify()
	m.mu.Lock()
	type closingEntry struct {
		key  string
		sess *Session
	}
	entries := make([]closingEntry, 0, len(m.sessions))
	for key, s := range m.sessions {
		entries = append(entries, closingEntry{key: key, sess: s})
	}
	m.sessions = map[string]*Session{}
	m.mu.Unlock()

	now := time.Now().UTC().Format(time.RFC3339)
	for _, entry := range entries {
		m.saveSessionHistory(entry.key, entry.sess)
		snap := entry.sess.State()
		snap.State, snap.LastActivity = "dormant", firstNonEmpty(snap.LastActivity, now)
		m.mu.Lock()
		createdAt := firstNonEmpty(m.records[entry.key].CreatedAt, entry.sess.createdAt.UTC().Format(time.RFC3339))
		m.records[entry.key] = recordFromSnapshot(snap, createdAt)
		m.mu.Unlock()
	}

	m.mu.Lock()
	recs := m.snapshotRecordsLocked()
	m.mu.Unlock()

	var wg sync.WaitGroup
	for _, entry := range entries {
		wg.Add(1)
		go func(sess *Session) { defer wg.Done(); _ = sess.Close() }(entry.sess)
	}
	wg.Wait()
	m.saveRecords(recs)
}

// Recent returns persisted metadata for active, dormant, and stopped ACP sessions.
func (m *Manager) Recent() []SessionRecord {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.snapshotRecordsLocked()
}

func (m *Manager) onSessionExit(key string, _ error) {
	m.persistSession(key)
}

func (m *Manager) persistSession(key string) {
	m.mu.Lock()
	sess, ok := m.sessions[key]
	createdAt := m.records[key].CreatedAt
	m.mu.Unlock()
	if !ok {
		return
	}
	m.saveSessionHistory(key, sess)
	snap := sess.State()
	rec := recordFromSnapshot(snap, firstNonEmpty(createdAt, sess.createdAt.UTC().Format(time.RFC3339)))

	m.mu.Lock()
	if cur, stillLive := m.sessions[key]; stillLive && cur == sess {
		m.records[key] = rec
		recs := m.snapshotRecordsLocked()
		m.mu.Unlock()
		m.saveRecords(recs)
		return
	}
	m.mu.Unlock()
}

func (m *Manager) notify(key string) {
	if key == "" {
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
		m.persistSession(key)
		if m.onChange != nil {
			m.onChange(key)
		}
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
		if r.State != "stopped" {
			r.State = "dormant"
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

func (m *Manager) saveSessionHistory(key string, sess *Session) {
	hf, needed := sess.pendingHistorySave()
	if !needed {
		return
	}
	m.persistMu.Lock()
	err := saveHistory(m.historyPath(key), hf)
	m.persistMu.Unlock()
	if err == nil {
		sess.markHistorySaved(hf.Revision)
	}
}

func (m *Manager) readHistoryFile(key string) ([]transcript.Message, int64) {
	m.persistMu.Lock()
	hf, ok := loadHistory(m.historyPath(key))
	m.persistMu.Unlock()
	if !ok {
		return nil, 0
	}
	return hf.Messages, hf.Revision
}

func (m *Manager) deleteHistoryFile(key string) {
	m.persistMu.Lock()
	removeHistory(m.historyPath(key))
	m.persistMu.Unlock()
}

func recordFromSnapshot(s Snapshot, createdAt string) SessionRecord {
	return SessionRecord{
		Key: s.Key, SessionID: s.SessionID, Agent: s.Agent, Title: s.Title,
		Cwd: s.Cwd, WorktreeBranch: s.WorktreeBranch, Model: s.Model, Effort: s.Effort,
		Mode: s.Mode, Bypass: s.Bypass, State: s.State, Preview: s.Preview, Size: s.Size,
		ConfigOptions: cloneConfigOptions(s.ConfigOptions),
		Models:        cloneModels(s.Models), Modes: cloneModes(s.Modes),
		CreatedAt: createdAt, UpdatedAt: s.LastActivity,
	}
}

func snapshotFromRecord(r SessionRecord) Snapshot {
	title := r.Title
	if title == "" && r.Cwd != "" {
		title = filepath.Base(r.Cwd)
	}
	return Snapshot{
		Key: r.Key, SessionID: r.SessionID, Agent: r.Agent, Title: title,
		Project: filepath.Base(r.Cwd), Cwd: r.Cwd, WorktreeBranch: r.WorktreeBranch,
		State: "idle", Dormant: true, LastActivity: firstNonEmpty(r.UpdatedAt, r.CreatedAt),
		Model: r.Model, Effort: r.Effort, Mode: r.Mode, Bypass: r.Bypass,
		Preview: r.Preview, Size: r.Size,
		ConfigOptions: cloneConfigOptions(r.ConfigOptions),
		Models:        cloneModels(r.Models), Modes: cloneModes(r.Modes),
	}
}
