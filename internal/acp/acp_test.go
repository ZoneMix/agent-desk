package acp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"agentdesk/internal/transcript"
)

const helperEnv = "GO_WANT_ACP_HELPER"

func TestHelperACPProcess(t *testing.T) {
	if os.Getenv(helperEnv) != "1" {
		return
	}
	legacy := slices.Contains(os.Args, "--legacy")
	resumeMode := firstNonEmpty(os.Getenv("FAKE_ACP_RESUME_MODE"), "load")
	sessID := firstNonEmpty(os.Getenv("FAKE_ACP_SESSION_ID"), "sess-1")
	s := newFakeACPServer(sessID, legacy, resumeMode)
	s.serve()
	os.Exit(0)
}

type fakeACPServer struct {
	sessID      string
	legacy      bool
	resumeMode  string
	requireAuth bool
	authed      bool
	writeMu     sync.Mutex
	mu          sync.Mutex
	mcpCount    int
	opts        []ConfigOption
	models      ModelsState
	modes       ModesState
	permCh      map[string]chan PermissionOutcome
	cancelCh    chan struct{}
}

func newFakeACPServer(sessID string, legacy bool, resumeMode string) *fakeACPServer {
	s := &fakeACPServer{
		sessID:      sessID,
		legacy:      legacy,
		resumeMode:  resumeMode,
		requireAuth: os.Getenv("FAKE_ACP_REQUIRE_AUTH") == "1",
		models: ModelsState{
			CurrentModelID: "model-a",
			AvailableModels: []ModelInfo{
				{ModelID: "model-a", Name: "Model A"},
				{ModelID: "model-b", Name: "Model B"},
			},
		},
		modes: ModesState{
			CurrentModeID: "default",
			AvailableModes: []ModeInfo{
				{ID: "default", Name: "Manual"},
				{ID: "accept-edits", Name: "Accept edits"},
				{ID: "auto", Name: "Auto"},
				{ID: "plan", Name: "Plan"},
			},
		},
		permCh: map[string]chan PermissionOutcome{},
	}
	if !legacy {
		s.opts = defaultFakeConfigOptions()
	}
	return s
}

func defaultFakeConfigOptions() []ConfigOption {
	return []ConfigOption{
		{
			ID: "model", Name: "Model", Category: "model", Type: "select", CurrentValue: "model-a",
			Options: []ConfigOptionValue{{Value: "model-a", Name: "Model A"}, {Value: "model-b", Name: "Model B"}},
		},
		{
			ID: "thought_level", Name: "Thinking", Category: "thought_level", Type: "select", CurrentValue: "medium",
			Options: []ConfigOptionValue{{Value: "low", Name: "Low"}, {Value: "medium", Name: "Medium"}, {Value: "high", Name: "High"}},
		},
		{
			ID: "mode", Name: "Mode", Category: "mode", Type: "select", CurrentValue: "default",
			Options: []ConfigOptionValue{
				{Value: "default", Name: "Default"}, {Value: "accept-edits", Name: "Accept Edits"},
				{Value: "auto", Name: "Auto"}, {Value: "plan", Name: "Plan"},
			},
		},
	}
}

func (s *fakeACPServer) serve() {
	br := bufio.NewReaderSize(os.Stdin, 64*1024)
	for {
		line, err := br.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			s.handleLine(line)
		}
		if err != nil {
			return
		}
	}
}

func (s *fakeACPServer) send(v any) {
	data, _ := json.Marshal(v)
	data = append(data, '\n')
	s.writeMu.Lock()
	_, _ = os.Stdout.Write(data)
	s.writeMu.Unlock()
}

func (s *fakeACPServer) sendResult(id json.RawMessage, result any) {
	s.send(rpcResponse{JSONRPC: JSONRPCVersion, ID: id, Result: result})
}

func (s *fakeACPServer) sendError(id json.RawMessage, code int, msg string) {
	s.send(rpcResponse{JSONRPC: JSONRPCVersion, ID: id, Error: &RPCError{Code: code, Message: msg}})
}

func (s *fakeACPServer) sendUpdate(u SessionUpdate) {
	s.send(rpcNotification{
		JSONRPC: JSONRPCVersion,
		Method:  MethodSessionUpdate,
		Params:  SessionUpdateParams{SessionID: s.sessID, Update: u},
	})
}

func (s *fakeACPServer) handleLine(line []byte) {
	var msg rpcMessage
	if json.Unmarshal(line, &msg) != nil {
		return
	}
	if msg.Method == "" && hasRPCID(msg.ID) {
		s.handleClientReply(msg)
		return
	}
	switch msg.Method {
	case MethodInitialize:
		s.handleInit(msg.ID, msg.Params)
	case MethodAuthenticate:
		s.handleAuth(msg.ID, msg.Params)
	case MethodSessionNew:
		s.handleNew(msg.ID, msg.Params)
	case MethodSessionLoad:
		s.handleLoad(msg.ID, msg.Params)
	case MethodSessionResume:
		s.handleResume(msg.ID, msg.Params)
	case MethodSessionSetConfigOption, MethodSessionSetModel, MethodSessionSetMode:
		s.handleSetting(msg.Method, msg.ID, msg.Params)
	case MethodSessionCancel:
		s.handleCancel()
	case MethodSessionPrompt:
		s.startPrompt(msg.ID, msg.Params)
	}
}

