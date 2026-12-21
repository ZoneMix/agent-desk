package server

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"agentdesk/internal/acp"
)

const serverACPHelperEnv = "GO_WANT_SERVER_ACP_HELPER"

func TestHelperServerACPProcess(t *testing.T) {
	if os.Getenv(serverACPHelperEnv) != "1" {
		return
	}
	bypass := slices.Contains(os.Args, "--bypass")
	id := fmt.Sprintf("sess-%d", os.Getpid())
	if v := strings.TrimSpace(os.Getenv("FAKE_SERVER_ACP_ID")); v != "" {
		id = v
	}
	s := newFakeServerACP(id, bypass)
	s.serve()
	os.Exit(0)
}

type fakeServerACP struct {
	sessID   string
	bypass   bool
	writeMu  sync.Mutex
	mu       sync.Mutex
	mcpCount int
	opts     []acp.ConfigOption
	permCh   map[string]chan acp.PermissionOutcome
	cancelCh chan struct{}
}

func newFakeServerACP(sessID string, bypass bool) *fakeServerACP {
	mode := "default"
	if bypass {
		mode = "auto"
	}
	return &fakeServerACP{
		sessID: sessID,
		bypass: bypass,
		opts: []acp.ConfigOption{
			{
				ID: "model", Name: "Model", Category: "model", Type: "select", CurrentValue: "model-a",
				Options: []acp.ConfigOptionValue{
					{Value: "model-a", Name: "Model A"},
					{Value: "model-b", Name: "Model B"},
					{Value: "provider/custom-model:v1", Name: "Custom Model"},
				},
			},
			{
				ID: "thought_level", Name: "Thinking", Category: "thought_level", Type: "select", CurrentValue: "medium",
				Options: []acp.ConfigOptionValue{
					{Value: "low", Name: "Low"},
					{Value: "medium", Name: "Medium"},
					{Value: "high", Name: "High"},
				},
			},
			{
				ID: "mode", Name: "Mode", Category: "mode", Type: "select", CurrentValue: mode,
				Options: []acp.ConfigOptionValue{
					{Value: "default", Name: "Manual"},
					{Value: "accept-edits", Name: "Accept Edits"},
					{Value: "auto", Name: "Auto"},
					{Value: "plan", Name: "Plan"},
				},
			},
		},
		permCh: map[string]chan acp.PermissionOutcome{},
	}
}

