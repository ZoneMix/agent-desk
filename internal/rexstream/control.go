package rexstream

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

const (
	controlPath     = "/api/control"
	controlProtocol = "rex.control.v1"
	// apiRevision is the revision this client was written against (Rex
	// translates for older and newer servers within its range).
	apiRevision = 24
	// eventBuffer is how many events wait for a slow reader before the
	// oldest news is dropped; readers that need exact state re-read it.
	eventBuffer = 256
	// keepalive matches the server's own ping schedule.
	keepalive = 120 * time.Second
)

// ClientInfo describes this program to Rex (shown in client listings).
type ClientInfo struct {
	Kind    string `json:"kind,omitempty"` // app, cli, agent, or other
	Name    string `json:"name,omitempty"`
	Version string `json:"version,omitempty"`
	Label   string `json:"label,omitempty"`
}

// APIError is a failed call, as the server reported it.
type APIError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Status  int    `json:"status"`
}

func (e *APIError) Error() string {
	return fmt.Sprintf("%s (status=%d code=%s)", e.Message, e.Status, e.Code)
}

// Event is one server event, still in its envelope: Type is the event name
// (such as session_event) and Payload its fields.
type Event struct {
	Seq     int64
	Type    string
	Payload json.RawMessage
}

type response struct {
	Seq     int64           `json:"seq"`
	Payload json.RawMessage `json:"payload"`
	Error   *APIError       `json:"error"`
}

// Client is one control connection. It is safe for concurrent use.
type Client struct {
	ws      *wsConn
	id      string
	nextID  atomic.Uint64
	mu      sync.Mutex
	pending map[string]chan response
	events  chan Event
	dropped atomic.Int64
	done    chan struct{}
	err     error // why the connection ended, set before done closes

	closeOnce sync.Once
}

// Dial opens a control connection and completes the hello and welcome.
func Dial(ctx context.Context, addr Address, info ClientInfo) (*Client, error) {
	ws, err := dialWS(ctx, addr, controlPath, controlProtocol)
	if err != nil {
		return nil, err
	}
	return start(ctx, ws, info)
}

// start greets the server on an open WebSocket and runs the client.
func start(ctx context.Context, ws *wsConn, info ClientInfo) (*Client, error) {
	id, err := greet(ctx, ws, info)
	if err != nil {
		_ = ws.close(CloseNormal) // cleanup only: the greeting error is the one to report
		return nil, err
	}
	if err := ws.conn.SetReadDeadline(time.Time{}); err != nil {
		_ = ws.close(CloseNormal) // cleanup only: the deadline error is the one to report
		return nil, err
	}
	c := &Client{ws: ws, id: id, pending: map[string]chan response{}, events: make(chan Event, eventBuffer), done: make(chan struct{})}
	go c.readLoop()
	go c.pingLoop()
	return c, nil
}

// greet sends the hello and checks the welcome; it returns the client ID.
func greet(ctx context.Context, ws *wsConn, info ClientInfo) (string, error) {
	hello, err := json.Marshal(map[string]any{"type": "hello", "api_revision": apiRevision, "client": info})
	if err != nil {
		return "", err
	}
	if err := ws.writeFrame(opText, hello); err != nil {
		return "", fmt.Errorf("send hello: %w", err)
	}
	if deadline, ok := ctx.Deadline(); ok {
		if err := ws.conn.SetReadDeadline(deadline); err != nil {
			return "", err
		}
		// start clears the deadline once the welcome is in.
	}
	_, msg, err := ws.readMessage()
	if err != nil {
		return "", fmt.Errorf("read welcome: %w", err)
	}
	var w struct {
		Type     string `json:"type"`
		Protocol string `json:"protocol"`
		Client   *struct {
			ID string `json:"id"`
		} `json:"client"`
	}
	if err := json.Unmarshal(msg, &w); err != nil {
		return "", fmt.Errorf("unreadable welcome: %w", err)
	}
	if w.Type != "welcome" || w.Protocol != controlProtocol {
		return "", fmt.Errorf("unexpected first message %q/%q", w.Type, w.Protocol)
	}
	if w.Client == nil {
		return "", nil // a server that can't resume clients names none
	}
	return w.Client.ID, nil
}

