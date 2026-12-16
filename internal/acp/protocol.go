// Package acp implements an Agent Client Protocol (ACP 1.0) stdio client,
// live session state accumulator, and multi-session manager.
package acp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"agentdesk/internal/screen"
	"agentdesk/internal/store"
	"agentdesk/internal/transcript"
)

const (
	ProtocolVersion = 1
	JSONRPCVersion  = "2.0"

	clientName    = "agent-desk"
	clientVersion = "0.1"

	MethodInitialize               = "initialize"
	MethodAuthenticate             = "authenticate"
	MethodSessionNew               = "session/new"
	MethodSessionLoad              = "session/load"
	MethodSessionResume            = "session/resume"
	MethodSessionPrompt            = "session/prompt"
	MethodSessionCancel            = "session/cancel"
	MethodSessionSetConfigOption   = "session/set_config_option"
	MethodSessionSetModel          = "session/set_model"
	MethodSessionSetMode           = "session/set_mode"
	MethodSessionUpdate            = "session/update"
	MethodSessionRequestPermission = "session/request_permission"

	RPCAuthRequired = -32000

	UpdateUserMessageChunk  = "user_message_chunk"
	UpdateAgentThoughtChunk = "agent_thought_chunk"
	UpdateAgentMessageChunk = "agent_message_chunk"
	UpdateToolCall          = "tool_call"
	UpdateToolCallUpdate    = "tool_call_update"
	UpdateConfigOption      = "config_option_update"
	UpdateAvailableCommands = "available_commands_update"
	UpdateSessionInfo       = "session_info_update"
	UpdateUsage             = "usage_update"
	UpdateCurrentMode       = "current_mode_update"

	maxToolInput  = 8 * 1024
	maxToolOutput = 16 * 1024
	previewLimit  = 90
)

// RPCError is a JSON-RPC 2.0 error object.
type RPCError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *RPCError) Error() string {
	if e == nil {
		return ""
	}
	if e.Code == 0 {
		return e.Message
	}
	return fmt.Sprintf("acp rpc error %d: %s", e.Code, e.Message)
}

