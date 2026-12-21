package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"agentdesk/internal/screen"
	"agentdesk/internal/store"
	"agentdesk/internal/transcript"
)

const rpcBadParams = -32602

// Snapshot is an immutable point-in-time view of an ACP session.
type Snapshot struct {
	Key            string         `json:"key"`
	SessionID      string         `json:"sessionId"`
	Agent          string         `json:"agent"`
	Title          string         `json:"title"`
	Project        string         `json:"project"`
	Cwd            string         `json:"cwd"`
	WorktreeBranch string         `json:"worktreeBranch,omitempty"`
	State          string         `json:"state"`
	LastActivity   string         `json:"lastActivity"`
	Model          string         `json:"model"`
	Effort         string         `json:"effort"`
	Mode           string         `json:"mode"`
	Bypass         bool           `json:"bypass,omitempty"`
	Preview        string         `json:"preview"`
	Size           int64          `json:"size"`
	Prompt         *screen.Prompt `json:"prompt,omitempty"`
	ContextPct     *int           `json:"contextPct,omitempty"`
	UsedTokens     int64          `json:"usedTokens,omitempty"`
	ContextSize    int64          `json:"contextSize,omitempty"`
	ConfigOptions  []ConfigOption `json:"configOptions,omitempty"`
	Models         *ModelsState   `json:"models,omitempty"`
	Modes          *ModesState    `json:"modes,omitempty"`
	Commands       []store.Slash  `json:"commands,omitempty"`
	Error          string         `json:"error,omitempty"`
	Dormant        bool           `json:"dormant,omitempty"`
}

// MessageDelta describes the modified tail of a session's messages since the
// previous TakeDelta call, enabling incremental SSE updates without full reloads.
type MessageDelta struct {
	Key      string
	BaseRev  int64
	Size     int64
	From     int
	Total    int
	Messages []transcript.Message
}

type toolPos struct{ msgIdx, toolIdx int }

type pendingPermission struct {
	prompt  *screen.Prompt
	optIDs  []string
	replyCh chan PermissionOutcome
}

// Session manages one live ACP stdio conversation and its accumulated state.
type Session struct {
	agent, cwd, worktreeBranch string
	bypass                     bool
	onChange                   func(string)
	onExit                     func(string, error)
	ctx                        context.Context
	cancel                     context.CancelFunc
	wg                         sync.WaitGroup

	mu                      sync.Mutex
	client                  *Client
	key, sessionID          string
	state, title, lastErr   string
	createdAt, lastActivity time.Time
	messages                []transcript.Message
	revision                int64
	dirtyFrom               int
	dirtyBaseRev            int64
	savedRev                int64
	toolIndex               map[string]toolPos
	configOptions           []ConfigOption
	models                  *ModelsState
	modes                   *ModesState
	model, effort, mode     string
	commands                []store.Slash
	usedTokens, contextSize int64
	hasUsage                bool
	pendingPerm             *pendingPermission
	turnActive, closed      bool
	stopped                 bool // the person closed it (Close), so nothing else sets its state
}

func newSession(agent, cwd string, bypass bool, worktreeBranch string, onChange func(string), onExit func(string, error)) *Session {
	now := time.Now().UTC()
	ctx, cancel := context.WithCancel(context.Background())
	mode := ""
	if bypass {
		mode = "bypassPermissions"
	}
	return &Session{
		agent: agent, cwd: cwd, bypass: bypass, worktreeBranch: worktreeBranch,
		onChange: onChange, onExit: onExit, ctx: ctx, cancel: cancel,
		state: "idle", mode: mode, createdAt: now, lastActivity: now,
		dirtyFrom: -1, toolIndex: map[string]toolPos{},
	}
}

func (s *Session) setClient(c *Client) {
	s.mu.Lock()
	s.client = c
	s.mu.Unlock()
}

func (s *Session) attachNewSession(res NewSessionResult) Snapshot {
	return s.attachSession("", res)
}

