package server

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"agentdesk/internal/acp"
	"agentdesk/internal/store"
	"agentdesk/internal/todos"
	"agentdesk/internal/worktree"
)

const acpBypassStartOnly = "ACP bypass mode must be chosen when starting the session"

func isACPKey(key string) bool { return strings.HasPrefix(key, "acp:") }

func acpSendable(state string) bool {
	return state == "idle" || state == "done" || state == "error"
}

func adeskBin() string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidate := filepath.Join(home, ".local", "bin", "adesk")
		if st, err := os.Stat(candidate); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return candidate
		}
	}
	if p, err := exec.LookPath("adesk"); err == nil && p != "" {
		return p
	}
	return ""
}

func buildACPMCPServers(_, dir string) []acp.MCPServer {
	bin := adeskBin()
	if bin == "" {
		return nil
	}
	return []acp.MCPServer{{
		Name:    "agent-desk",
		Command: bin,
		Args:    []string{"mcp"},
		Env:     []acp.EnvVar{{Name: "AGENTDESK_CWD", Value: dir}},
	}}
}

func (e *Engine) acpManager() *acp.Manager {
	e.mu.Lock()
	m := e.acp
	e.mu.Unlock()
	return m
}

// SetACPManager replaces the engine's ACP manager (used by tests with fake providers).
func (e *Engine) SetACPManager(m *acp.Manager) {
	e.mu.Lock()
	prev := e.acp
	e.acp = m
	e.mu.Unlock()
	if prev != nil && prev != m {
		prev.Shutdown()
	}
}

func (e *Engine) shutdownACP() {
	if m := e.acpManager(); m != nil {
		m.Shutdown()
	}
}

// Shutdown stops all live ACP sessions, releases Rex block ownership, and waits
// for background goroutines.
func (e *Engine) Shutdown() {
	e.stopOnce.Do(func() {
		if e.stopCh != nil {
			close(e.stopCh)
		}
	})
	if e.rex != nil {
		e.rex.Close()
	}
	e.shutdownACP()
	e.WaitBackground()
}

func (e *Engine) onACPChange(key string) {
	if m := e.acpManager(); m != nil {
		if delta := m.TakeDelta(key); delta != nil {
			e.broadcast("chat_delta", map[string]any{
				"key":      delta.Key,
				"baseRev":  delta.BaseRev,
				"size":     delta.Size,
				"from":     delta.From,
				"total":    delta.Total,
				"messages": messagesView(delta.Messages),
			})
		} else {
			e.broadcastChat(key)
		}
	} else {
		e.broadcastChat(key)
	}
	e.drainQueues()
	e.publish()
}

func (e *Engine) acpTitle(snap acp.Snapshot) string {
	e.mu.Lock()
	custom := e.titles[snap.Key]
	e.mu.Unlock()
	if custom != "" {
		return custom
	}
	return snap.Title
}

func (e *Engine) acpRequestCountLocked(key string) *reqCounts {
	if e.requests == nil {
		return nil
	}
	n, ok := e.requests.tracker.Count(key)
	if !ok || n.Total == 0 {
		return nil
	}
	return &n
}

func (e *Engine) acpMessages(key string) (map[string]any, bool) {
	m := e.acpManager()
	if m == nil {
		return nil, false
	}
	msgs, rev, ok := m.Messages(key)
	if !ok {
		return nil, false
	}
	return map[string]any{"messages": messagesView(msgs), "size": rev}, true
}

func (e *Engine) captureACPPrompt(snap acp.Snapshot, text string) {
	if e.requests == nil {
		return
	}
	clean := hookPromptText(text)
	if clean == "" {
		return
	}
	now := time.Now()
	info := todos.Info{
		Key:   snap.Key,
		Agent: snap.Agent,
		Cwd:   snap.Cwd,
		Title: e.acpTitle(snap),
	}
	_, _ = e.requests.tracker.CapturePrompt(info, todos.Prompt{
		Text: clean,
		TS:   now.UTC().Format(time.RFC3339Nano),
	}, now)
}