type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcNotification struct {
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

func hasRPCID(raw json.RawMessage) bool {
	s := strings.TrimSpace(string(raw))
	return s != "" && s != "null"
}

type ClientCapabilities struct{}

type ClientInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type InitializeParams struct {
	ProtocolVersion    int                `json:"protocolVersion"`
	ClientCapabilities ClientCapabilities `json:"clientCapabilities"`
	ClientInfo         ClientInfo         `json:"clientInfo"`
}

type AgentInfo struct {
	Name    string `json:"name,omitempty"`
	Title   string `json:"title,omitempty"`
	Version string `json:"version,omitempty"`
}

type AuthMethod struct {
	ID          string `json:"id"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
}

type AuthenticateParams struct {
	MethodID string `json:"methodId"`
}

type InitializeResult struct {
	ProtocolVersion   int             `json:"protocolVersion"`
	AgentCapabilities json.RawMessage `json:"agentCapabilities,omitempty"`
	AgentInfo         *AgentInfo      `json:"agentInfo,omitempty"`
	AuthMethods       []AuthMethod    `json:"authMethods,omitempty"`
}

type EnvVar struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type HTTPHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// MCPServer describes an MCP server passed to session/new.
type MCPServer struct {
	Type    string       `json:"type,omitempty"`
	Name    string       `json:"name"`
	Command string       `json:"command,omitempty"`
	Args    []string     `json:"args,omitempty"`
	Env     []EnvVar     `json:"env,omitempty"`
	URL     string       `json:"url,omitempty"`
	Headers []HTTPHeader `json:"headers,omitempty"`
}

// MarshalJSON ensures required arrays serialize as [] rather than null.
func (s MCPServer) MarshalJSON() ([]byte, error) {
	if s.URL != "" {
		headers := s.Headers
		if headers == nil {
			headers = []HTTPHeader{}
		}
		typ := firstNonEmpty(s.Type, "http")
		return json.Marshal(struct {
			Type    string       `json:"type"`
			Name    string       `json:"name"`
			URL     string       `json:"url"`
			Headers []HTTPHeader `json:"headers"`
		}{typ, s.Name, s.URL, headers})
	}
	args, env := s.Args, s.Env
	if args == nil {
		args = []string{}
	}
	if env == nil {
		env = []EnvVar{}
	}
	return json.Marshal(struct {
		Type    string   `json:"type,omitempty"`
		Name    string   `json:"name"`
		Command string   `json:"command"`
		Args    []string `json:"args"`
		Env     []EnvVar `json:"env"`
	}{s.Type, s.Name, s.Command, args, env})
}

type NewSessionParams struct {
	Cwd        string      `json:"cwd"`
	MCPServers []MCPServer `json:"mcpServers"`
}

type LoadSessionParams struct {
	SessionID  string      `json:"sessionId"`
	Cwd        string      `json:"cwd"`
	MCPServers []MCPServer `json:"mcpServers"`
}

type ResumeSessionParams struct {
	SessionID  string      `json:"sessionId"`
	Cwd        string      `json:"cwd"`
	MCPServers []MCPServer `json:"mcpServers"`
}

type ModelInfo struct {
	ModelID     string `json:"modelId"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type ModelsState struct {
	CurrentModelID  string      `json:"currentModelId"`
	AvailableModels []ModelInfo `json:"availableModels,omitempty"`
}

type ModeInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type ModesState struct {
	CurrentModeID  string     `json:"currentModeId"`
	AvailableModes []ModeInfo `json:"availableModes,omitempty"`
}

type ConfigOptionValue struct {
	Value       string              `json:"value,omitempty"`
	Name        string              `json:"name"`
	Description string              `json:"description,omitempty"`
	Group       string              `json:"group,omitempty"`
	Options     []ConfigOptionValue `json:"options,omitempty"`
}

type ConfigOption struct {
	ID           string              `json:"id"`
	Name         string              `json:"name"`
	Description  string              `json:"description,omitempty"`
	Category     string              `json:"category,omitempty"`
	Type         string              `json:"type,omitempty"`
	CurrentValue string              `json:"currentValue"`
	Options      []ConfigOptionValue `json:"options,omitempty"`
}

// FlatOptions returns all selectable values, flattening any grouped options.
func (c ConfigOption) FlatOptions() []ConfigOptionValue {
	var out []ConfigOptionValue
	for _, opt := range c.Options {
		if len(opt.Options) > 0 {
			out = append(out, opt.Options...)
		} else {
			out = append(out, opt)
		}
	}
	return out
}

type NewSessionResult struct {
	SessionID     string         `json:"sessionId"`
	Models        *ModelsState   `json:"models,omitempty"`
	Modes         *ModesState    `json:"modes,omitempty"`
	ConfigOptions []ConfigOption `json:"configOptions,omitempty"`
}

type SetConfigOptionParams struct {
	SessionID string `json:"sessionId"`
	ConfigID  string `json:"configId"`
	Value     string `json:"value"`
}

type SetConfigOptionResult struct {
	ConfigOptions []ConfigOption `json:"configOptions,omitempty"`
}

type SetModelParams struct {
	SessionID string `json:"sessionId"`
	ModelID   string `json:"modelId"`
}

type SetModeParams struct {
	SessionID string `json:"sessionId"`
	ModeID    string `json:"modeId"`
}

type ContentBlock struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
}

type PromptParams struct {
	SessionID string         `json:"sessionId"`
	Prompt    []ContentBlock `json:"prompt"`
}

type PromptResult struct {
	StopReason string `json:"stopReason,omitempty"`
}

type CancelParams struct {
	SessionID string `json:"sessionId"`
}

type ToolLocation struct {
	Path string `json:"path"`
	Line *int   `json:"line,omitempty"`
}

type AvailableCommand struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type ToolCallContent struct {
	Type    string        `json:"type"`
	Content *ContentBlock `json:"content,omitempty"`
	Path    string        `json:"path,omitempty"`
	OldText string        `json:"oldText,omitempty"`
	NewText string        `json:"newText,omitempty"`
}

type SessionUpdateParams struct {
	SessionID string        `json:"sessionId"`
	Update    SessionUpdate `json:"update"`
}

type SessionUpdate struct {
	SessionUpdate     string             `json:"sessionUpdate"`
	Content           json.RawMessage    `json:"content,omitempty"`
	ToolCallID        string             `json:"toolCallId,omitempty"`
	Name              string             `json:"name,omitempty"`
	Title             string             `json:"title,omitempty"`
	Kind              string             `json:"kind,omitempty"`
	Status            string             `json:"status,omitempty"`
	RawInput          json.RawMessage    `json:"rawInput,omitempty"`
	RawOutput         json.RawMessage    `json:"rawOutput,omitempty"`
	Locations         []ToolLocation     `json:"locations,omitempty"`
	ConfigOptions     []ConfigOption     `json:"configOptions,omitempty"`
	AvailableCommands []AvailableCommand `json:"availableCommands,omitempty"`
	CurrentModeID     string             `json:"currentModeId,omitempty"`
	UpdatedAt         string             `json:"updatedAt,omitempty"`
	Used              *int64             `json:"used,omitempty"`
	Size              *int64             `json:"size,omitempty"`
}

type PermissionToolCall struct {
	ToolCallID string          `json:"toolCallId,omitempty"`
	Name       string          `json:"name,omitempty"`
	Title      string          `json:"title,omitempty"`
	Kind       string          `json:"kind,omitempty"`
	RawInput   json.RawMessage `json:"rawInput,omitempty"`
	Locations  []ToolLocation  `json:"locations,omitempty"`
}

type PermissionOption struct {
	OptionID string `json:"optionId"`
	Name     string `json:"name"`
	Kind     string `json:"kind,omitempty"`
}

type RequestPermissionParams struct {
	SessionID string              `json:"sessionId"`
	ToolCall  *PermissionToolCall `json:"toolCall,omitempty"`
	Options   []PermissionOption  `json:"options,omitempty"`
}

type PermissionOutcome struct {
	Outcome  string `json:"outcome"`
	OptionID string `json:"optionId,omitempty"`
}

type RequestPermissionResult struct {
	Outcome PermissionOutcome `json:"outcome"`
}

func modeFromACP(acpMode string) string {
	switch strings.TrimSpace(acpMode) {
	case "default":
		return "manual"
	case "accept-edits", "accept_edits", "acceptEdits":
		return "acceptEdits"
	case "auto":
		return "auto"
	case "plan":
		return "plan"
	default:
		return strings.TrimSpace(acpMode)
	}
}

func modeToACP(deskMode string, available []string) string {
	want := strings.TrimSpace(deskMode)
	if slices.Contains(available, want) {
		return want
	}
	mapped := want
	switch want {
	case "manual":
		mapped = "default"
	case "acceptEdits":
		mapped = "accept-edits"
	}
	return mapped
}

func parseChunkText(raw json.RawMessage) string {
	var block ContentBlock
	if len(raw) == 0 || json.Unmarshal(raw, &block) != nil {
		return ""
	}
	return block.Text
}

func mergeTool(t *transcript.Tool, u SessionUpdate) {
	if name := toolName(u); name != "" && (t.Name == "" || u.Name != "" || u.Kind != "") {
		t.Name = name
	}
	if sum := toolSummary(u, t.Name); sum != "" {
		t.Summary = clipText(sum, previewLimit)
	}
	if inp := formatJSONValue(u.RawInput, true); inp != "" {
		t.Input = clipText(inp, maxToolInput)
	}
	if out := formatToolOutput(u.Content, u.RawOutput); out != "" {
		t.Output = clipText(out, maxToolOutput)
	}
	if u.Status == "failed" {
		t.Failed = true
	} else if u.Status == "completed" {
		t.Failed = false
	}
}

func toolName(u SessionUpdate) string {
	if u.Name != "" {
		return u.Name
	}
	switch strings.ToLower(u.Kind) {
	case "execute":
		return "run_command"
	case "read":
		return "read_file"
	case "edit":
		return "edit_file"
	case "search":
		return "grep_search"
	case "fetch":
		return "WebFetch"
	}
	return firstNonEmpty(u.Title, u.Kind)
}

func toolSummary(u SessionUpdate, name string) string {
	if u.Title != "" && u.Title != name {
		return u.Title
	}
	return firstNonEmpty(summarizeInput(u.RawInput, u.Locations), u.Title)
}

func summarizeInput(raw json.RawMessage, locs []ToolLocation) string {
	if len(raw) > 0 {
		var m map[string]any
		if json.Unmarshal(raw, &m) == nil {
			for _, k := range []string{"toolSummary", "command", "CommandLine", "path", "AbsolutePath", "Path", "TargetFile", "file_path", "url", "query"} {
				if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
					return strings.TrimSpace(v)
				}
			}
		}
		var s string
		if json.Unmarshal(raw, &s) == nil && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	for _, loc := range locs {
		if loc.Path != "" {
			return loc.Path
		}
	}
	return ""
}

func formatJSONValue(raw json.RawMessage, preferCommand bool) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	if preferCommand {
		var m map[string]any
		if json.Unmarshal(trimmed, &m) == nil {
			for _, k := range []string{"command", "CommandLine"} {
				if v, ok := m[k].(string); ok && v != "" {
					return v
				}
			}
		}
	}
	var s string
	if json.Unmarshal(trimmed, &s) == nil {
		return s
	}
	var compact bytes.Buffer
	if json.Compact(&compact, trimmed) == nil {
		return compact.String()
	}
	return string(trimmed)
}