func (s *fakeACPServer) handleInit(id, raw json.RawMessage) {
	var p InitializeParams
	_ = json.Unmarshal(raw, &p)
	if p.ProtocolVersion != ProtocolVersion || p.ClientInfo.Name != clientName {
		s.sendError(id, -32602, "unexpected initialize params")
		return
	}
	res := InitializeResult{
		ProtocolVersion: ProtocolVersion,
		AgentInfo:       &AgentInfo{Name: "fake-acp", Version: "1.0"},
	}
	if s.requireAuth {
		res.AuthMethods = []AuthMethod{{ID: "grok.com", Name: "Grok"}}
	}
	s.sendResult(id, res)
}

func (s *fakeACPServer) handleAuth(id, raw json.RawMessage) {
	var p AuthenticateParams
	_ = json.Unmarshal(raw, &p)
	if p.MethodID != "grok.com" {
		s.sendError(id, RPCAuthRequired, "unknown auth method")
		return
	}
	s.mu.Lock()
	s.authed = true
	s.mu.Unlock()
	s.sendResult(id, map[string]any{})
}

func (s *fakeACPServer) handleNew(id, raw json.RawMessage) {
	s.mu.Lock()
	needsAuth := s.requireAuth && !s.authed
	s.mu.Unlock()
	if needsAuth {
		s.sendError(id, RPCAuthRequired, "Authentication required")
		return
	}
	var p NewSessionParams
	_ = json.Unmarshal(raw, &p)
	s.mu.Lock()
	s.mcpCount = len(p.MCPServers)
	res := NewSessionResult{
		SessionID: s.sessID, Models: cloneModels(&s.models),
		Modes: cloneModes(&s.modes), ConfigOptions: cloneConfigOptions(s.opts),
	}
	s.mu.Unlock()
	s.sendUpdate(SessionUpdate{
		SessionUpdate: UpdateAvailableCommands,
		AvailableCommands: []AvailableCommand{
			{Name: "plan", Description: "Toggle plan mode"},
			{Name: "compact", Description: "Compact context"},
		},
	})
	s.sendResult(id, res)
}

func (s *fakeACPServer) handleLoad(id, raw json.RawMessage) {
	if s.resumeMode != "load" && s.resumeMode != "load-replay" {
		s.sendError(id, rpcMethodNotF, "session/load not supported")
		return
	}
	var p LoadSessionParams
	_ = json.Unmarshal(raw, &p)
	s.mu.Lock()
	s.sessID = firstNonEmpty(p.SessionID, s.sessID)
	s.mcpCount = len(p.MCPServers)
	res := NewSessionResult{
		SessionID: s.sessID, Models: cloneModels(&s.models),
		Modes: cloneModes(&s.modes), ConfigOptions: cloneConfigOptions(s.opts),
	}
	s.mu.Unlock()
	if s.resumeMode == "load-replay" {
		s.emitChunk(UpdateUserMessageChunk, "replayed prompt")
		s.emitChunk(UpdateAgentMessageChunk, "replayed answer")
	}
	s.sendResult(id, res)
}

func (s *fakeACPServer) handleResume(id, raw json.RawMessage) {
	if s.resumeMode != "resume" {
		s.sendError(id, rpcMethodNotF, "session/resume not supported")
		return
	}
	var p ResumeSessionParams
	_ = json.Unmarshal(raw, &p)
	s.mu.Lock()
	s.sessID = firstNonEmpty(p.SessionID, s.sessID)
	s.mcpCount = len(p.MCPServers)
	res := NewSessionResult{
		SessionID: s.sessID, Models: cloneModels(&s.models),
		Modes: cloneModes(&s.modes), ConfigOptions: cloneConfigOptions(s.opts),
	}
	s.mu.Unlock()
	s.sendResult(id, res)
}

func (s *fakeACPServer) handleSetting(method string, id, raw json.RawMessage) {
	switch method {
	case MethodSessionSetConfigOption:
		var p SetConfigOptionParams
		_ = json.Unmarshal(raw, &p)
		s.mu.Lock()
		for i := range s.opts {
			if s.opts[i].ID == p.ConfigID {
				s.opts[i].CurrentValue = p.Value
			}
		}
		res := SetConfigOptionResult{ConfigOptions: cloneConfigOptions(s.opts)}
		s.mu.Unlock()
		s.sendResult(id, res)
	case MethodSessionSetModel:
		var p SetModelParams
		_ = json.Unmarshal(raw, &p)
		s.mu.Lock()
		s.models.CurrentModelID = p.ModelID
		s.mu.Unlock()
		s.sendResult(id, map[string]any{})
	case MethodSessionSetMode:
		var p SetModeParams
		_ = json.Unmarshal(raw, &p)
		s.mu.Lock()
		s.modes.CurrentModeID = p.ModeID
		s.mu.Unlock()
		s.sendResult(id, map[string]any{})
	}
}

func (s *fakeACPServer) handleCancel() {
	s.mu.Lock()
	if s.cancelCh != nil {
		select {
		case <-s.cancelCh:
		default:
			close(s.cancelCh)
		}
	}
	s.mu.Unlock()
}