func (s *Session) attachSession(stableKey string, res NewSessionResult) Snapshot {
	s.mu.Lock()
	if res.SessionID != "" {
		s.sessionID = res.SessionID
	}
	if stableKey != "" {
		s.key = stableKey
	} else if s.key == "" && s.sessionID != "" {
		s.key = "acp:" + s.sessionID
	}
	if res.Models != nil {
		s.models = cloneModels(res.Models)
		if s.model == "" {
			s.model = res.Models.CurrentModelID
		}
	}
	if res.Modes != nil {
		s.modes = cloneModes(res.Modes)
		if res.Modes.CurrentModeID != "" {
			s.mode = modeFromACP(res.Modes.CurrentModeID)
		}
	}
	if len(res.ConfigOptions) > 0 {
		s.configOptions = cloneConfigOptions(res.ConfigOptions)
	}
	s.syncFromConfigLocked()
	if s.mode == "" && s.bypass {
		s.mode = "bypassPermissions"
	}
	s.lastActivity = time.Now().UTC()
	snap := s.snapshotLocked()
	s.mu.Unlock()
	return snap
}

func (s *Session) restoreRecordMeta(rec SessionRecord) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessionID = rec.SessionID
	if rec.Title != "" && s.title == "" {
		s.title = rec.Title
	}
	if rec.Model != "" && s.model == "" {
		s.model = rec.Model
	}
	if rec.Effort != "" && s.effort == "" {
		s.effort = rec.Effort
	}
	if rec.Mode != "" && s.mode == "" {
		s.mode = rec.Mode
	}
	if len(rec.ConfigOptions) > 0 && len(s.configOptions) == 0 {
		s.configOptions = cloneConfigOptions(rec.ConfigOptions)
	}
	if rec.Models != nil && s.models == nil {
		s.models = cloneModels(rec.Models)
	}
	if rec.Modes != nil && s.modes == nil {
		s.modes = cloneModes(rec.Modes)
	}
	if t, err := time.Parse(time.RFC3339, rec.CreatedAt); err == nil && !t.IsZero() {
		s.createdAt = t
	}
}

func (s *Session) clearReplayedMessages() {
	s.mu.Lock()
	s.messages = nil
	s.revision = 0
	s.dirtyFrom = -1
	s.toolIndex = map[string]toolPos{}
	s.mu.Unlock()
}

func (s *Session) finalizeResumeHistory(saved []transcript.Message, savedRev int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.messages) == 0 && len(saved) > 0 {
		s.messages = cloneMessages(saved)
		s.revision = savedRev
		s.savedRev = savedRev
		s.rebuildToolIndexLocked()
	} else if len(s.messages) > 0 {
		if s.revision <= savedRev {
			s.revision = savedRev + 1
		}
		s.savedRev = 0
	} else {
		s.revision = savedRev
		s.savedRev = savedRev
	}
	s.dirtyFrom = -1
}

func (s *Session) rebuildToolIndexLocked() {
	s.toolIndex = map[string]toolPos{}
	for i, m := range s.messages {
		if m.Kind != transcript.KindTool {
			continue
		}
		for j, t := range m.Tools {
			if t.ID != "" {
				s.toolIndex[t.ID] = toolPos{msgIdx: i, toolIdx: j}
			}
		}
	}
}

func (s *Session) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

// TakeDelta returns and clears the modified message tail since the last call.
func (s *Session) TakeDelta() *MessageDelta {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dirtyFrom < 0 || s.dirtyFrom > len(s.messages) {
		s.dirtyFrom = -1
		return nil
	}
	d := MessageDelta{
		Key:      s.key,
		BaseRev:  s.dirtyBaseRev,
		Size:     s.revision,
		From:     s.dirtyFrom,
		Total:    len(s.messages),
		Messages: cloneMessages(s.messages[s.dirtyFrom:]),
	}
	s.dirtyFrom = -1
	return &d
}

func (s *Session) pendingHistorySave() (HistoryFile, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.revision == s.savedRev {
		return HistoryFile{}, false
	}
	return HistoryFile{
		SessionID: s.sessionID,
		Revision:  s.revision,
		Messages:  cloneMessages(s.messages),
	}, true
}