func formatToolOutput(content, rawOutput json.RawMessage) string {
	if len(content) > 0 {
		var items []ToolCallContent
		if json.Unmarshal(content, &items) == nil && len(items) > 0 {
			var parts []string
			for _, it := range items {
				if it.Content != nil && it.Content.Text != "" {
					parts = append(parts, it.Content.Text)
				} else if it.Type == "diff" && it.Path != "" {
					parts = append(parts, "diff "+it.Path)
				}
			}
			if len(parts) > 0 {
				return strings.Join(parts, "\n")
			}
		}
		if text := parseChunkText(content); text != "" {
			return text
		}
	}
	return formatJSONValue(rawOutput, false)
}

func buildPermissionPrompt(params RequestPermissionParams) (*screen.Prompt, []string) {
	question := "Allow tool call?"
	if tc := params.ToolCall; tc != nil {
		label := firstNonEmpty(tc.Title, tc.Name, tc.Kind, "Tool call")
		detail := summarizeInput(tc.RawInput, tc.Locations)
		if detail != "" && !strings.Contains(label, detail) {
			question = label + ": " + clipText(detail, 120)
		} else {
			question = label
		}
	}
	opts := params.Options
	if len(opts) == 0 {
		opts = []PermissionOption{
			{OptionID: "allow_once", Name: "Allow once", Kind: "allow_once"},
			{OptionID: "reject_once", Name: "Reject", Kind: "reject_once"},
		}
	}
	screenOpts := make([]screen.Option, len(opts))
	optIDs := make([]string, len(opts))
	for i, o := range opts {
		screenOpts[i] = screen.Option{N: i + 1, Label: firstNonEmpty(o.Name, o.OptionID), Selected: i == 0}
		optIDs[i] = o.OptionID
	}
	return &screen.Prompt{Question: question, Options: screenOpts}, optIDs
}