func (s *fakeACPServer) startPrompt(id, raw json.RawMessage) {
	var p PromptParams
	_ = json.Unmarshal(raw, &p)
	text := ""
	if len(p.Prompt) > 0 {
		text = p.Prompt[0].Text
	}
	cancelCh := make(chan struct{})
	s.mu.Lock()
	s.cancelCh = cancelCh
	mcpCount := s.mcpCount
	s.mu.Unlock()
	idCopy := append(json.RawMessage(nil), id...)
	go s.runPrompt(idCopy, text, cancelCh, mcpCount)
}

func (s *fakeACPServer) handleClientReply(msg rpcMessage) {
	var res RequestPermissionResult
	if json.Unmarshal(msg.Result, &res) != nil {
		return
	}
	idKey := strings.TrimSpace(string(msg.ID))
	s.mu.Lock()
	ch := s.permCh[idKey]
	delete(s.permCh, idKey)
	s.mu.Unlock()
	if ch != nil {
		ch <- res.Outcome
	}
}

func (s *fakeACPServer) requestPerm(reqID string, opts []PermissionOption) PermissionOutcome {
	ch := make(chan PermissionOutcome, 1)
	idKey := fmt.Sprintf("%q", reqID)
	s.mu.Lock()
	s.permCh[idKey] = ch
	s.mu.Unlock()

	s.send(struct {
		JSONRPC string                  `json:"jsonrpc"`
		ID      string                  `json:"id"`
		Method  string                  `json:"method"`
		Params  RequestPermissionParams `json:"params"`
	}{
		JSONRPC: JSONRPCVersion, ID: reqID, Method: MethodSessionRequestPermission,
		Params: RequestPermissionParams{
			SessionID: s.sessID,
			ToolCall: &PermissionToolCall{
				ToolCallID: "tc-perm", Title: "Run shell command",
				Kind: "execute", RawInput: json.RawMessage(`{"command":"rm -rf tmp"}`),
			},
			Options: opts,
		},
	})
	return <-ch
}

func (s *fakeACPServer) runPrompt(id json.RawMessage, text string, cancelCh <-chan struct{}, mcpCount int) {
	switch text {
	case "stream":
		s.runStreamPrompt(id)
	case "large":
		s.emitChunk(UpdateAgentMessageChunk, strings.Repeat("A", 140*1024))
		s.sendResult(id, PromptResult{StopReason: "end_turn"})
	case "permission":
		out := s.requestPerm("perm-1", []PermissionOption{
			{OptionID: "allow_once", Name: "Allow once", Kind: "allow_once"},
			{OptionID: "reject_once", Name: "Reject", Kind: "reject_once"},
		})
		s.emitChunk(UpdateAgentMessageChunk, fmt.Sprintf("outcome:%s:%s", out.Outcome, out.OptionID))
		s.sendResult(id, PromptResult{StopReason: "end_turn"})
	case "permission_empty_opts":
		out := s.requestPerm("perm-2", nil)
		s.emitChunk(UpdateAgentMessageChunk, fmt.Sprintf("outcome:%s:%s", out.Outcome, out.OptionID))
		s.sendResult(id, PromptResult{StopReason: "end_turn"})
	case "slow_cancel":
		<-cancelCh
		s.emitChunk(UpdateAgentMessageChunk, "cancelled-ok")
		s.sendResult(id, PromptResult{StopReason: "cancelled"})
	case "permission_cancel":
		out := s.requestPerm("perm-cancel", []PermissionOption{{OptionID: "allow_once", Name: "Allow once"}})
		<-cancelCh
		s.emitChunk(UpdateAgentMessageChunk, fmt.Sprintf("perm:%s", out.Outcome))
		s.sendResult(id, PromptResult{StopReason: "cancelled"})
	case "check_env":
		_, hasRex := os.LookupEnv("REX_BLOCK")
		s.emitChunk(UpdateAgentMessageChunk, fmt.Sprintf("rex_block=%v mcp=%d", hasRex, mcpCount))
		s.sendResult(id, PromptResult{StopReason: "end_turn"})
	case "fail":
		s.sendError(id, -32000, "model failed")
	default:
		s.emitChunk(UpdateAgentMessageChunk, "echo:"+text)
		s.sendResult(id, PromptResult{StopReason: "end_turn"})
	}
}

