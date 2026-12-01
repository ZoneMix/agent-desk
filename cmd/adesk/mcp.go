package main

// adesk mcp: pure-Go JSON-RPC 2.0 stdio MCP server exposing Agent Desk todo
// tools so sandboxed agents can read and update requests without shell access
// or reading ui-token directly.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

const (
	defaultMCPProtocol = "2024-11-05"
	mcpServerName      = "agent-desk"
	mcpServerVersion   = "0.1"
)

type mcpCallFunc func(body map[string]any, out any) error

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcSuccess struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result"`
}

type rpcFailure struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Error   rpcError        `json:"error"`
}

type mcpTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

type mcpContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type mcpToolResult struct {
	Content []mcpContent `json:"content"`
	IsError bool         `json:"isError"`
}

func runMCP(args []string, stdin io.Reader, stdout io.Writer) error {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	chat := fs.String("chat", os.Getenv("AGENTDESK_CHAT"), "chat tracker key")
	if err := fs.Parse(args); err != nil {
		return err
	}
	chatKey := strings.TrimSpace(*chat)
	blockID := strings.TrimSpace(os.Getenv("REX_BLOCK"))
	return serveMCP(stdin, stdout, chatKey, blockID, agentCall)
}

func serveMCP(in io.Reader, out io.Writer, chatKey, blockID string, call func(body map[string]any, out any) error) error {
	rd := bufio.NewReader(in)
	for {
		line, err := rd.ReadBytes('\n')
		if trimmed := bytes.TrimSpace(line); len(trimmed) > 0 {
			if resp := handleMCPMessage(trimmed, chatKey, blockID, call); resp != nil {
				if werr := writeMCPResponse(out, resp); werr != nil {
					return werr
				}
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func writeMCPResponse(out io.Writer, resp any) error {
	data, err := json.Marshal(resp)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	_, err = out.Write(data)
	return err
}

func handleMCPMessage(raw []byte, chatKey, blockID string, call mcpCallFunc) any {
	var req rpcRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return rpcFailure{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: rpcError{Code: -32700, Message: "parse error"}}
	}
	id := bytes.TrimSpace(req.ID)
	if len(id) == 0 || (bytes.Equal(id, []byte("null")) && strings.HasPrefix(req.Method, "notifications/")) {
		return nil
	}
	switch req.Method {
	case "initialize":
		return rpcSuccess{JSONRPC: "2.0", ID: id, Result: mcpInitialize(req.Params)}
	case "ping":
		return rpcSuccess{JSONRPC: "2.0", ID: id, Result: map[string]any{}}
	case "tools/list":
		return rpcSuccess{JSONRPC: "2.0", ID: id, Result: map[string]any{"tools": mcpTools()}}
	case "tools/call":
		res, rpcErr := mcpCallTool(req.Params, chatKey, blockID, call)
		if rpcErr != nil {
			return rpcFailure{JSONRPC: "2.0", ID: id, Error: *rpcErr}
		}
		return rpcSuccess{JSONRPC: "2.0", ID: id, Result: res}
	default:
		return rpcFailure{JSONRPC: "2.0", ID: id, Error: rpcError{Code: -32601, Message: "method not found: " + req.Method}}
	}
}

func mcpInitialize(raw json.RawMessage) map[string]any {
	var p struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	_ = decodeToolArgs(raw, &p)
	ver := strings.TrimSpace(p.ProtocolVersion)
	if ver == "" {
		ver = defaultMCPProtocol
	}
	return map[string]any{
		"protocolVersion": ver,
		"capabilities":    map[string]any{"tools": map[string]any{}},
		"serverInfo":      map[string]any{"name": mcpServerName, "version": mcpServerVersion},
	}
}

func mcpSchema(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func mcpTools() []mcpTool {
	idProp := map[string]any{"type": "integer", "description": "Request number."}
	optNote := map[string]any{"type": "string", "description": "Optional short note."}
	return []mcpTool{
		{
			Name:        "todo_list",
			Description: "List tracked requests for this chat.",
			InputSchema: mcpSchema(map[string]any{
				"all": map[string]any{"type": "boolean", "description": "Include finished, dropped, and pre-tracking requests."},
			}),
		},
		{
			Name:        "todo_start",
			Description: "Mark a request as in progress.",
			InputSchema: mcpSchema(map[string]any{"id": idProp, "note": optNote}, "id"),
		},
		{
			Name:        "todo_done",
			Description: "Mark a request as done.",
			InputSchema: mcpSchema(map[string]any{"id": idProp, "note": optNote}, "id"),
		},
		{
			Name:        "todo_note",
			Description: "Add or update a progress note on a request.",
			InputSchema: mcpSchema(map[string]any{
				"id":   idProp,
				"note": map[string]any{"type": "string", "description": "Short note on where the request stands."},
			}, "id", "note"),
		},
		{
			Name:        "todo_add",
			Description: "Add a new request or subtask for this chat.",
			InputSchema: mcpSchema(map[string]any{
				"text":   map[string]any{"type": "string", "description": "Request or subtask description."},
				"parent": map[string]any{"type": "integer", "description": "Optional parent request number."},
			}, "text"),
		},
	}
}

func mcpCallTool(raw json.RawMessage, chatKey, blockID string, call mcpCallFunc) (mcpToolResult, *rpcError) {
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(raw, &p); err != nil || p.Name == "" {
		return mcpToolResult{}, &rpcError{Code: -32602, Message: "invalid tools/call params"}
	}
	switch p.Name {
	case "todo_list":
		return mcpListTodos(p.Arguments, chatKey, blockID, call), nil
	case "todo_start":
		return mcpChangeTodo("start", p.Arguments, chatKey, blockID, call), nil
	case "todo_done":
		return mcpChangeTodo("done", p.Arguments, chatKey, blockID, call), nil
	case "todo_note":
		return mcpChangeTodo("note", p.Arguments, chatKey, blockID, call), nil
	case "todo_add":
		return mcpAddTodo(p.Arguments, chatKey, blockID, call), nil
	default:
		return mcpText("unknown tool: "+p.Name, true), nil
	}
}

func mcpBaseBody(chatKey, blockID, op string) map[string]any {
	body := map[string]any{"op": op}
	if chatKey != "" {
		body["chat"] = chatKey
	}
	if blockID != "" {
		body["block"] = blockID
	}
	if chatKey == "" && blockID == "" {
		if cwd := strings.TrimSpace(os.Getenv("AGENTDESK_CWD")); cwd != "" {
			body["cwd"] = cwd
		}
	}
	return body
}

func mcpListTodos(raw json.RawMessage, chatKey, blockID string, call mcpCallFunc) mcpToolResult {
	var args struct {
		All bool `json:"all"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return mcpText("invalid arguments: "+err.Error(), true)
	}
	var r todoList
	if err := call(mcpBaseBody(chatKey, blockID, "list"), &r); err != nil {
		return mcpText(err.Error(), true)
	}
	var buf bytes.Buffer
	printTodos(&buf, r, args.All)
	return mcpText(buf.String(), false)
}

func mcpChangeTodo(op string, raw json.RawMessage, chatKey, blockID string, call mcpCallFunc) mcpToolResult {
	var args struct {
		ID   int    `json:"id"`
		Note string `json:"note"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return mcpText("invalid arguments: "+err.Error(), true)
	}
	if args.ID <= 0 {
		return mcpText("id must be a positive request number", true)
	}
	if op == "note" && strings.TrimSpace(args.Note) == "" {
		return mcpText("note is required", true)
	}
	body := mcpBaseBody(chatKey, blockID, op)
	body["id"] = args.ID
	if args.Note != "" || op == "note" {
		body["note"] = args.Note
	}
	var r struct{ Item todoItem }
	if err := call(body, &r); err != nil {
		return mcpText(err.Error(), true)
	}
	status := statusWords[r.Item.Status]
	if status == "" {
		status = r.Item.Status
	}
	return mcpText(fmt.Sprintf("#%d is %s.", r.Item.ID, status), false)
}

func mcpAddTodo(raw json.RawMessage, chatKey, blockID string, call mcpCallFunc) mcpToolResult {
	var args struct {
		Text   string `json:"text"`
		Parent int    `json:"parent"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return mcpText("invalid arguments: "+err.Error(), true)
	}
	if strings.TrimSpace(args.Text) == "" {
		return mcpText("text is required", true)
	}
	if args.Parent < 0 {
		return mcpText("parent must be a positive request number", true)
	}
	body := mcpBaseBody(chatKey, blockID, "add")
	body["text"] = args.Text
	if args.Parent > 0 {
		body["parent"] = args.Parent
	}
	var r struct{ Item todoItem }
	if err := call(body, &r); err != nil {
		return mcpText(err.Error(), true)
	}
	return mcpText(fmt.Sprintf("Added #%d.", r.Item.ID), false)
}

func decodeToolArgs(raw json.RawMessage, dst any) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	return json.Unmarshal(trimmed, dst)
}

func mcpText(text string, isErr bool) mcpToolResult {
	return mcpToolResult{
		Content: []mcpContent{{Type: "text", Text: text}},
		IsError: isErr,
	}
}