func (s *Session) markHistorySaved(rev int64) {
	s.mu.Lock()
	if rev > s.savedRev {
		s.savedRev = rev
	}
	s.mu.Unlock()
}

func (s *Session) markDirtyLocked(idx int) {
	if s.dirtyFrom < 0 {
		s.dirtyFrom = idx
		s.dirtyBaseRev = s.revision
	} else if idx < s.dirtyFrom {
		s.dirtyFrom = idx
	}
}

func (s *Session) Key() string       { s.mu.Lock(); defer s.mu.Unlock(); return s.key }
func (s *Session) SessionID() string { s.mu.Lock(); defer s.mu.Unlock(); return s.sessionID }
func (s *Session) Agent() string     { return s.agent }
func (s *Session) Cwd() string       { return s.cwd }

// State returns an immutable Snapshot of the session's current state,
// including any pending permission prompt.
func (s *Session) State() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshotLocked()
}

// ContextPct returns the context window fill percentage (0..100), or nil if unknown.
func (s *Session) ContextPct() *int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.contextPctLocked()
}

// Messages returns a deep copy of all accumulated messages and the revision counter.
func (s *Session) Messages() ([]transcript.Message, int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneMessages(s.messages), s.revision
}

// Commands returns the current slash commands reported by the ACP agent.
func (s *Session) Commands() []store.Slash {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]store.Slash(nil), s.commands...)
}

// Send starts a prompt turn asynchronously, transitioning working -> done or error.
func (s *Session) Send(text string) error {
	if strings.TrimSpace(text) == "" {
		return errors.New("prompt text is empty")
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errors.New("acp session is closed")
	}
	if s.turnActive {
		s.mu.Unlock()
		return errors.New("acp session is already busy")
	}
	now := time.Now().UTC()
	s.markDirtyLocked(len(s.messages))
	s.messages = append(s.messages, transcript.Message{Kind: transcript.KindUser, Text: text, TS: now.Format(time.RFC3339Nano)})
	s.revision++
	s.lastActivity = now
	s.state, s.lastErr, s.turnActive = "working", "", true
	client, sessionID := s.client, s.sessionID
	s.mu.Unlock()

	id, ch, err := client.sendRequest(MethodSessionPrompt, PromptParams{
		SessionID: sessionID,
		Prompt:    []ContentBlock{{Type: "text", Text: text}},
	})
	if err != nil {
		s.mu.Lock()
		s.turnActive = false
		if !s.stopped {
			s.state, s.lastErr = "error", err.Error()
		}
		s.mu.Unlock()
		s.notify()
		return err
	}

	s.notify()
	s.wg.Add(1)
	go s.awaitTurn(client, id, ch)
	return nil
}

func (s *Session) awaitTurn(client *Client, id int64, ch chan rpcOutcome) {
	defer s.wg.Done()
	var res PromptResult
	err := client.waitResponse(s.ctx, MethodSessionPrompt, id, ch, &res)

	s.mu.Lock()
	s.turnActive = false
	s.lastActivity = time.Now().UTC()
	s.cancelPendingPermLocked()
	switch {
	case s.stopped:
	case err != nil:
		s.state, s.lastErr = "error", err.Error()
	default:
		s.state = "done"
	}
	s.mu.Unlock()
	s.notify()
}

// Cancel sends session/cancel and unblocks any pending permission prompt.
func (s *Session) Cancel() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errors.New("acp session is closed")
	}
	s.cancelPendingPermLocked()
	if s.state == "blocked" {
		s.state = "working"
	}
	client, sessionID := s.client, s.sessionID
	s.mu.Unlock()

	s.notify()
	return client.Notify(MethodSessionCancel, CancelParams{SessionID: sessionID})
}

// Answer responds to a pending permission prompt using 1-based option index n.
func (s *Session) Answer(n int) error {
	s.mu.Lock()
	if s.pendingPerm == nil {
		s.mu.Unlock()
		return errors.New("no pending permission prompt")
	}
	if n < 1 || n > len(s.pendingPerm.optIDs) {
		count := len(s.pendingPerm.optIDs)
		s.mu.Unlock()
		return fmt.Errorf("option %d out of range (1..%d)", n, count)
	}
	perm := s.pendingPerm
	optID := perm.optIDs[n-1]
	s.pendingPerm, s.state, s.lastActivity = nil, "working", time.Now().UTC()
	sendOutcome(perm.replyCh, PermissionOutcome{Outcome: "selected", OptionID: optID})
	s.mu.Unlock()

	s.notify()
	return nil
}