func (s *fakeACPServer) runStreamPrompt(id json.RawMessage) {
	s.emitChunk(UpdateAgentThoughtChunk, "Plan: ")
	s.emitChunk(UpdateAgentThoughtChunk, "inspect files")
	s.sendUpdate(SessionUpdate{
		SessionUpdate: UpdateToolCall, ToolCallID: "tc-1", Title: "Run tests",
		Kind: "execute", Status: "in_progress", RawInput: json.RawMessage(`{"command":"go test ./..."}`),
	})
	s.sendUpdate(SessionUpdate{
		SessionUpdate: UpdateToolCallUpdate, ToolCallID: "tc-1",
		Status: "completed", RawOutput: json.RawMessage(`"PASS\nok"`),
	})
	s.sendUpdate(SessionUpdate{
		SessionUpdate: UpdateToolCall, ToolCallID: "tc-2", Title: "Lint",
		Kind: "execute", Status: "failed",
		Content: json.RawMessage(`[{"type":"content","content":{"type":"text","text":"lint error"}}]`),
	})
	s.emitChunk(UpdateAgentMessageChunk, "All ")
	s.emitChunk(UpdateAgentMessageChunk, "done.")
	used, size := int64(45000), int64(200000)
	s.sendUpdate(SessionUpdate{SessionUpdate: UpdateUsage, Used: &used, Size: &size})
	s.sendUpdate(SessionUpdate{SessionUpdate: UpdateSessionInfo, Title: "Refactored ACP"})
	s.sendUpdate(SessionUpdate{
		SessionUpdate: UpdateAvailableCommands,
		AvailableCommands: []AvailableCommand{
			{Name: "review", Description: "Review changes"},
			{Name: "clear", Description: "Reset chat"},
		},
	})
	s.mu.Lock()
	for i := range s.opts {
		if s.opts[i].ID == "thought_level" {
			s.opts[i].CurrentValue = "high"
		}
	}
	updatedOpts := cloneConfigOptions(s.opts)
	s.mu.Unlock()
	s.sendUpdate(SessionUpdate{SessionUpdate: UpdateConfigOption, ConfigOptions: updatedOpts})
	s.sendResult(id, PromptResult{StopReason: "end_turn"})
}

func (s *fakeACPServer) emitChunk(kind, text string) {
	raw, _ := json.Marshal(ContentBlock{Type: "text", Text: text})
	s.sendUpdate(SessionUpdate{SessionUpdate: kind, Content: raw})
}

func newTestManager(t *testing.T, legacy bool, onChange func(string), mcpBuilder func(string, string) []MCPServer) *Manager {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv(helperEnv, "1")
	args := []string{os.Args[0], "-test.run=^TestHelperACPProcess$", "--"}
	if legacy {
		args = append(args, "--legacy")
	}
	providers := map[string]Provider{
		"fake": {
			Name: "fake",
			Argv: func(bypass bool) []string {
				out := append([]string(nil), args...)
				if bypass {
					out = append(out, "--bypass")
				}
				return out
			},
		},
	}
	m := NewManagerWithProviders(providers, onChange, mcpBuilder)
	m.debounce = 5 * time.Millisecond
	t.Cleanup(m.Shutdown)
	return m
}