// ID is this connection's client ID, as owners and size requests name it.
func (c *Client) ID() string { return c.id }

// Events delivers server events in order. Events that arrive while the
// buffer is full are dropped and counted in Dropped.
func (c *Client) Events() <-chan Event { return c.events }

// Dropped is how many events were dropped for want of a reader.
func (c *Client) Dropped() int64 { return c.dropped.Load() }

// Done closes when the connection has ended; Err then says why.
func (c *Client) Done() <-chan struct{} { return c.done }

// Err is why the connection ended, once Done is closed.
func (c *Client) Err() error {
	select {
	case <-c.done:
		return c.err
	default:
		return nil
	}
}

// Call runs one method and decodes its result into out (which may be nil).
func (c *Client) Call(ctx context.Context, method string, payload, out any) error {
	id := strconv.FormatUint(c.nextID.Add(1), 10)
	req, err := json.Marshal(map[string]any{"type": "request", "id": id, "method": method, "payload": payload})
	if err != nil {
		return err
	}
	ch := make(chan response, 1)
	c.mu.Lock()
	c.pending[id] = ch
	c.mu.Unlock()
	defer c.forget(id)
	if err := c.ws.writeFrame(opText, req); err != nil {
		return fmt.Errorf("%s: send: %w", method, err)
	}
	select {
	case r := <-ch:
		return decodeResponse(method, r, out)
	case <-c.done:
		return fmt.Errorf("%s: %w", method, c.err)
	case <-ctx.Done():
		return fmt.Errorf("%s: %w", method, ctx.Err())
	}
}

func decodeResponse(method string, r response, out any) error {
	if r.Error != nil {
		return fmt.Errorf("%s: %w", method, r.Error)
	}
	if out == nil || len(r.Payload) == 0 {
		return nil
	}
	if err := json.Unmarshal(r.Payload, out); err != nil {
		return fmt.Errorf("%s: unreadable result: %w", method, err)
	}
	return nil
}

func (c *Client) forget(id string) {
	c.mu.Lock()
	delete(c.pending, id)
	c.mu.Unlock()
}

// Close ends the client at once (a close frame tells Rex not to keep it).
// Later calls do nothing.
func (c *Client) Close() error {
	var err error
	c.closeOnce.Do(func() {
		err = c.ws.close(CloseNormal)
		<-c.done
	})
	return err
}

func (c *Client) readLoop() {
	var err error
	defer func() {
		c.err = err
		close(c.done)
		close(c.events)
	}()
	for {
		var msg []byte
		if _, msg, err = c.ws.readMessage(); err != nil {
			return
		}
		if err = c.dispatch(msg); err != nil {
			return
		}
	}
}

func (c *Client) dispatch(msg []byte) error {
	var m struct {
		Type    string          `json:"type"`
		ID      string          `json:"id"`
		Seq     int64           `json:"seq"`
		Payload json.RawMessage `json:"payload"`
		Error   *APIError       `json:"error"`
	}
	if err := json.Unmarshal(msg, &m); err != nil {
		return fmt.Errorf("unreadable message from rex: %w", err)
	}
	switch m.Type {
	case "response":
		c.mu.Lock()
		ch := c.pending[m.ID]
		c.mu.Unlock()
		if ch != nil {
			ch <- response{Seq: m.Seq, Payload: m.Payload, Error: m.Error}
		}
	case "event":
		c.deliver(m.Seq, m.Payload)
	}
	// Any other type is newer than this client; the protocol says skip it.
	return nil
}

func (c *Client) deliver(seq int64, payload json.RawMessage) {
	var e struct {
		Type    string          `json:"type"`
		Payload json.RawMessage `json:"payload"`
	}
	if err := json.Unmarshal(payload, &e); err != nil {
		c.dropped.Add(1) // an event without its envelope can't be routed
		return
	}
	select {
	case c.events <- Event{Seq: seq, Type: e.Type, Payload: e.Payload}:
	default:
		c.dropped.Add(1)
	}
}

func (c *Client) pingLoop() {
	t := time.NewTicker(keepalive)
	defer t.Stop()
	for {
		select {
		case <-c.done:
			return
		case <-t.C:
			if err := c.ws.writeFrame(opPing, nil); err != nil {
				return // the read loop sees the same failure and reports it
			}
		}
	}
}