func acpView(snap acp.Snapshot, archived bool, customTitle string, queue []store.QueueItem, reqs *reqCounts) ChatView {
	title := snap.Title
	if customTitle != "" {
		title = customTitle
	}
	return ChatView{
		Key:            snap.Key,
		Kind:           "agent",
		Transport:      "acp",
		Dormant:        snap.Dormant,
		Agent:          snap.Agent,
		Title:          title,
		Project:        snap.Project,
		Cwd:            snap.Cwd,
		State:          snap.State,
		InPane:         snap.State != "stopped",
		LastActivity:   snap.LastActivity,
		Model:          snap.Model,
		Effort:         snap.Effort,
		Mode:           snap.Mode,
		Preview:        snap.Preview,
		Archived:       archived,
		Size:           snap.Size,
		Prompt:         promptView(snap.Prompt),
		ContextPct:     snap.ContextPct,
		Queue:          queue,
		Requests:       reqs,
		WorktreeBranch: snap.WorktreeBranch,
		ConfigOptions:  snap.ConfigOptions,
	}
}

func (s *Server) acpSession(key string) (*acp.Session, error) {
	m := s.engine.acpManager()
	if m == nil {
		return nil, fail(http.StatusNotFound, "that agent is not running any more")
	}
	sess, ok := m.Get(key)
	if !ok {
		return nil, fail(http.StatusNotFound, "that agent is not running any more")
	}
	return sess, nil
}

func (s *Server) acpSessionOrResume(ctx context.Context, key string) (*acp.Session, error) {
	m := s.engine.acpManager()
	if m == nil {
		return nil, fail(http.StatusNotFound, "that agent is not running any more")
	}
	sess, err := m.GetOrResume(ctx, key)
	if err != nil {
		if errors.Is(err, acp.ErrNotFound) {
			return nil, fail(http.StatusNotFound, "that agent is not running any more")
		}
		return nil, fail(http.StatusConflict, err.Error())
	}
	return sess, nil
}

func (s *Server) newACP(r *http.Request, q request, dir, wtBranch string) (any, error) {
	m := s.engine.acpManager()
	if m == nil || !m.Supports(q.Agent) {
		if wtBranch != "" {
			_ = worktree.Remove(dir)
		}
		return nil, fail(http.StatusBadRequest, "agent does not support ACP: "+q.Agent)
	}
	snap, err := m.Create(r.Context(), q.Agent, dir, q.Bypass, wtBranch)
	if err != nil {
		if wtBranch != "" {
			_ = worktree.Remove(dir)
		}
		return nil, fail(http.StatusConflict, err.Error())
	}
	s.engine.publish()
	return map[string]any{"ok": true, "key": snap.Key, "worktree": wtBranch}, nil
}

func (s *Server) sendACP(r *http.Request, q request) (any, error) {
	if strings.TrimSpace(q.Text) == "" || len(q.Text) > maxMessage {
		return nil, fail(http.StatusBadRequest, "type a message first")
	}
	if err := s.refuseCommand(r, nil, q.Key, q.Text); err != nil {
		return nil, err
	}
	sess, err := s.acpSessionOrResume(r.Context(), q.Key)
	if err != nil {
		return nil, err
	}
	snap := sess.State()
	if !acpSendable(snap.State) {
		return nil, fail(http.StatusConflict, errBusy.Error())
	}
	if !s.engine.queue.claim(q.Key) {
		return nil, fail(http.StatusConflict, errQueueAhead)
	}
	defer s.engine.queue.release(q.Key, nil)
	if err := sess.Send(q.Text); err != nil {
		return nil, fail(http.StatusConflict, err.Error())
	}
	s.engine.captureACPPrompt(snap, q.Text)
	s.engine.publish()
	return map[string]bool{"ok": true}, nil
}

func (s *Server) answerACP(r *http.Request, q request) (any, error) {
	sess, err := s.acpSession(q.Key)
	if err != nil {
		return nil, err
	}
	logAction(r, "answered", q.Key, strconv.Itoa(q.N))
	if err := sess.Answer(q.N); err != nil {
		return nil, fail(http.StatusConflict, err.Error())
	}
	s.engine.publish()
	return map[string]bool{"ok": true}, nil
}

func (s *Server) keyACP(r *http.Request, q request) (any, error) {
	if q.Name != "escape" {
		return nil, fail(http.StatusBadRequest, "only escape is supported for ACP chats")
	}
	sess, err := s.acpSession(q.Key)
	if err != nil {
		return nil, err
	}
	logAction(r, "pressed "+q.Name, q.Key, "")
	if err := sess.Cancel(); err != nil {
		return nil, fail(http.StatusConflict, err.Error())
	}
	return map[string]bool{"ok": true}, nil
}