func waitForState(t *testing.T, sess *Session, want string) Snapshot {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if snap := sess.State(); snap.State == want {
			return snap
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for state %q; got %q (err=%q)", want, sess.State().State, sess.State().Error)
	return Snapshot{}
}

func TestDefaultProviders(t *testing.T) {
	p := DefaultProviders()
	if got := p["agy"].Argv(false); !slices.Equal(got, []string{"agy", "acp", "--stdio"}) {
		t.Fatalf("agy argv = %v", got)
	}
	if got := p["agy"].Argv(true); !slices.Equal(got, []string{"agy", "acp", "--stdio", "--dangerously-skip-permissions"}) {
		t.Fatalf("agy bypass argv = %v", got)
	}
	if got := p["grok"].Argv(false); !slices.Equal(got, []string{"grok", "agent", "stdio"}) {
		t.Fatalf("grok argv = %v", got)
	}
	if got := p["grok"].Argv(true); !slices.Equal(got, []string{"grok", "agent", "--always-approve", "stdio"}) {
		t.Fatalf("grok bypass argv = %v", got)
	}
}

func TestHandshakeConfigOptionsAndSettings(t *testing.T) {
	changed := make(chan string, 16)
	m := newTestManager(t, false, func(k string) {
		select {
		case changed <- k:
		default:
		}
	}, func(_, dir string) []MCPServer {
		return []MCPServer{{Name: "local", Command: "echo", Args: []string{dir}}}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	snap, err := m.Create(ctx, "fake", t.TempDir(), false, "feat/acp")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	assertInitialSnapshot(t, snap)
	assertStateFileMode(t, filepath.Join(os.Getenv("HOME"), ".local/state/agentdesk/acp.json"))

	sess, ok := m.Get(snap.Key)
	if !ok {
		t.Fatalf("Get(%q) failed", snap.Key)
	}
	assertDynamicSettings(t, ctx, sess)
	if list := m.List(); len(list) != 1 || list[0].Key != snap.Key {
		t.Fatalf("List() = %+v", list)
	}
	select {
	case key := <-changed:
		if key != snap.Key {
			t.Fatalf("onChange key = %q, want %q", key, snap.Key)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for onChange")
	}
}

func assertInitialSnapshot(t *testing.T, snap *Snapshot) {
	t.Helper()
	if snap.Key != "acp:sess-1" || snap.SessionID != "sess-1" {
		t.Fatalf("unexpected key/id: %+v", snap)
	}
	if snap.Model != "model-a" || snap.Effort != "medium" || snap.Mode != "manual" {
		t.Fatalf("initial settings = model:%q effort:%q mode:%q", snap.Model, snap.Effort, snap.Mode)
	}
	if snap.WorktreeBranch != "feat/acp" || len(snap.ConfigOptions) != 3 || len(snap.Commands) != 2 {
		t.Fatalf("snapshot details = branch:%q opts:%d cmds:%d", snap.WorktreeBranch, len(snap.ConfigOptions), len(snap.Commands))
	}
}

func assertStateFileMode(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("acp.json missing: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("acp.json mode = %o, want 0600", perm)
	}
}

func assertDynamicSettings(t *testing.T, ctx context.Context, sess *Session) {
	t.Helper()
	if err := sess.SetModel(ctx, "model-b"); err != nil {
		t.Fatalf("SetModel: %v", err)
	}
	if err := sess.SetEffort(ctx, "high"); err != nil {
		t.Fatalf("SetEffort: %v", err)
	}
	for _, wantMode := range []string{"acceptEdits", "plan", "auto", "manual"} {
		if err := sess.SetMode(ctx, wantMode); err != nil {
			t.Fatalf("SetMode(%q): %v", wantMode, err)
		}
		if got := sess.State().Mode; got != wantMode {
			t.Fatalf("Mode after SetMode(%q) = %q", wantMode, got)
		}
	}
	st := sess.State()
	if st.Model != "model-b" || st.Effort != "high" {
		t.Fatalf("updated settings = model:%q effort:%q", st.Model, st.Effort)
	}
}

func TestFallbackModelAndMode(t *testing.T) {
	m := newTestManager(t, true, nil, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	snap, err := m.Create(ctx, "fake", t.TempDir(), false, "")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sess, _ := m.Get(snap.Key)
	if err := sess.SetModel(ctx, "model-b"); err != nil {
		t.Fatalf("fallback SetModel: %v", err)
	}
	if err := sess.SetMode(ctx, "acceptEdits"); err != nil {
		t.Fatalf("fallback SetMode: %v", err)
	}
	if err := sess.SetEffort(ctx, "high"); err == nil {
		t.Fatal("expected SetEffort error when no effort configOption exists")
	}
	st := sess.State()
	if st.Model != "model-b" || st.Mode != "acceptEdits" {
		t.Fatalf("fallback state = model:%q mode:%q", st.Model, st.Mode)
	}
}

func TestStreamingUpdatesAndLargeLine(t *testing.T) {
	m := newTestManager(t, false, nil, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	snap, err := m.Create(ctx, "fake", t.TempDir(), false, "")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sess, _ := m.Get(snap.Key)
	if err := sess.Send("stream"); err != nil {
		t.Fatalf("Send(stream): %v", err)
	}
	st := waitForState(t, sess, "done")
	assertStreamSnapshot(t, sess, st)

	msgs, rev, ok := m.Messages(snap.Key)
	if !ok || rev == 0 {
		t.Fatalf("Messages rev=%d ok=%v", rev, ok)
	}
	assertStreamMessages(t, msgs)

	if err := sess.Send("large"); err != nil {
		t.Fatalf("Send(large): %v", err)
	}
	waitForState(t, sess, "done")
	msgs2, rev2, _ := m.Messages(snap.Key)
	if rev2 <= rev || len(msgs2[len(msgs2)-1].Text) != 140*1024 {
		t.Fatalf("large reply len=%d rev2=%d", len(msgs2[len(msgs2)-1].Text), rev2)
	}

	if err := sess.Send("fail"); err != nil {
		t.Fatalf("Send(fail): %v", err)
	}
	if errSnap := waitForState(t, sess, "error"); !strings.Contains(errSnap.Error, "model failed") {
		t.Fatalf("error snap = %+v", errSnap)
	}
}

func assertStreamSnapshot(t *testing.T, sess *Session, st Snapshot) {
	t.Helper()
	if st.Title != "Refactored ACP" || st.Effort != "high" {
		t.Fatalf("title=%q effort=%q", st.Title, st.Effort)
	}
	if pct := sess.ContextPct(); pct == nil || *pct != 22 {
		t.Fatalf("ContextPct = %v, want 22", pct)
	}
	if len(st.Commands) != 2 || st.Commands[0].Command != "/clear" || st.Commands[1].Command != "/review" {
		t.Fatalf("Commands = %+v", st.Commands)
	}
}

func assertStreamMessages(t *testing.T, msgs []transcript.Message) {
	t.Helper()
	if len(msgs) != 4 {
		t.Fatalf("len(msgs) = %d, want 4", len(msgs))
	}
	if msgs[0].Kind != transcript.KindUser || msgs[0].Text != "stream" {
		t.Fatalf("msg[0] = %+v", msgs[0])
	}
	if msgs[1].Kind != transcript.KindThinking || msgs[1].Text != "Plan: inspect files" {
		t.Fatalf("msg[1] = %+v", msgs[1])
	}
	if msgs[2].Kind != transcript.KindTool || len(msgs[2].Tools) != 2 {
		t.Fatalf("msg[2] = %+v", msgs[2])
	}
	t1, t2 := msgs[2].Tools[0], msgs[2].Tools[1]
	if t1.Name != "run_command" || t1.Summary != "Run tests" || t1.Input != "go test ./..." || t1.Output != "PASS\nok" || t1.Failed {
		t.Fatalf("tool 1 = %+v", t1)
	}
	if t2.Summary != "Lint" || t2.Output != "lint error" || !t2.Failed {
		t.Fatalf("tool 2 = %+v", t2)
	}
	if msgs[3].Kind != transcript.KindAssistant || msgs[3].Text != "All done." {
		t.Fatalf("msg[3] = %+v", msgs[3])
	}
}

func TestPermissionFlowAndEmptyOptions(t *testing.T) {
	m := newTestManager(t, false, nil, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	snap, err := m.Create(ctx, "fake", t.TempDir(), false, "")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sess, _ := m.Get(snap.Key)

	runPermissionRound(t, sess, "permission", 1, "outcome:selected:allow_once", func(st Snapshot) {
		if !strings.Contains(st.Prompt.Question, "Run shell command") || !strings.Contains(st.Prompt.Question, "rm -rf tmp") {
			t.Fatalf("prompt question = %q", st.Prompt.Question)
		}
		if err := sess.Answer(0); err == nil {
			t.Fatal("expected error for Answer(0)")
		}
		if err := sess.Answer(3); err == nil {
			t.Fatal("expected error for Answer(3)")
		}
	})
	runPermissionRound(t, sess, "permission_empty_opts", 2, "outcome:selected:reject_once", func(st Snapshot) {
		if st.Prompt.Options[0].Label != "Allow once" || st.Prompt.Options[1].Label != "Reject" {
			t.Fatalf("synthesized prompt = %+v", st.Prompt)
		}
	})
}

func runPermissionRound(t *testing.T, sess *Session, prompt string, choice int, wantReply string, check func(Snapshot)) {
	t.Helper()
	if err := sess.Send(prompt); err != nil {
		t.Fatalf("Send(%q): %v", prompt, err)
	}
	blocked := waitForState(t, sess, "blocked")
	if blocked.Prompt == nil || len(blocked.Prompt.Options) != 2 {
		t.Fatalf("blocked prompt = %+v", blocked.Prompt)
	}
	check(blocked)
	if err := sess.Answer(choice); err != nil {
		t.Fatalf("Answer(%d): %v", choice, err)
	}
	done := waitForState(t, sess, "done")
	if done.Prompt != nil {
		t.Fatalf("expected nil prompt after Answer, got %+v", done.Prompt)
	}
	msgs, _ := sess.Messages()
	if got := msgs[len(msgs)-1].Text; got != wantReply {
		t.Fatalf("assistant reply = %q, want %q", got, wantReply)
	}
}

func TestCancelWorkingAndBlocked(t *testing.T) {
	m := newTestManager(t, false, nil, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	snap, err := m.Create(ctx, "fake", t.TempDir(), false, "")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sess, _ := m.Get(snap.Key)

	if err := sess.Send("slow_cancel"); err != nil {
		t.Fatalf("Send(slow_cancel): %v", err)
	}
	waitForState(t, sess, "working")
	if err := sess.Cancel(); err != nil {
		t.Fatalf("Cancel(working): %v", err)
	}
	waitForState(t, sess, "done")
	msgs, _ := sess.Messages()
	if got := msgs[len(msgs)-1].Text; got != "cancelled-ok" {
		t.Fatalf("cancel working reply = %q", got)
	}

	if err := sess.Send("permission_cancel"); err != nil {
		t.Fatalf("Send(permission_cancel): %v", err)
	}
	waitForState(t, sess, "blocked")
	if err := sess.Cancel(); err != nil {
		t.Fatalf("Cancel(blocked): %v", err)
	}
	waitForState(t, sess, "done")
	msgs, _ = sess.Messages()
	if got := msgs[len(msgs)-1].Text; got != "perm:cancelled" {
		t.Fatalf("cancel blocked reply = %q", got)
	}
}

func TestStopWhileBlockedUnblocksCleanly(t *testing.T) {
	m := newTestManager(t, false, nil, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	snap, err := m.Create(ctx, "fake", t.TempDir(), false, "")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sess, _ := m.Get(snap.Key)
	if err := sess.Send("permission"); err != nil {
		t.Fatalf("Send(permission): %v", err)
	}
	waitForState(t, sess, "blocked")
	if err := m.Stop(snap.Key); err != nil {
		t.Fatalf("Stop while blocked: %v", err)
	}
	if st := sess.State(); st.State != "stopped" || st.Prompt != nil {
		t.Fatalf("state after Stop = %+v", st)
	}
}

func TestRexBlockStrippedAndStopShutdown(t *testing.T) {
	t.Setenv("REX_BLOCK", "parent-rex-block-99")
	m := newTestManager(t, false, nil, func(_, _ string) []MCPServer {
		return []MCPServer{{Name: "test-mcp", Command: "true"}}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	snap, err := m.Create(ctx, "fake", t.TempDir(), false, "")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sess, _ := m.Get(snap.Key)
	if err := sess.Send("check_env"); err != nil {
		t.Fatalf("Send(check_env): %v", err)
	}
	waitForState(t, sess, "done")
	msgs, _ := sess.Messages()
	if got := msgs[len(msgs)-1].Text; got != "rex_block=false mcp=1" {
		t.Fatalf("env check = %q, want rex_block=false mcp=1", got)
	}

	if err := m.Stop(snap.Key); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if _, ok := m.Get(snap.Key); ok || len(m.List()) != 0 {
		t.Fatal("session still present after Stop")
	}
	if err := m.Stop(snap.Key); err != ErrNotFound {
		t.Fatalf("second Stop err = %v, want ErrNotFound", err)
	}
	raw, err := os.ReadFile(filepath.Join(os.Getenv("HOME"), ".local/state/agentdesk/acp.json"))
	if err != nil {
		t.Fatalf("read acp.json: %v", err)
	}
	var recs []SessionRecord
	if err := json.Unmarshal(raw, &recs); err != nil || len(recs) != 1 || recs[0].State != "stopped" {
		t.Fatalf("persisted records = %+v err=%v", recs, err)
	}
	if _, err := os.Stat(m.historyPath(snap.Key)); !os.IsNotExist(err) {
		t.Fatalf("history file still exists after explicit Stop: %v", err)
	}
}

func makeCountingProviders(legacy bool, spawns *int, mu *sync.Mutex) map[string]Provider {
	args := []string{os.Args[0], "-test.run=^TestHelperACPProcess$", "--"}
	if legacy {
		args = append(args, "--legacy")
	}
	return map[string]Provider{
		"fake": {
			Name: "fake",
			Argv: func(bypass bool) []string {
				mu.Lock()
				*spawns++
				mu.Unlock()
				out := append([]string(nil), args...)
				if bypass {
					out = append(out, "--bypass")
				}
				return out
			},
		},
	}
}

func TestPersistenceDormantPassiveReadAndLazyResume(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(helperEnv, "1")
	t.Setenv("FAKE_ACP_SESSION_ID", "sess-persist")
	t.Setenv("FAKE_ACP_RESUME_MODE", "load-replay")

	var mu sync.Mutex
	spawns := 0
	providers := makeCountingProviders(false, &spawns, &mu)

	m1 := NewManagerWithProviders(providers, nil, nil)
	m1.debounce = 5 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	dir := t.TempDir()
	snap, err := m1.Create(ctx, "fake", dir, false, "agentdesk/persist")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sess1, _ := m1.Get(snap.Key)
	if err := sess1.Send("first turn"); err != nil {
		t.Fatalf("Send: %v", err)
	}
	waitForState(t, sess1, "done")
	m1.Shutdown()

	// History file exists with 0600 permissions.
	assertStateFileMode(t, m1.historyPath(snap.Key))

	// Restart manager: dormant session must surface with zero spawns.
	spawnsBefore := spawns
	m2 := NewManagerWithProviders(providers, nil, nil)
	m2.debounce = 5 * time.Millisecond
	t.Cleanup(m2.Shutdown)

	if spawns != spawnsBefore {
		t.Fatalf("startup spawned %d processes, want 0", spawns-spawnsBefore)
	}
	list := m2.List()
	if len(list) != 1 || list[0].Key != snap.Key || !list[0].Dormant || list[0].State != "idle" {
		t.Fatalf("dormant List() = %+v", list)
	}
	if _, live := m2.Get(snap.Key); live {
		t.Fatal("dormant session should not be in live Get()")
	}
	msgs, rev, ok := m2.Messages(snap.Key)
	if !ok || len(msgs) != 2 || msgs[1].Text != "echo:first turn" || rev == 0 {
		t.Fatalf("passive Messages() = ok:%v rev:%d msgs:%+v", ok, rev, msgs)
	}
	if spawns != spawnsBefore {
		t.Fatalf("passive Messages() spawned %d processes, want 0", spawns-spawnsBefore)
	}

	// Concurrent GetOrResume spawns only once and adopts session/load replay.
	var wg sync.WaitGroup
	got := make([]*Session, 2)
	errs := make([]error, 2)
	for i := range 2 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			got[idx], errs[idx] = m2.GetOrResume(ctx, snap.Key)
		}(i)
	}
	wg.Wait()
	if errs[0] != nil || errs[1] != nil || got[0] == nil || got[0] != got[1] {
		t.Fatalf("concurrent GetOrResume = (%v,%v) (%v,%v)", got[0], got[1], errs[0], errs[1])
	}
	if spawns != spawnsBefore+1 {
		t.Fatalf("concurrent GetOrResume spawned %d processes, want 1", spawns-spawnsBefore)
	}
	replayed, _, _ := m2.Messages(snap.Key)
	if len(replayed) != 2 || replayed[0].Kind != transcript.KindUser || replayed[0].Text != "replayed prompt" || replayed[1].Text != "replayed answer" {
		t.Fatalf("replayed messages = %+v", replayed)
	}
	if st := got[0].State(); st.Dormant || st.Key != snap.Key {
		t.Fatalf("resumed snapshot = %+v", st)
	}
}

func TestLazyResumeFallbacksAndDormantStop(t *testing.T) {
	for _, tc := range []struct {
		name       string
		resumeMode string
		newID      string
		wantID     string
	}{
		{name: "resume_fallback", resumeMode: "resume", newID: "sess-fb", wantID: "sess-fb"},
		{name: "new_fallback_keeps_key", resumeMode: "new-only", newID: "sess-rotated", wantID: "sess-rotated"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			t.Setenv(helperEnv, "1")
			t.Setenv("FAKE_ACP_SESSION_ID", "sess-fb")
			t.Setenv("FAKE_ACP_RESUME_MODE", tc.resumeMode)

			var mu sync.Mutex
			spawns := 0
			providers := makeCountingProviders(false, &spawns, &mu)
			m1 := NewManagerWithProviders(providers, nil, nil)
			m1.debounce = 5 * time.Millisecond
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			snap, err := m1.Create(ctx, "fake", t.TempDir(), false, "")
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			s1, _ := m1.Get(snap.Key)
			if err := s1.Send("hello"); err != nil {
				t.Fatalf("Send: %v", err)
			}
			waitForState(t, s1, "done")
			m1.Shutdown()

			t.Setenv("FAKE_ACP_SESSION_ID", tc.newID)
			m2 := NewManagerWithProviders(providers, nil, nil)
			m2.debounce = 5 * time.Millisecond
			t.Cleanup(m2.Shutdown)

			s2, err := m2.GetOrResume(ctx, snap.Key)
			if err != nil {
				t.Fatalf("GetOrResume(%s): %v", tc.resumeMode, err)
			}
			if s2.Key() != snap.Key || s2.SessionID() != tc.wantID {
				t.Fatalf("resumed key=%q id=%q, want key=%q id=%q", s2.Key(), s2.SessionID(), snap.Key, tc.wantID)
			}
			msgs, _, _ := m2.Messages(snap.Key)
			if len(msgs) != 2 || msgs[1].Text != "echo:hello" {
				t.Fatalf("preserved local history = %+v", msgs)
			}
			if err := s2.Send("after resume"); err != nil {
				t.Fatalf("Send after resume: %v", err)
			}
			waitForState(t, s2, "done")
			msgs2, _, _ := m2.Messages(snap.Key)
			if len(msgs2) != 4 || msgs2[3].Text != "echo:after resume" {
				t.Fatalf("messages after resume = %+v", msgs2)
			}
		})
	}

	// Stopping a dormant session without spawning removes history and hides it from List().
	t.Run("stop_dormant", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		t.Setenv(helperEnv, "1")
		var mu sync.Mutex
		spawns := 0
		providers := makeCountingProviders(false, &spawns, &mu)
		m1 := NewManagerWithProviders(providers, nil, nil)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		snap, err := m1.Create(ctx, "fake", t.TempDir(), false, "")
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		s1, _ := m1.Get(snap.Key)
		_ = s1.Send("bye")
		waitForState(t, s1, "done")
		m1.Shutdown()

		spawnsBefore := spawns
		m2 := NewManagerWithProviders(providers, nil, nil)
		t.Cleanup(m2.Shutdown)
		if err := m2.Stop(snap.Key); err != nil {
			t.Fatalf("Stop dormant: %v", err)
		}
		if spawns != spawnsBefore {
			t.Fatalf("Stop dormant spawned %d processes", spawns-spawnsBefore)
		}
		if len(m2.List()) != 0 {
			t.Fatalf("List after dormant Stop = %+v", m2.List())
		}
		if err := m2.Stop(snap.Key); err != ErrNotFound {
			t.Fatalf("second Stop dormant = %v, want ErrNotFound", err)
		}
	})
}

func TestTakeDeltaIncrementalTail(t *testing.T) {
	m := newTestManager(t, false, nil, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	snap, err := m.Create(ctx, "fake", t.TempDir(), false, "")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sess, _ := m.Get(snap.Key)
	if err := sess.Send("first"); err != nil {
		t.Fatalf("Send(first): %v", err)
	}
	waitForState(t, sess, "done")
	d1 := sess.TakeDelta()
	if d1 == nil || d1.BaseRev != 0 || d1.From != 0 || len(d1.Messages) != 2 {
		t.Fatalf("first delta = %+v", d1)
	}
	if sess.TakeDelta() != nil {
		t.Fatal("expected nil delta immediately after TakeDelta")
	}
	if err := sess.Send("second"); err != nil {
		t.Fatalf("Send(second): %v", err)
	}
	waitForState(t, sess, "done")
	d2 := sess.TakeDelta()
	if d2 == nil || d2.BaseRev != d1.Size || d2.From != 2 || d2.Total != 4 || len(d2.Messages) != 2 || d2.Messages[1].Text != "echo:second" {
		t.Fatalf("second delta = %+v (d1.Size=%d)", d2, d1.Size)
	}
}

func TestDefaultProvidersGrokBypassFlagOrder(t *testing.T) {
	p := DefaultProviders()
	got := p["grok"].Argv(true)
	want := []string{"grok", "agent", "--always-approve", "stdio"}
	if !slices.Equal(got, want) {
		t.Fatalf("grok bypass argv = %v, want %v", got, want)
	}
}

func TestManagerAuthenticatesOnAuthRequired(t *testing.T) {
	t.Setenv("FAKE_ACP_REQUIRE_AUTH", "1")
	m := newTestManager(t, false, nil, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	snap, err := m.Create(ctx, "fake", t.TempDir(), false, "")
	if err != nil {
		t.Fatalf("Create with auth-required provider failed: %v", err)
	}
	if snap.SessionID != "sess-1" {
		t.Fatalf("SessionID = %q, want sess-1", snap.SessionID)
	}
}

func TestResolveCommandFindsLocalBin(t *testing.T) {
	home := t.TempDir()
	localBin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(localBin, 0o700); err != nil {
		t.Fatal(err)
	}
	cand := filepath.Join(localBin, "fake-acp-cli")
	if err := os.WriteFile(cand, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("PATH", filepath.Join(home, "empty-path"))
	if got := resolveCommand("fake-acp-cli"); got != cand {
		t.Fatalf("resolveCommand = %q, want %q", got, cand)
	}
}
