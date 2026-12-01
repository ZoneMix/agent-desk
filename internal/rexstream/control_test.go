package rexstream

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"
)

const testTimeout = 5 * time.Second

func (f *fakeServer) recvJSON(v any) error {
	op, p, err := f.recv()
	if err != nil {
		return err
	}
	if op != opText {
		return fmt.Errorf("want a text message, got opcode %d", op)
	}
	return json.Unmarshal(p, v)
}

func (f *fakeServer) sendJSON(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return f.send(true, opText, b)
}

// TestClientCallsAndEvents: hello and welcome, responses out of order, an
// event between them, and an error response.
func TestClientCallsAndEvents(t *testing.T) {
	ws, srv := pipeWS(t, controlProtocol)
	script := make(chan error, 1)
	go func() { script <- serveTwoCalls(srv) }()
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	c, err := start(ctx, ws, ClientInfo{Kind: "other", Name: "test"})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if c.ID() != "client:test" {
		t.Errorf("client id %q", c.ID())
	}
	errs := make(chan error, 2)
	var got struct{ Value string }
	go func() { errs <- c.Call(ctx, "ok.method", map[string]int{"n": 1}, &got) }()
	go func() { errs <- c.Call(ctx, "bad.method", nil, nil) }()
	var apiErr *APIError
	for i := 0; i < 2; i++ {
		if err := <-errs; err != nil && !errors.As(err, &apiErr) {
			t.Fatalf("call: %v", err)
		}
	}
	if got.Value != "fine" || apiErr == nil || apiErr.Code != "not_found" {
		t.Errorf("results: %+v, error %v", got, apiErr)
	}
	select {
	case e := <-c.Events():
		if e.Seq != 1 || e.Type != "session_created" {
			t.Errorf("event %+v", e)
		}
	case <-time.After(testTimeout):
		t.Fatal("no event")
	}
	if err := <-script; err != nil {
		t.Fatal(err)
	}
}

func serveTwoCalls(srv *fakeServer) error {
	var hello struct {
		Type        string `json:"type"`
		APIRevision int    `json:"api_revision"`
	}
	if err := srv.recvJSON(&hello); err != nil || hello.Type != "hello" || hello.APIRevision != apiRevision {
		return fmt.Errorf("hello %+v: %v", hello, err)
	}
	welcome := map[string]any{"type": "welcome", "protocol": controlProtocol, "limits": map[string]int{"max_message_bytes": 1 << 20}, "client": map[string]string{"id": "client:test", "reconnect_token": "secret"}}
	if err := srv.sendJSON(welcome); err != nil {
		return err
	}
	ids := map[string]string{}
	for i := 0; i < 2; i++ {
		var req struct{ ID, Method string }
		if err := srv.recvJSON(&req); err != nil {
			return err
		}
		ids[req.Method] = req.ID
	}
	replies := []any{
		map[string]any{"type": "response", "id": ids["bad.method"], "seq": 0, "error": map[string]any{"code": "not_found", "message": "no", "status": 404}},
		map[string]any{"type": "event", "seq": 1, "payload": map[string]any{"type": "session_created", "payload": map[string]any{}}},
		map[string]any{"type": "future_type"},
		map[string]any{"type": "response", "id": ids["ok.method"], "seq": 1, "payload": map[string]string{"Value": "fine"}},
	}
	for _, r := range replies {
		if err := srv.sendJSON(r); err != nil {
			return err
		}
	}
	return nil
}