func (s *Server) chatSettingACP(r *http.Request, q request, what string) (any, error) {
	if s.bearer(r) {
		logAction(r, "refused "+what+" change", q.Key, q.Value)
		return nil, fail(http.StatusForbidden, "agents may change the model or effort only of their own chat")
	}
	sess, err := s.acpSessionOrResume(r.Context(), q.Key)
	if err != nil {
		return nil, err
	}
	snap := sess.State()
	switch what {
	case "model":
		if !validACPModel(snap, q.Value) {
			return nil, fail(http.StatusBadRequest, "bad value")
		}
		logAction(r, "set "+what, q.Key, q.Value)
		if err := sess.SetModel(r.Context(), q.Value); err != nil {
			return nil, fail(http.StatusConflict, err.Error())
		}
	case "effort":
		if !validACPEffort(snap, q.Value) {
			return nil, fail(http.StatusBadRequest, "bad value")
		}
		logAction(r, "set "+what, q.Key, q.Value)
		if err := sess.SetEffort(r.Context(), q.Value); err != nil {
			return nil, fail(http.StatusConflict, err.Error())
		}
	default:
		return nil, fail(http.StatusBadRequest, "bad setting")
	}
	s.engine.publish()
	return map[string]bool{"ok": true}, nil
}

func validACPModel(snap acp.Snapshot, v string) bool {
	if strings.TrimSpace(v) == "" {
		return false
	}
	if validModel(v) {
		return true
	}
	for _, opt := range snap.ConfigOptions {
		cat, id := strings.ToLower(opt.Category), strings.ToLower(opt.ID)
		if cat != "model" && id != "model" {
			continue
		}
		for _, choice := range opt.FlatOptions() {
			if choice.Value == v {
				return true
			}
		}
	}
	if snap.Models != nil {
		for _, m := range snap.Models.AvailableModels {
			if m.ModelID == v {
				return true
			}
		}
	}
	return false
}

func validACPEffort(snap acp.Snapshot, v string) bool {
	if strings.TrimSpace(v) == "" {
		return false
	}
	if validEffort(v) {
		return true
	}
	for _, opt := range snap.ConfigOptions {
		cat, id := strings.ToLower(opt.Category), strings.ToLower(opt.ID)
		switch cat {
		case "thought_level", "reasoning_effort", "effort":
		default:
			if id != "thought_level" && id != "reasoning_effort" && id != "effort" {
				continue
			}
		}
		for _, choice := range opt.FlatOptions() {
			if choice.Value == v {
				return true
			}
		}
	}
	return false
}

func (s *Server) modeACP(r *http.Request, q request) (any, error) {
	if q.Value == bypassMode {
		return nil, fail(http.StatusBadRequest, acpBypassStartOnly)
	}
	if strings.TrimSpace(q.Value) == "" {
		return nil, fail(http.StatusBadRequest, "mode is required")
	}
	sess, err := s.acpSessionOrResume(r.Context(), q.Key)
	if err != nil {
		return nil, err
	}
	logAction(r, "set mode", q.Key, q.Value)
	if err := sess.SetMode(r.Context(), q.Value); err != nil {
		return nil, fail(http.StatusConflict, err.Error())
	}
	s.engine.publish()
	return map[string]any{"mode": sess.State().Mode}, nil
}

func (s *Server) stopACP(key string) (any, error) {
	m := s.engine.acpManager()
	if m == nil {
		return nil, fail(http.StatusNotFound, "that agent is not running any more")
	}
	err := m.Stop(key)
	if errors.Is(err, acp.ErrNotFound) {
		return nil, fail(http.StatusNotFound, "that agent is not running any more")
	}
	s.engine.publish()
	return ok(err)
}

func (s *Server) slashACP(key string) (any, error) {
	m := s.engine.acpManager()
	if m == nil {
		return nil, fail(http.StatusNotFound, "that agent is not running any more")
	}
	var cmds []store.Slash
	var snap acp.Snapshot
	if sess, ok := m.Get(key); ok {
		snap = sess.State()
		cmds = sess.Commands()
	} else if sSnap, ok := m.Snapshot(key); ok {
		snap = sSnap
	} else {
		return nil, fail(http.StatusNotFound, "that agent is not running any more")
	}
	items := store.Unique(append(cmds, store.SlashItems(snap.Agent, snap.Cwd)...))
	if items == nil {
		items = []store.Slash{}
	}
	return map[string]any{"items": items}, nil
}