func commandsToSlash(cmds []AvailableCommand) []store.Slash {
	out := make([]store.Slash, 0, len(cmds))
	for _, c := range cmds {
		name := strings.TrimSpace(c.Name)
		if name == "" {
			continue
		}
		if !strings.HasPrefix(name, "/") {
			name = "/" + name
		}
		out = append(out, store.Slash{Command: name, Description: c.Description, Kind: "command"})
	}
	return store.Unique(out)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func clipText(s string, max int) string {
	s = strings.TrimSpace(s)
	if max <= 0 || len(s) <= max {
		return s
	}
	return strings.TrimSpace(s[:max])
}

func cloneConfigOptions(src []ConfigOption) []ConfigOption {
	if len(src) == 0 {
		return nil
	}
	out := make([]ConfigOption, len(src))
	for i, c := range src {
		out[i] = c
		if len(c.Options) > 0 {
			out[i].Options = make([]ConfigOptionValue, len(c.Options))
			for j, v := range c.Options {
				out[i].Options[j] = v
				if len(v.Options) > 0 {
					out[i].Options[j].Options = append([]ConfigOptionValue(nil), v.Options...)
				}
			}
		}
	}
	return out
}

func cloneModels(m *ModelsState) *ModelsState {
	if m == nil {
		return nil
	}
	return &ModelsState{CurrentModelID: m.CurrentModelID, AvailableModels: append([]ModelInfo(nil), m.AvailableModels...)}
}

func cloneModes(m *ModesState) *ModesState {
	if m == nil {
		return nil
	}
	return &ModesState{CurrentModeID: m.CurrentModeID, AvailableModes: append([]ModeInfo(nil), m.AvailableModes...)}
}
