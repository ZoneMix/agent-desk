package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func runMCPSession(t *testing.T, chatKey, blockID string, call mcpCallFunc, reqs ...string) []map[string]any {
	t.Helper()
	var out bytes.Buffer
	in := strings.NewReader(strings.Join(reqs, "\n") + "\n")
	if err := serveMCP(in, &out, chatKey, blockID, call); err != nil {
		t.Fatalf("serveMCP: %v", err)
	}
	return parseMCPLines(t, out.String())
}

func parseMCPLines(t *testing.T, raw string) []map[string]any {
	t.Helper()
	var resps []map[string]any
	for _, line := range strings.Split(strings.TrimRight(raw, "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("unmarshal response %q: %v", line, err)
		}
		resps = append(resps, m)
	}
	return resps
}

func toolResult(t *testing.T, resp map[string]any) (string, bool) {
	t.Helper()
	if resp["error"] != nil {
		t.Fatalf("unexpected rpc error: %v", resp["error"])
	}
	r := resp["result"].(map[string]any)
	isErr, ok := r["isError"].(bool)
	if !ok {
		t.Fatalf("missing boolean isError in %v", r)
	}
	content := r["content"].([]any)
	if len(content) != 1 {
		t.Fatalf("content len %d, want 1", len(content))
	}
	part := content[0].(map[string]any)
	if part["type"] != "text" {
		t.Fatalf("content type %v, want text", part["type"])
	}
	return part["text"].(string), isErr
}

func TestMCPInitializeNotificationAndPing(t *testing.T) {
	resps := runMCPSession(t, "", "", nil,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":"p1","method":"ping"}`,
	)
	if len(resps) != 3 {
		t.Fatalf("got %d replies, want 3 (notification must not reply): %v", len(resps), resps)
	}
	r1 := resps[0]["result"].(map[string]any)
	info := r1["serverInfo"].(map[string]any)
	caps := r1["capabilities"].(map[string]any)
	if r1["protocolVersion"] != "2025-03-26" || info["name"] != "agent-desk" || info["version"] != "0.1" || caps["tools"] == nil {
		t.Fatalf("init 1: %v", r1)
	}
	r2 := resps[1]["result"].(map[string]any)
	if r2["protocolVersion"] != "2024-11-05" {
		t.Fatalf("init default version = %v, want 2024-11-05", r2["protocolVersion"])
	}
	pingRes, ok := resps[2]["result"].(map[string]any)
	if resps[2]["id"] != "p1" || !ok || len(pingRes) != 0 {
		t.Fatalf("ping reply: %v", resps[2])
	}
}