// SetModel updates the session model via session/set_config_option or session/set_model.
func (s *Session) SetModel(ctx context.Context, modelID string) error {
	if strings.TrimSpace(modelID) == "" {
		return errors.New("model is empty")
	}
	client, sessionID, opt, hasOpt, err := s.settingTarget([]string{"model"}, []string{"model"})
	if err != nil {
		return err
	}
	if hasOpt {
		return s.setConfigOption(ctx, client, sessionID, opt.ID, modelID)
	}
	if err := client.Call(ctx, MethodSessionSetModel, SetModelParams{SessionID: sessionID, ModelID: modelID}, nil); err != nil {
		return err
	}
	s.mu.Lock()
	s.model = modelID
	if s.models != nil {
		s.models.CurrentModelID = modelID
	}
	s.mu.Unlock()
	s.notify()
	return nil
}

// SetEffort updates the session thought/effort level via session/set_config_option.
func (s *Session) SetEffort(ctx context.Context, effort string) error {
	if strings.TrimSpace(effort) == "" {
		return errors.New("effort is empty")
	}
	cats := []string{"thought_level", "reasoning_effort", "effort"}
	client, sessionID, opt, hasOpt, err := s.settingTarget(cats, cats)
	if err != nil {
		return err
	}
	if !hasOpt {
		return errors.New("this ACP session does not expose an effort config option")
	}
	return s.setConfigOption(ctx, client, sessionID, opt.ID, effort)
}

// SetMode updates the session permission mode via session/set_config_option or session/set_mode.
func (s *Session) SetMode(ctx context.Context, deskMode string) error {
	if strings.TrimSpace(deskMode) == "" {
		return errors.New("mode is empty")
	}
	client, sessionID, opt, hasOpt, err := s.settingTarget([]string{"mode"}, []string{"mode"})
	if err != nil {
		return err
	}
	acpMode := modeToACP(deskMode, s.availableModes(opt, hasOpt))
	if hasOpt {
		return s.setConfigOption(ctx, client, sessionID, opt.ID, acpMode)
	}
	if err := client.Call(ctx, MethodSessionSetMode, SetModeParams{SessionID: sessionID, ModeID: acpMode}, nil); err != nil {
		return err
	}
	s.mu.Lock()
	s.mode = modeFromACP(acpMode)
	if s.modes != nil {
		s.modes.CurrentModeID = acpMode
	}
	s.mu.Unlock()
	s.notify()
	return nil
}

// Close cancels any blocked prompt, shuts down the subprocess, and waits for turns.
func (s *Session) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed, s.stopped, s.state = true, true, "stopped"
	s.cancelPendingPermLocked()
	client := s.client
	s.mu.Unlock()

	s.cancel()
	if client != nil {
		_ = client.Close()
	}
	s.wg.Wait()
	s.notify()
	return nil
}

func (s *Session) settingTarget(categories, ids []string) (*Client, string, ConfigOption, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.client == nil {
		return nil, "", ConfigOption{}, false, errors.New("acp session is closed")
	}
	opt, ok := findConfigOption(s.configOptions, categories, ids)
	return s.client, s.sessionID, opt, ok, nil
}