func (s *fakeServerACP) serve() {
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

func (s *fakeServerACP) send(v any) {
	data, _ := json.Marshal(v)
	data = append(data, '\n')
	s.writeMu.Lock()
	_, _ = os.Stdout.Write(data)
	s.writeMu.Unlock()
}

func (s *fakeServerACP) sendResult(id json.RawMessage, result any) {
	s.send(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

func (s *fakeServerACP) sendUpdate(u acp.SessionUpdate) {
	s.send(map[string]any{
		"jsonrpc": "2.0",
		"method":  acp.MethodSessionUpdate,
		"params":  acp.SessionUpdateParams{SessionID: s.sessID, Update: u},
	})
}

func (s *fakeServerACP) emitText(text string) {
	raw, _ := json.Marshal(acp.ContentBlock{Type: "text", Text: text})
	s.sendUpdate(acp.SessionUpdate{SessionUpdate: acp.UpdateAgentMessageChunk, Content: raw})
}

func (s *fakeServerACP) handleLine(line []byte) {
	var msg struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
		Result json.RawMessage `json:"result"`
	}
	if json.Unmarshal(line, &msg) != nil {
		return
	}
	if msg.Method == "" && len(bytes.TrimSpace(msg.ID)) > 0 {
		s.handleReply(msg.ID, msg.Result)
		return
	}
	switch msg.Method {
	case acp.MethodInitialize:
		s.sendResult(msg.ID, acp.InitializeResult{ProtocolVersion: acp.ProtocolVersion})
	case acp.MethodSessionNew:
		s.handleNew(msg.ID, msg.Params)
	case acp.MethodSessionLoad:
		s.handleLoad(msg.ID, msg.Params)
	case acp.MethodSessionSetConfigOption:
		s.handleSetConfig(msg.ID, msg.Params)
	case acp.MethodSessionCancel:
		s.handleCancel()
	case acp.MethodSessionPrompt:
		s.startPrompt(msg.ID, msg.Params)
	}
}

func (s *fakeServerACP) handleNew(id, raw json.RawMessage) {
	var p acp.NewSessionParams
	_ = json.Unmarshal(raw, &p)
	s.mu.Lock()
	s.mcpCount = len(p.MCPServers)
	opts := append([]acp.ConfigOption(nil), s.opts...)
	s.mu.Unlock()
	s.sendUpdate(acp.SessionUpdate{
		SessionUpdate: acp.UpdateAvailableCommands,
		AvailableCommands: []acp.AvailableCommand{
			{Name: "acp-review", Description: "ACP review command"},
		},
	})
	s.sendResult(id, acp.NewSessionResult{SessionID: s.sessID, ConfigOptions: opts})
}

func (s *fakeServerACP) handleLoad(id, raw json.RawMessage) {
	var p acp.LoadSessionParams
	_ = json.Unmarshal(raw, &p)
	s.mu.Lock()
	if p.SessionID != "" {
		s.sessID = p.SessionID
	}
	s.mcpCount = len(p.MCPServers)
	opts := append([]acp.ConfigOption(nil), s.opts...)
	s.mu.Unlock()
	s.sendResult(id, acp.NewSessionResult{SessionID: s.sessID, ConfigOptions: opts})
}

func (s *fakeServerACP) handleSetConfig(id, raw json.RawMessage) {
	var p acp.SetConfigOptionParams
	_ = json.Unmarshal(raw, &p)
	s.mu.Lock()
	for i := range s.opts {
		if s.opts[i].ID == p.ConfigID {
			s.opts[i].CurrentValue = p.Value
		}
	}
	opts := append([]acp.ConfigOption(nil), s.opts...)
	s.mu.Unlock()
	s.sendResult(id, acp.SetConfigOptionResult{ConfigOptions: opts})
}

func (s *fakeServerACP) handleCancel() {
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

func (s *fakeServerACP) handleReply(id, raw json.RawMessage) {
	var res acp.RequestPermissionResult
	if json.Unmarshal(raw, &res) != nil {
		return
	}
	key := strings.TrimSpace(string(id))
	s.mu.Lock()
	ch := s.permCh[key]
	delete(s.permCh, key)
	s.mu.Unlock()
	if ch != nil {
		ch <- res.Outcome
	}
}

func (s *fakeServerACP) startPrompt(id, raw json.RawMessage) {
	var p acp.PromptParams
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

func (s *fakeServerACP) runPrompt(id json.RawMessage, text string, cancelCh <-chan struct{}, mcpCount int) {
	switch text {
	case "permission":
		out := s.requestPerm("perm-1")
		s.emitText(fmt.Sprintf("perm:%s:%s", out.Outcome, out.OptionID))
		s.sendResult(id, acp.PromptResult{StopReason: "end_turn"})
	case "slow_cancel":
		<-cancelCh
		s.emitText("cancelled-ok")
		s.sendResult(id, acp.PromptResult{StopReason: "cancelled"})
	case "meta":
		s.emitText(fmt.Sprintf("bypass=%v mcp=%d", s.bypass, mcpCount))
		s.sendResult(id, acp.PromptResult{StopReason: "end_turn"})
	default:
		s.emitText("echo:" + text)
		s.sendResult(id, acp.PromptResult{StopReason: "end_turn"})
	}
}

func (s *fakeServerACP) requestPerm(reqID string) acp.PermissionOutcome {
	ch := make(chan acp.PermissionOutcome, 1)
	s.mu.Lock()
	s.permCh[fmt.Sprintf("%q", reqID)] = ch
	s.mu.Unlock()
	s.send(map[string]any{
		"jsonrpc": "2.0",
		"id":      reqID,
		"method":  acp.MethodSessionRequestPermission,
		"params": acp.RequestPermissionParams{
			SessionID: s.sessID,
			ToolCall:  &acp.PermissionToolCall{ToolCallID: "tc-1", Title: "Run tests", Kind: "execute"},
			Options: []acp.PermissionOption{
				{OptionID: "allow_once", Name: "Allow once", Kind: "allow_once"},
				{OptionID: "reject_once", Name: "Reject", Kind: "reject_once"},
			},
		},
	})
	return <-ch
}

func wireFakeACP(t *testing.T, env *testEnv) {
	t.Helper()
	t.Setenv(serverACPHelperEnv, "1")
	baseArgs := []string{os.Args[0], "-test.run=^TestHelperServerACPProcess$", "--"}
	providers := map[string]acp.Provider{
		"agy": {
			Name: "agy",
			Argv: func(bypass bool) []string {
				out := append([]string(nil), baseArgs...)
				if bypass {
					out = append(out, "--bypass")
				}
				return out
			},
		},
	}
	m := acp.NewManagerWithProviders(providers, env.eng.onACPChange, buildACPMCPServers)
	env.eng.SetACPManager(m)
}

func waitACPState(t *testing.T, env *testEnv, key, want string) acp.Snapshot {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if sess, ok := env.eng.acpManager().Get(key); ok {
			if snap := sess.State(); snap.State == want {
				return snap
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for ACP %s state %q", key, want)
	return acp.Snapshot{}
}

func initGitRepo(t *testing.T, dir string) {
	t.Helper()
	mkdir(t, dir)
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Tester", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Tester", "GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init", "-b", "main")
	// The server commits in this repo without the env above, and CI has no global identity.
	runGit("config", "user.name", "Tester")
	runGit("config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("hello\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit("add", "README.md")
	runGit("commit", "-m", "initial")
}

func TestACPNewSendSettingsSlashStop(t *testing.T) {
	env := newTestEnv(t)
	wireFakeACP(t, env)
	repo := filepath.Join(env.home, "repo")
	initGitRepo(t, repo)

	if status, _ := env.call("POST", "/api/new", cookieCred, map[string]any{
		"agent": "claude", "dir": repo, "transport": "acp",
	}); status != http.StatusBadRequest {
		t.Fatalf("unsupported ACP agent: status %d, want 400", status)
	}

	status, created := env.call("POST", "/api/new", cookieCred, map[string]any{
		"agent": "agy", "dir": repo, "transport": "acp", "worktree": true, "label": "feat-acp",
	})
	if status != http.StatusOK {
		t.Fatalf("POST /api/new ACP: %d %v", status, created)
	}
	key, _ := created["key"].(string)
	branch, _ := created["worktree"].(string)
	if !isACPKey(key) || !strings.HasPrefix(branch, "agentdesk/feat-acp-") {
		t.Fatalf("created = %v", created)
	}

	got := chatByKey(t, env.eng.State(), key)
	if got.Transport != "acp" || got.WorktreeBranch != branch || len(got.ConfigOptions) != 3 || !got.InPane {
		t.Fatalf("initial ChatView = %+v", got)
	}

	assertACPSettingsAndSlash(t, env, key)
	assertACPSendMessagesAndRename(t, env, key)
	assertACPStop(t, env, key)
}

func assertACPSettingsAndSlash(t *testing.T, env *testEnv, key string) {
	t.Helper()
	if status, body := env.call("POST", "/api/model", cookieCred, map[string]any{"key": key, "value": "provider/custom-model:v1"}); status != http.StatusOK {
		t.Fatalf("POST /api/model config option: %d %v", status, body)
	}
	if status, _ := env.call("POST", "/api/model", cookieCred, map[string]any{"key": key, "value": "bad model!"}); status != http.StatusBadRequest {
		t.Fatalf("POST /api/model invalid: %d, want 400", status)
	}
	if status, body := env.call("POST", "/api/effort", cookieCred, map[string]any{"key": key, "value": "high"}); status != http.StatusOK {
		t.Fatalf("POST /api/effort: %d %v", status, body)
	}
	if status, _ := env.call("POST", "/api/effort", cookieCred, map[string]any{"key": key, "value": "ultra"}); status != http.StatusBadRequest {
		t.Fatalf("POST /api/effort invalid: %d, want 400", status)
	}
	if status, body := env.call("POST", "/api/mode", cookieCred, map[string]any{"key": key, "value": "acceptEdits"}); status != http.StatusOK || body["mode"] != "acceptEdits" {
		t.Fatalf("POST /api/mode acceptEdits: %d %v", status, body)
	}
	if status, _ := env.call("POST", "/api/mode", cookieCred, map[string]any{"key": key, "value": bypassMode}); status != http.StatusBadRequest {
		t.Fatalf("POST /api/mode bypass: %d, want 400", status)
	}

	got := chatByKey(t, env.eng.State(), key)
	if got.Model != "provider/custom-model:v1" || got.Effort != "high" || got.Mode != "acceptEdits" {
		t.Fatalf("settings after update = model:%q effort:%q mode:%q", got.Model, got.Effort, got.Mode)
	}

	status, slashBody := env.call("GET", "/api/slash?key="+url.QueryEscape(key), cookieCred, nil)
	if status != http.StatusOK {
		t.Fatalf("GET /api/slash: %d %v", status, slashBody)
	}
	items, _ := slashBody["items"].([]any)
	found := false
	for _, it := range items {
		if it.(map[string]any)["Command"] == "/acp-review" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected /acp-review in slash items: %v", items)
	}
}

func assertACPSendMessagesAndRename(t *testing.T, env *testEnv, key string) {
	t.Helper()
	if status, _ := env.call("POST", "/api/send", bearerCred, map[string]any{"key": key, "text": "/compact"}); status != http.StatusForbidden {
		t.Fatalf("bearer command to ACP: %d, want 403", status)
	}
	if status, body := env.call("POST", "/api/send", cookieCred, map[string]any{"key": key, "text": "Fix the bug"}); status != http.StatusOK {
		t.Fatalf("POST /api/send: %d %v", status, body)
	}
	waitACPState(t, env, key, "done")

	status, msgBody := env.call("GET", "/api/messages?key="+url.QueryEscape(key), cookieCred, nil)
	if status != http.StatusOK {
		t.Fatalf("GET /api/messages: %d %v", status, msgBody)
	}
	msgs, _ := msgBody["messages"].([]any)
	if len(msgs) != 2 || msgs[1].(map[string]any)["text"] != "echo:Fix the bug" {
		t.Fatalf("messages = %v", msgs)
	}
	if status, _ := env.call("GET", "/api/messages?earlier=1&key="+url.QueryEscape(key), cookieCred, nil); status != http.StatusOK {
		t.Fatalf("GET /api/messages earlier: %d", status)
	}
	if status, body := env.call("POST", "/api/rename", cookieCred, map[string]any{"key": key, "title": "My ACP Chat"}); status != http.StatusOK {
		t.Fatalf("POST /api/rename: %d %v", status, body)
	}
	if got := chatByKey(t, env.eng.State(), key); got.Title != "My ACP Chat" {
		t.Fatalf("renamed title = %q, want My ACP Chat", got.Title)
	}
}

func assertACPStop(t *testing.T, env *testEnv, key string) {
	t.Helper()
	if status, body := env.call("POST", "/api/stop", cookieCred, map[string]any{"key": key}); status != http.StatusOK {
		t.Fatalf("POST /api/stop: %d %v", status, body)
	}
	if _, ok := env.eng.acpManager().Get(key); ok {
		t.Fatal("ACP session still live after stop")
	}
	if status, _ := env.call("POST", "/api/stop", cookieCred, map[string]any{"key": key}); status != http.StatusNotFound {
		t.Fatalf("second stop: %d, want 404", status)
	}
}

func TestACPAnswerCancelQueueAndTodos(t *testing.T) {
	env := newTestEnv(t)
	wireFakeACP(t, env)
	dir := filepath.Join(env.home, "proj")
	mkdir(t, dir)

	status, created := env.call("POST", "/api/new", cookieCred, map[string]any{"agent": "agy", "dir": dir, "transport": "acp"})
	if status != http.StatusOK {
		t.Fatalf("new ACP: %d %v", status, created)
	}
	key := created["key"].(string)

	// Permission flow + bearer refusal on /api/answer.
	if status, body := env.call("POST", "/api/send", cookieCred, map[string]any{"key": key, "text": "permission"}); status != http.StatusOK {
		t.Fatalf("send permission: %d %v", status, body)
	}
	waitACPState(t, env, key, "blocked")
	if status, _ := env.call("POST", "/api/answer", bearerCred, map[string]any{"key": key, "n": 1}); status != http.StatusForbidden {
		t.Fatalf("bearer /api/answer: %d, want 403", status)
	}
	// Queue a follow-up while blocked; it must wait until done, then drain via sess.Send.
	if status, body := env.call("POST", "/api/queue/add", cookieCred, map[string]any{"key": key, "text": "queued follow-up"}); status != http.StatusOK {
		t.Fatalf("queue add ACP: %d %v", status, body)
	}
	if status, body := env.call("POST", "/api/answer", cookieCred, map[string]any{"key": key, "n": 1}); status != http.StatusOK {
		t.Fatalf("cookie /api/answer: %d %v", status, body)
	}
	waitForACPMessage(t, env, key, "echo:queued follow-up")
	waitACPState(t, env, key, "done")
	waitQueueFree(t, env, key)

	// Cancel via /api/key escape.
	if status, body := env.call("POST", "/api/send", cookieCred, map[string]any{"key": key, "text": "slow_cancel"}); status != http.StatusOK {
		t.Fatalf("send slow_cancel: %d %v", status, body)
	}
	waitACPState(t, env, key, "working")
	if status, body := env.call("POST", "/api/key", bearerCred, map[string]any{"key": key, "name": "escape"}); status != http.StatusOK {
		t.Fatalf("escape cancel: %d %v", status, body)
	}
	waitForACPMessage(t, env, key, "cancelled-ok")
	waitACPState(t, env, key, "done")

	assertACPTodos(t, env, key, dir)
}

// The agent can answer a queued message before the queue confirms its pickup,
// and a direct send is refused until then.
func waitQueueFree(t *testing.T, env *testEnv, key string) {
	t.Helper()
	o := env.eng.queue
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		o.mu.Lock()
		free := !o.lines[key].holds() && len(o.state.Chats[key]) == 0
		o.mu.Unlock()
		if free {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for the queue of %s to free up", key)
}

func waitForACPMessage(t *testing.T, env *testEnv, key, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		msgs, _, ok := env.eng.acpManager().Messages(key)
		if ok {
			for _, m := range msgs {
				if m.Text == want {
					return
				}
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for ACP message %q", want)
}

func assertACPTodos(t *testing.T, env *testEnv, key, dir string) {
	t.Helper()
	items := listRequests(env, key)
	if len(items) < 2 {
		t.Fatalf("expected tracked ACP requests, got %v", items)
	}
	id := items[0]["id"]
	// todoAgent with explicit chat key "acp:..."
	status, body := env.call("POST", "/api/todos/agent", bearerCred, map[string]any{
		"chat": key, "op": "done", "id": id, "note": "handled via MCP",
	})
	if status != http.StatusOK {
		t.Fatalf("todoAgent chat=acp: %d %v", status, body)
	}
	// todoAgent resolved via cwd matching live ACP session.
	status, listBody := env.call("POST", "/api/todos/agent", bearerCred, map[string]any{
		"cwd": dir, "op": "list",
	})
	if status != http.StatusOK || listBody["chat"] != key {
		t.Fatalf("todoAgent cwd resolution: %d %v", status, listBody)
	}
	got := chatByKey(t, env.eng.State(), key)
	if got.Requests == nil || got.Requests.Done < 1 {
		t.Fatalf("ACP header request counts = %+v", got.Requests)
	}
}

func TestACPBearerRefusalsAndMCPBuilder(t *testing.T) {
	env := newTestEnv(t)
	wireFakeACP(t, env)
	dir := filepath.Join(env.home, "proj")
	mkdir(t, dir)

	// Bypass ACP /api/new refused for bearer and unconfirmed cookie.
	if status, _ := env.call("POST", "/api/new", bearerCred, map[string]any{
		"agent": "agy", "dir": dir, "transport": "acp", "bypass": true, "confirm": bypassConfirm,
	}); status != http.StatusForbidden {
		t.Fatalf("bearer ACP bypass /api/new: %d, want 403", status)
	}
	if status, _ := env.call("POST", "/api/new", cookieCred, map[string]any{
		"agent": "agy", "dir": dir, "transport": "acp", "bypass": true, "confirm": "wrong",
	}); status != http.StatusForbidden {
		t.Fatalf("unconfirmed ACP bypass /api/new: %d, want 403", status)
	}

	status, created := env.call("POST", "/api/new", cookieCred, map[string]any{
		"agent": "agy", "dir": dir, "transport": "acp", "bypass": true, "confirm": bypassConfirm,
	})
	if status != http.StatusOK {
		t.Fatalf("confirmed ACP bypass /api/new: %d %v", status, created)
	}
	key := created["key"].(string)

	for _, c := range []struct {
		path string
		body map[string]any
	}{
		{"/api/mode", map[string]any{"key": key, "value": "plan"}},
		{"/api/mode", map[string]any{"key": key, "value": bypassMode}},
		{"/api/answer", map[string]any{"key": key, "n": 1}},
		{"/api/model", map[string]any{"key": key, "value": "model-b"}},
		{"/api/effort", map[string]any{"key": key, "value": "high"}},
		{"/api/bypass", map[string]any{"key": key, "confirm": bypassConfirm}},
	} {
		if st, body := env.call("POST", c.path, bearerCred, c.body); st != http.StatusForbidden {
			t.Errorf("bearer %s on ACP: status %d, want 403 (%v)", c.path, st, body)
		}
	}

	// Archive with stop=true stops the ACP session and records it archived.
	if status, body := env.call("POST", "/api/archive", cookieCred, map[string]any{"key": key, "stop": true}); status != http.StatusOK {
		t.Fatalf("archive+stop ACP: %d %v", status, body)
	}
	if _, ok := env.eng.acpManager().Get(key); ok {
		t.Fatal("ACP session still live after archive with stop=true")
	}

	// MCP builder omits gracefully when adesk is absent, attaches when present.
	t.Setenv("PATH", t.TempDir())
	if got := buildACPMCPServers("", dir); len(got) != 0 {
		t.Fatalf("expected no MCP server when adesk absent, got %+v", got)
	}
	fakeAdesk := filepath.Join(env.home, ".local", "bin", "adesk")
	if err := os.WriteFile(fakeAdesk, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	got := buildACPMCPServers("", dir)
	if len(got) != 1 || got[0].Name != "agent-desk" || got[0].Command != fakeAdesk || !slices.Equal(got[0].Args, []string{"mcp"}) {
		t.Fatalf("unexpected MCP server config: %+v", got)
	}
	if len(got[0].Env) != 1 || got[0].Env[0].Name != "AGENTDESK_CWD" || got[0].Env[0].Value != dir {
		t.Fatalf("unexpected MCP env: %+v", got[0].Env)
	}
}

func TestACPDormantRestartResumeAndDeltaSSE(t *testing.T) {
	env := newTestEnv(t)
	wireFakeACP(t, env)
	repo := filepath.Join(env.home, "repo")
	initGitRepo(t, repo)

	status, created := env.call("POST", "/api/new", cookieCred, map[string]any{"agent": "agy", "dir": repo, "transport": "acp"})
	if status != http.StatusOK {
		t.Fatalf("new ACP: %d %v", status, created)
	}
	key := created["key"].(string)

	// Subscribe to SSE before sending to assert incremental chat_delta emission.
	evCh, unsub := env.eng.Subscribe()
	defer unsub()

	if status, body := env.call("POST", "/api/send", cookieCred, map[string]any{"key": key, "text": "before restart"}); status != http.StatusOK {
		t.Fatalf("send before restart: %d %v", status, body)
	}
	waitACPState(t, env, key, "done")

	sawDelta := false
	deadline := time.After(2 * time.Second)
	for !sawDelta {
		select {
		case ev := <-evCh:
			if ev.Name == "chat_delta" {
				var payload struct {
					Key      string `json:"key"`
					Messages []any  `json:"messages"`
				}
				if json.Unmarshal(ev.Data, &payload) == nil && payload.Key == key && len(payload.Messages) > 0 {
					sawDelta = true
				}
			}
		case <-deadline:
			t.Fatal("timed out waiting for chat_delta SSE event")
		}
	}

	// Simulate server restart: shut down manager and replace with a fresh one reading disk.
	wireFakeACP(t, env)
	if _, live := env.eng.acpManager().Get(key); live {
		t.Fatal("expected dormant session after restart, got live session")
	}
	view := chatByKey(t, env.eng.State(), key)
	if !view.Dormant || view.State != "idle" || !view.InPane {
		t.Fatalf("dormant ChatView = %+v", view)
	}

	// Passive endpoints work without spawning a subprocess.
	if st, msgBody := env.call("GET", "/api/messages?key="+url.QueryEscape(key), cookieCred, nil); st != http.StatusOK {
		t.Fatalf("GET /api/messages dormant: %d %v", st, msgBody)
	} else if msgs, _ := msgBody["messages"].([]any); len(msgs) != 2 {
		t.Fatalf("dormant messages = %v", msgs)
	}
	if st, body := env.call("GET", "/api/diff?key="+url.QueryEscape(key), cookieCred, nil); st != http.StatusOK {
		t.Fatalf("GET /api/diff dormant: %d %v", st, body)
	}
	if st, body := env.call("GET", "/api/slash?key="+url.QueryEscape(key), cookieCred, nil); st != http.StatusOK {
		t.Fatalf("GET /api/slash dormant: %d %v", st, body)
	}
	if _, live := env.eng.acpManager().Get(key); live {
		t.Fatal("passive GET routes must not spawn a dormant ACP session")
	}

	// Queueing a message (the web UI's send path) lazily resumes and delivers.
	if st, body := env.call("POST", "/api/queue/add", cookieCred, map[string]any{"key": key, "text": "after restart"}); st != http.StatusOK {
		t.Fatalf("POST /api/queue/add dormant: %d %v", st, body)
	}
	waitForACPMessage(t, env, key, "echo:after restart")
	waitACPState(t, env, key, "done")
	if _, live := env.eng.acpManager().Get(key); !live {
		t.Fatal("expected live ACP session after lazy resume")
	}
}