func TestMCPToolsListSchemas(t *testing.T) {
	resps := runMCPSession(t, "", "", nil, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	if len(resps) != 1 {
		t.Fatalf("got %d replies, want 1", len(resps))
	}
	rawTools := resps[0]["result"].(map[string]any)["tools"].([]any)
	want := []struct {
		name  string
		props map[string]string
		req   []string
	}{
		{"todo_list", map[string]string{"all": "boolean"}, nil},
		{"todo_start", map[string]string{"id": "integer", "note": "string"}, []string{"id"}},
		{"todo_done", map[string]string{"id": "integer", "note": "string"}, []string{"id"}},
		{"todo_note", map[string]string{"id": "integer", "note": "string"}, []string{"id", "note"}},
		{"todo_add", map[string]string{"text": "string", "parent": "integer"}, []string{"text"}},
	}
	if len(rawTools) != len(want) {
		t.Fatalf("got %d tools, want %d", len(rawTools), len(want))
	}
	for i, w := range want {
		tool := rawTools[i].(map[string]any)
		if tool["name"] != w.name {
			t.Errorf("tool %d name = %v, want %s", i, tool["name"], w.name)
		}
		schema := tool["inputSchema"].(map[string]any)
		if schema["type"] != "object" {
			t.Errorf("%s schema type = %v", w.name, schema["type"])
		}
		props := schema["properties"].(map[string]any)
		if len(props) != len(w.props) {
			t.Errorf("%s props len = %d, want %d", w.name, len(props), len(w.props))
		}
		for k, typ := range w.props {
			if p, ok := props[k].(map[string]any); !ok || p["type"] != typ {
				t.Errorf("%s prop %s = %v, want type %s", w.name, k, props[k], typ)
			}
		}
		var gotReq []string
		if rawReq, ok := schema["required"].([]any); ok {
			for _, x := range rawReq {
				gotReq = append(gotReq, x.(string))
			}
		}
		if !reflect.DeepEqual(gotReq, w.req) {
			t.Errorf("%s required = %v, want %v", w.name, gotReq, w.req)
		}
	}
}

func TestMCPToolCallsDispatch(t *testing.T) {
	var calls []map[string]any
	fake := func(body map[string]any, out any) error {
		calls = append(calls, body)
		raw := `{"item":{"id":12,"status":"doing"}}`
		switch body["op"] {
		case "list":
			raw = `{"counts":{"open":1,"doing":0,"done":1,"total":2},"items":[{"id":2,"text":"ship mcp","status":"open"},{"id":1,"text":"fix bug","status":"done","note":"done"}]}`
		case "done":
			raw = `{"item":{"id":12,"status":"done"}}`
		case "add":
			raw = `{"item":{"id":15,"status":"open"}}`
		}
		return json.Unmarshal([]byte(raw), out)
	}
	resps := runMCPSession(t, "agent:sess-1", "block:0000aaaa-1111", fake,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"todo_list"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"todo_list","arguments":{"all":true}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"todo_start","arguments":{"id":12}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"todo_done","arguments":{"id":12,"note":"fixed"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"todo_note","arguments":{"id":12,"note":"halfway"}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"todo_add","arguments":{"text":"write tests","parent":12}}}`,
	)
	if len(resps) != 6 || len(calls) != 6 {
		t.Fatalf("got %d replies, %d calls; want 6", len(resps), len(calls))
	}
	wantBodies := []map[string]any{
		{"op": "list", "chat": "agent:sess-1", "block": "block:0000aaaa-1111"},
		{"op": "list", "chat": "agent:sess-1", "block": "block:0000aaaa-1111"},
		{"op": "start", "chat": "agent:sess-1", "block": "block:0000aaaa-1111", "id": 12},
		{"op": "done", "chat": "agent:sess-1", "block": "block:0000aaaa-1111", "id": 12, "note": "fixed"},
		{"op": "note", "chat": "agent:sess-1", "block": "block:0000aaaa-1111", "id": 12, "note": "halfway"},
		{"op": "add", "chat": "agent:sess-1", "block": "block:0000aaaa-1111", "text": "write tests", "parent": 12},
	}
	for i, w := range wantBodies {
		if !reflect.DeepEqual(calls[i], w) {
			t.Errorf("call %d = %#v, want %#v", i, calls[i], w)
		}
	}
	txt0, err0 := toolResult(t, resps[0])
	if err0 || !strings.Contains(txt0, "#2 [open] ship mcp") || strings.Contains(txt0, "#1 [done]") {
		t.Errorf("todo_list default: isErr=%v text=%q", err0, txt0)
	}
	txt1, err1 := toolResult(t, resps[1])
	if err1 || !strings.Contains(txt1, "#1 [done] fix bug") {
		t.Errorf("todo_list all: isErr=%v text=%q", err1, txt1)
	}
	wantTexts := []string{"#12 is in progress.", "#12 is done.", "#12 is in progress.", "Added #15."}
	for i, w := range wantTexts {
		got, isErr := toolResult(t, resps[i+2])
		if isErr || got != w {
			t.Errorf("reply %d: isErr=%v text=%q, want %q", i+2, isErr, got, w)
		}
	}
}

func TestMCPErrorsKeepServing(t *testing.T) {
	calls := 0
	fake := func(body map[string]any, out any) error {
		calls++
		if calls == 1 {
			return errors.New("request not found")
		}
		return json.Unmarshal([]byte(`{"item":{"id":7,"status":"done"}}`), out)
	}
	resps := runMCPSession(t, "agent:sess-1", "", fake,
		`not json at all`,
		`{"jsonrpc":"2.0","id":1,"method":"unknown/method"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"todo_drop","arguments":{"id":1}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"todo_note","arguments":{"id":1}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"todo_done","arguments":{"id":99}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"todo_done","arguments":{"id":7}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"ping"}`,
	)
	if len(resps) != 7 {
		t.Fatalf("got %d replies, want 7: %v", len(resps), resps)
	}
	if resps[0]["error"].(map[string]any)["code"].(float64) != -32700 {
		t.Errorf("parse error: %v", resps[0])
	}
	if resps[1]["error"].(map[string]any)["code"].(float64) != -32601 {
		t.Errorf("method not found: %v", resps[1])
	}
	txt2, isErr2 := toolResult(t, resps[2])
	if !isErr2 || !strings.Contains(txt2, "unknown tool") {
		t.Errorf("unknown tool: isErr=%v text=%q", isErr2, txt2)
	}
	if _, isErr3 := toolResult(t, resps[3]); !isErr3 {
		t.Errorf("missing note should be isError=true")
	}
	txt4, isErr4 := toolResult(t, resps[4])
	if !isErr4 || !strings.Contains(txt4, "request not found") {
		t.Errorf("backend error: isErr=%v text=%q", isErr4, txt4)
	}
	txt5, isErr5 := toolResult(t, resps[5])
	if isErr5 || txt5 != "#7 is done." {
		t.Errorf("recovery call: isErr=%v text=%q", isErr5, txt5)
	}
	if resps[6]["error"] != nil {
		t.Errorf("final ping failed: %v", resps[6])
	}
}

func TestRunMCPFlagsAndEnv(t *testing.T) {
	got := fakeEngine(t, `{"item":{"id":5,"status":"done"}}`)
	t.Setenv("AGENTDESK_CHAT", "agent:from-env")
	req := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"todo_done","arguments":{"id":5}}}` + "\n"

	var out bytes.Buffer
	if err := runMCP([]string{"--chat", "agent:from-flag"}, strings.NewReader(req), &out); err != nil {
		t.Fatalf("runMCP --chat: %v", err)
	}
	if strings.Contains(out.String(), testToken) {
		t.Fatal("stdout leaked ui-token")
	}
	if err := runMCP(nil, strings.NewReader(req), &out); err != nil {
		t.Fatalf("runMCP env: %v", err)
	}
	t.Setenv("AGENTDESK_CHAT", "")
	if err := runMCP(nil, strings.NewReader(req), &out); err != nil {
		t.Fatalf("runMCP block fallback: %v", err)
	}
	if len(*got) != 3 {
		t.Fatalf("got %d engine calls, want 3", len(*got))
	}
	for i, s := range *got {
		if s.path != "/api/todos/agent" || s.auth != "Bearer "+testToken || s.body["block"] != "block:0000aaaa-1111" {
			t.Errorf("call %d: %+v", i, s)
		}
	}
	if (*got)[0].body["chat"] != "agent:from-flag" || (*got)[1].body["chat"] != "agent:from-env" {
		t.Errorf("chat keys: %v, %v", (*got)[0].body["chat"], (*got)[1].body["chat"])
	}
	if _, hasChat := (*got)[2].body["chat"]; hasChat {
		t.Errorf("block fallback unexpectedly sent chat: %v", (*got)[2].body)
	}
	if err := run(nil); err == nil || !strings.Contains(err.Error(), "adesk mcp") {
		t.Errorf("usage error should mention adesk mcp: %v", err)
	}
}