func (s *Session) availableModes(opt ConfigOption, hasOpt bool) []string {
	if hasOpt {
		var out []string
		for _, o := range opt.FlatOptions() {
			if o.Value != "" {
				out = append(out, o.Value)
			}
		}
		return out
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.modes == nil {
		return nil
	}
	out := make([]string, 0, len(s.modes.AvailableModes))
	for _, m := range s.modes.AvailableModes {
		out = append(out, m.ID)
	}
	return out
}

func (s *Session) setConfigOption(ctx context.Context, client *Client, sessionID, cfgID, value string) error {
	var res SetConfigOptionResult
	err := client.Call(ctx, MethodSessionSetConfigOption, SetConfigOptionParams{
		SessionID: sessionID, ConfigID: cfgID, Value: value,
	}, &res)
	if err != nil {
		return err
	}
	s.mu.Lock()
	if len(res.ConfigOptions) > 0 {
		s.configOptions = cloneConfigOptions(res.ConfigOptions)
	} else {
		for i := range s.configOptions {
			if s.configOptions[i].ID == cfgID {
				s.configOptions[i].CurrentValue = value
			}
		}
	}
	s.syncFromConfigLocked()
	s.mu.Unlock()
	s.notify()
	return nil
}

func (s *Session) handleNotify(method string, raw json.RawMessage) {
	if method != MethodSessionUpdate {
		return
	}
	var params SessionUpdateParams
	if json.Unmarshal(raw, &params) != nil {
		return
	}
	s.applyUpdate(params.Update)
}

func (s *Session) applyUpdate(u SessionUpdate) {
	now := time.Now().UTC()
	ts := now.Format(time.RFC3339Nano)
	changed := false

	s.mu.Lock()
	switch u.SessionUpdate {
	case UpdateUserMessageChunk:
		if text := parseChunkText(u.Content); text != "" {
			s.appendChunkLocked(transcript.KindUser, text, ts)
			changed = true
		}
	case UpdateAgentThoughtChunk:
		if text := parseChunkText(u.Content); text != "" {
			s.appendChunkLocked(transcript.KindThinking, text, ts)
			changed = true
		}
	case UpdateAgentMessageChunk:
		if text := parseChunkText(u.Content); text != "" {
			s.appendChunkLocked(transcript.KindAssistant, text, ts)
			changed = true
		}
	case UpdateToolCall, UpdateToolCallUpdate:
		s.upsertToolLocked(u, ts)
		changed = true
	default:
		changed = s.applyMetaUpdateLocked(u)
	}
	if changed {
		s.lastActivity = now
	}
	s.mu.Unlock()
	if changed {
		s.notify()
	}
}

func (s *Session) applyMetaUpdateLocked(u SessionUpdate) bool {
	switch u.SessionUpdate {
	case UpdateConfigOption:
		s.configOptions = cloneConfigOptions(u.ConfigOptions)
		s.syncFromConfigLocked()
		return true
	case UpdateCurrentMode:
		if u.CurrentModeID == "" {
			return false
		}
		s.mode = modeFromACP(u.CurrentModeID)
		if s.modes != nil {
			s.modes.CurrentModeID = u.CurrentModeID
		}
		return true
	case UpdateAvailableCommands:
		s.commands = commandsToSlash(u.AvailableCommands)
		return true
	case UpdateSessionInfo:
		if t := strings.TrimSpace(u.Title); t != "" {
			s.title = t
			return true
		}
	case UpdateUsage:
		changed := false
		if u.Used != nil {
			s.usedTokens, s.hasUsage, changed = *u.Used, true, true
		}
		if u.Size != nil {
			s.contextSize, s.hasUsage, changed = *u.Size, true, true
		}
		return changed
	}
	return false
}

func (s *Session) appendChunkLocked(kind, text, ts string) {
	if n := len(s.messages); n > 0 && s.messages[n-1].Kind == kind {
		s.markDirtyLocked(n - 1)
		s.messages[n-1].Text += text
		s.messages[n-1].TS = ts
	} else {
		s.markDirtyLocked(n)
		s.messages = append(s.messages, transcript.Message{Kind: kind, Text: text, TS: ts})
	}
	s.revision++
}

func (s *Session) upsertToolLocked(u SessionUpdate, ts string) {
	if u.ToolCallID != "" {
		if pos, ok := s.toolIndex[u.ToolCallID]; ok && pos.msgIdx < len(s.messages) && pos.toolIdx < len(s.messages[pos.msgIdx].Tools) {
			s.markDirtyLocked(pos.msgIdx)
			mergeTool(&s.messages[pos.msgIdx].Tools[pos.toolIdx], u)
			s.messages[pos.msgIdx].TS = ts
			s.revision++
			return
		}
	}
	tool := transcript.Tool{ID: u.ToolCallID}
	mergeTool(&tool, u)
	if tool.Name == "" {
		tool.Name = "tool"
	}
	var pos toolPos
	if n := len(s.messages); n > 0 && s.messages[n-1].Kind == transcript.KindTool {
		s.markDirtyLocked(n - 1)
		s.messages[n-1].Tools = append(s.messages[n-1].Tools, tool)
		s.messages[n-1].TS = ts
		pos = toolPos{n - 1, len(s.messages[n-1].Tools) - 1}
	} else {
		s.markDirtyLocked(n)
		s.messages = append(s.messages, transcript.Message{Kind: transcript.KindTool, Tools: []transcript.Tool{tool}, TS: ts})
		pos = toolPos{len(s.messages) - 1, 0}
	}
	if u.ToolCallID != "" {
		s.toolIndex[u.ToolCallID] = pos
	}
	s.revision++
}

func (s *Session) handleRequest(ctx context.Context, method string, raw json.RawMessage) (any, *RPCError) {
	if method != MethodSessionRequestPermission {
		return nil, &RPCError{Code: rpcMethodNotF, Message: "method not found: " + method}
	}
	var params RequestPermissionParams
	if err := json.Unmarshal(raw, &params); err != nil {
		return nil, &RPCError{Code: rpcBadParams, Message: "invalid permission params: " + err.Error()}
	}
	prompt, optIDs := buildPermissionPrompt(params)
	perm := &pendingPermission{prompt: prompt, optIDs: optIDs, replyCh: make(chan PermissionOutcome, 1)}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return RequestPermissionResult{Outcome: PermissionOutcome{Outcome: "cancelled"}}, nil
	}
	s.cancelPendingPermLocked()
	s.pendingPerm, s.state, s.lastActivity = perm, "blocked", time.Now().UTC()
	s.mu.Unlock()
	s.notify()

	select {
	case outcome := <-perm.replyCh:
		return RequestPermissionResult{Outcome: outcome}, nil
	case <-ctx.Done():
		s.clearPendingPerm(perm)
		return RequestPermissionResult{Outcome: PermissionOutcome{Outcome: "cancelled"}}, nil
	case <-s.ctx.Done():
		s.clearPendingPerm(perm)
		return RequestPermissionResult{Outcome: PermissionOutcome{Outcome: "cancelled"}}, nil
	}
}

func (s *Session) handleExit(err error) {
	s.mu.Lock()
	wasClosed := s.closed
	s.closed = true
	s.cancelPendingPermLocked()
	// "stopped" is only for a person stopping it (Close): a stopped chat is
	// never resumed, and one whose process ended by itself must be. A turn
	// still running is settled by awaitTurn, which knows whether its answer
	// arrived before the process ended.
	switch {
	case wasClosed || s.turnActive:
	case err != nil && s.state != "done":
		s.state, s.lastErr = "error", err.Error()
	case s.state != "error" && s.state != "done":
		s.state = "idle"
	}
	key := s.key
	s.mu.Unlock()

	if !wasClosed && key != "" {
		s.notify()
		if s.onExit != nil {
			s.onExit(key, err)
		}
	}
}

func (s *Session) clearPendingPerm(target *pendingPermission) {
	s.mu.Lock()
	if s.pendingPerm == target {
		s.pendingPerm = nil
	}
	s.mu.Unlock()
}

func (s *Session) cancelPendingPermLocked() {
	if s.pendingPerm == nil {
		return
	}
	sendOutcome(s.pendingPerm.replyCh, PermissionOutcome{Outcome: "cancelled"})
	s.pendingPerm = nil
}

func (s *Session) syncFromConfigLocked() {
	for _, opt := range s.configOptions {
		if opt.CurrentValue == "" {
			continue
		}
		cat, id := strings.ToLower(opt.Category), strings.ToLower(opt.ID)
		switch {
		case cat == "model" || id == "model":
			s.model = opt.CurrentValue
		case cat == "thought_level" || id == "thought_level" || cat == "reasoning_effort" || id == "reasoning_effort" || cat == "effort" || id == "effort":
			s.effort = opt.CurrentValue
		case cat == "mode" || id == "mode":
			s.mode = modeFromACP(opt.CurrentValue)
		}
	}
}

func (s *Session) contextPctLocked() *int {
	if !s.hasUsage || s.contextSize <= 0 {
		return nil
	}
	pct := max(0, min(100, int((s.usedTokens*100)/s.contextSize)))
	return &pct
}

func (s *Session) snapshotLocked() Snapshot {
	title := firstNonEmpty(s.title, firstUserTitle(s.messages))
	if title == "" && s.cwd != "" {
		title = filepath.Base(s.cwd)
	}
	var prompt *screen.Prompt
	if s.pendingPerm != nil {
		prompt = &screen.Prompt{
			Question: s.pendingPerm.prompt.Question,
			Options:  append([]screen.Option(nil), s.pendingPerm.prompt.Options...),
		}
	}
	return Snapshot{
		Key: s.key, SessionID: s.sessionID, Agent: s.agent, Title: title,
		Project: filepath.Base(s.cwd), Cwd: s.cwd, WorktreeBranch: s.worktreeBranch,
		State: s.state, LastActivity: s.lastActivity.UTC().Format(time.RFC3339),
		Model: s.model, Effort: s.effort, Mode: s.mode, Bypass: s.bypass,
		Preview: clipText(lastPreview(s.messages), previewLimit), Size: s.revision,
		Prompt: prompt, ContextPct: s.contextPctLocked(),
		UsedTokens: s.usedTokens, ContextSize: s.contextSize,
		ConfigOptions: cloneConfigOptions(s.configOptions),
		Models:        cloneModels(s.models), Modes: cloneModes(s.modes),
		Commands: append([]store.Slash(nil), s.commands...), Error: s.lastErr,
	}
}

func (s *Session) notify() {
	if s.onChange == nil {
		return
	}
	s.mu.Lock()
	key := s.key
	s.mu.Unlock()
	if key != "" {
		s.onChange(key)
	}
}

func sendOutcome(ch chan PermissionOutcome, out PermissionOutcome) {
	select {
	case ch <- out:
	default:
	}
}

func findConfigOption(opts []ConfigOption, categories, ids []string) (ConfigOption, bool) {
	for _, opt := range opts {
		cat := strings.ToLower(opt.Category)
		for _, want := range categories {
			if cat == want {
				return opt, true
			}
		}
	}
	for _, opt := range opts {
		id := strings.ToLower(opt.ID)
		for _, want := range ids {
			if id == want {
				return opt, true
			}
		}
	}
	return ConfigOption{}, false
}

func firstUserTitle(msgs []transcript.Message) string {
	for _, m := range msgs {
		if m.Kind == transcript.KindUser && strings.TrimSpace(m.Text) != "" {
			return clipText(m.Text, 60)
		}
	}
	return ""
}

func lastPreview(msgs []transcript.Message) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		if m.Kind == transcript.KindAssistant && strings.TrimSpace(m.Text) != "" {
			return m.Text
		}
		if m.Kind == transcript.KindTool && len(m.Tools) > 0 {
			last := m.Tools[len(m.Tools)-1]
			return firstNonEmpty(last.Summary, last.Name)
		}
	}
	return ""
}

func cloneMessages(src []transcript.Message) []transcript.Message {
	if len(src) == 0 {
		return nil
	}
	out := make([]transcript.Message, len(src))
	for i, m := range src {
		out[i] = m
		if len(m.Tools) > 0 {
			out[i].Tools = make([]transcript.Tool, len(m.Tools))
			for j, t := range m.Tools {
				out[i].Tools[j] = t
				out[i].Tools[j].Diff = append([]transcript.DiffLine(nil), t.Diff...)
				out[i].Tools[j].Images = append([]string(nil), t.Images...)
			}
		}
		out[i].Questions = append([]transcript.Question(nil), m.Questions...)
	}
	return out
}
