package server

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"agentdesk/internal/rexstream"
)

type testWSClient struct {
	conn net.Conn
	r    *bufio.Reader
}

func dialTestWS(t *testing.T, serverURL, path, host, origin, cookie, bearer string) (*testWSClient, int) {
	t.Helper()
	addr := strings.TrimPrefix(serverURL, "http://")
	conn, err := net.DialTimeout("tcp", addr, 3*time.Second)
	if err != nil {
		t.Fatalf("dial %s: %v", addr, err)
	}
	var keyBytes [16]byte
	_, _ = rand.Read(keyBytes[:])
	wsKey := base64.StdEncoding.EncodeToString(keyBytes[:])

	var req strings.Builder
	req.WriteString("GET " + path + " HTTP/1.1\r\n")
	req.WriteString("Host: " + host + "\r\n")
	req.WriteString("Upgrade: websocket\r\n")
	req.WriteString("Connection: Upgrade\r\n")
	req.WriteString("Sec-WebSocket-Version: 13\r\n")
	req.WriteString("Sec-WebSocket-Key: " + wsKey + "\r\n")
	if origin != "" {
		req.WriteString("Origin: " + origin + "\r\n")
	}
	if cookie != "" {
		req.WriteString("Cookie: " + cookieName + "=" + cookie + "\r\n")
	}
	if bearer != "" {
		req.WriteString("Authorization: Bearer " + bearer + "\r\n")
	}
	req.WriteString("\r\n")
	if _, err := conn.Write([]byte(req.String())); err != nil {
		_ = conn.Close()
		t.Fatalf("write handshake: %v", err)
	}
	r := bufio.NewReader(conn)
	resp, err := http.ReadResponse(r, nil)
	if err != nil {
		_ = conn.Close()
		t.Fatalf("read handshake: %v", err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		_ = conn.Close()
		return nil, resp.StatusCode
	}
	return &testWSClient{conn: conn, r: r}, resp.StatusCode
}

func (c *testWSClient) Close() error { return c.conn.Close() }

func (c *testWSClient) writeMasked(op byte, payload []byte) error {
	var head []byte
	head = append(head, 0x80|op)
	switch {
	case len(payload) < 126:
		head = append(head, 0x80|byte(len(payload)))
	case len(payload) <= 0xffff:
		head = append(head, 0x80|126, byte(len(payload)>>8), byte(len(payload)))
	default:
		var ext [8]byte
		binary.BigEndian.PutUint64(ext[:], uint64(len(payload)))
		head = append(head, 0x80|127)
		head = append(head, ext[:]...)
	}
	mask := [4]byte{0x12, 0x34, 0x56, 0x78}
	head = append(head, mask[:]...)
	masked := make([]byte, len(payload))
	for i, b := range payload {
		masked[i] = b ^ mask[i%4]
	}
	if _, err := c.conn.Write(head); err != nil {
		return err
	}
	if len(masked) > 0 {
		_, err := c.conn.Write(masked)
		return err
	}
	return nil
}

func (c *testWSClient) readFrame(timeout time.Duration) (byte, []byte, error) {
	_ = c.conn.SetReadDeadline(time.Now().Add(timeout))
	var head [2]byte
	if _, err := io.ReadFull(c.r, head[:]); err != nil {
		return 0, nil, err
	}
	op := head[0] & 0x0f
	n := uint64(head[1] & 0x7f)
	switch n {
	case 126:
		var ext [2]byte
		if _, err := io.ReadFull(c.r, ext[:]); err != nil {
			return 0, nil, err
		}
		n = uint64(binary.BigEndian.Uint16(ext[:]))
	case 127:
		var ext [8]byte
		if _, err := io.ReadFull(c.r, ext[:]); err != nil {
			return 0, nil, err
		}
		n = binary.BigEndian.Uint64(ext[:])
	}
	buf := make([]byte, n)
	if n > 0 {
		if _, err := io.ReadFull(c.r, buf); err != nil {
			return 0, nil, err
		}
	}
	return op, buf, nil
}

func TestTermWSAuthOriginAndStreaming(t *testing.T) {
	mock, wsURL := startMockRex(t)
	env := newTestEnv(t)
	t.Setenv("REX_SERVER", wsURL)

	key := env.agent("block:ws1")
	env.eng.mu.Lock()
	env.eng.agents[0].SessionID = "session:mock-ws"
	env.eng.mu.Unlock()

	ts := httptest.NewServer(env.srv)
	defer ts.Close()

	// Cross-origin cookie WebSocket upgrade must be refused (CSWSH protection).
	if _, status := dialTestWS(t, ts.URL, "/api/term/ws?key="+key, testHost, "http://evil.example", testToken, ""); status != http.StatusForbidden {
		t.Fatalf("cross-origin cookie WS status = %d, want 403", status)
	}

	// Bearer token can connect read-only, but writes/resizes are refused.
	bearerWS, status := dialTestWS(t, ts.URL, "/api/term/ws?key="+key, testHost, "", "", testToken)
	if status != http.StatusSwitchingProtocols {
		t.Fatalf("bearer WS upgrade status = %d, want 101", status)
	}
	defer bearerWS.Close()

	// Expect init JSON + seed binary frame.
	op, msg, err := bearerWS.readFrame(3 * time.Second)
	if err != nil || op != wsOpText || !strings.Contains(string(msg), `"type":"init"`) {
		t.Fatalf("bearer init frame: op=%d msg=%q err=%v", op, string(msg), err)
	}
	if err := bearerWS.writeMasked(wsOpBinary, []byte("rm -rf /\r")); err != nil {
		t.Fatal(err)
	}
	// Drain seed binary frame if pending, then verify forbidden error frame.
	gotForbidden := false
	for range 4 {
		op, msg, err := bearerWS.readFrame(2 * time.Second)
		if err != nil {
			t.Fatalf("read after bearer write: %v", err)
		}
		if op == wsOpText && strings.Contains(string(msg), `"type":"error"`) {
			gotForbidden = true
			break
		}
	}
	if !gotForbidden {
		t.Fatal("expected error frame refusing bearer terminal write")
	}
	mock.mu.Lock()
	typedCount := len(mock.typed)
	mock.mu.Unlock()
	if typedCount != 0 {
		t.Fatalf("bearer write reached Rex (%d writes)", typedCount)
	}

	// Cookie-authenticated app connection gets bidirectional VT + resize + disown.
	appWS, status := dialTestWS(t, ts.URL, "/api/term/ws?key="+key, testHost, testOrigin, testToken, "")
	if status != http.StatusSwitchingProtocols {
		t.Fatalf("app WS upgrade status = %d, want 101", status)
	}
	defer appWS.Close()

	op, msg, err = appWS.readFrame(3 * time.Second)
	if err != nil || op != wsOpText || !strings.Contains(string(msg), `"type":"init"`) {
		t.Fatalf("app init frame: op=%d msg=%q err=%v", op, string(msg), err)
	}

	// Resize + OwnTake over WS.
	resizeReq, _ := json.Marshal(map[string]any{"type": "resize", "cols": 96, "rows": 34, "own": true})
	if err := appWS.writeMasked(wsOpText, resizeReq); err != nil {
		t.Fatal(err)
	}
	gotResize := false
	for range 4 {
		op, msg, err := appWS.readFrame(2 * time.Second)
		if err != nil {
			t.Fatalf("read resize ack: %v", err)
		}
		if op == wsOpText && strings.Contains(string(msg), `"type":"resize"`) && strings.Contains(string(msg), `"owned":true`) {
			gotResize = true
			break
		}
	}
	if !gotResize {
		t.Fatal("expected owned resize ack over WebSocket")
	}

	// Binary keystrokes go directly to Rex over WS.
	if err := appWS.writeMasked(wsOpBinary, []byte("hello\r")); err != nil {
		t.Fatal(err)
	}
	// Live binary VT bytes pushed from Rex arrive on appWS.
	mock.dataCh <- []byte("LIVE_VT_CHUNK")
	gotVT := false
	for range 6 {
		op, msg, err := appWS.readFrame(2 * time.Second)
		if err != nil {
			t.Fatalf("read live VT: %v", err)
		}
		if op == wsOpBinary && strings.Contains(string(msg), "LIVE_VT_CHUNK") {
			gotVT = true
			break
		}
	}
	if !gotVT {
		t.Fatal("never received LIVE_VT_CHUNK binary frame")
	}

	deadline := time.Now().Add(2 * time.Second)
	var typed string
	var connects int
	for time.Now().Before(deadline) {
		mock.mu.Lock()
		typed = strings.Join(mock.typed, "")
		connects = mock.dataConnects
		mock.mu.Unlock()
		if typed == "hello\r" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if typed != "hello\r" {
		t.Fatalf("typed = %q, want %q", typed, "hello\r")
	}
	if connects != 1 {
		t.Fatalf("expected 1 shared data.connect for 2 WS subscribers, got %d", connects)
	}

	// Disown over WS restores Rex.app width.
	disownReq, _ := json.Marshal(map[string]any{"type": "disown"})
	if err := appWS.writeMasked(wsOpText, disownReq); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mock.mu.Lock()
		owner, cols := mock.owner, mock.cols
		mock.mu.Unlock()
		if owner == "client:rex-app" && cols == 200 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("disown over WS did not restore Rex.app owner/width")
}

// TestLiveTermWS measures end-to-end raw VT WebSocket key-to-echo latency and
// live ownership handoff against the real Rex server when REXSTREAM_LIVE=1.
func TestLiveTermWS(t *testing.T) {
	if os.Getenv("REXSTREAM_LIVE") != "1" {
		t.Skip("set REXSTREAM_LIVE=1 to run against live Rex server")
	}
	addr, err := rexstream.AddressFromEnv()
	if err != nil {
		t.Fatalf("REX_SERVER: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	rexApp, err := rexstream.Dial(ctx, addr, rexstream.ClientInfo{Kind: "other", Name: "ws-rexapp-standin"})
	if err != nil {
		t.Fatalf("dial standin: %v", err)
	}
	defer rexApp.Close()

	sid, bid, err := rexApp.NewSession(ctx, "ad-spike-ws", map[string]any{
		"shell":   "none",
		"command": []string{"/bin/cat"},
		"size":    map[string]int{"columns": 200, "rows": 50},
	})
	if err != nil {
		t.Fatalf("new spike session: %v", err)
	}
	t.Cleanup(func() {
		cCtx, cCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cCancel()
		c, derr := rexstream.Dial(cCtx, addr, rexstream.ClientInfo{Kind: "other", Name: "ws-cleanup"})
		if derr == nil {
			_, _ = c.Attach(cCtx, sid)
			_ = c.DestroySession(cCtx, sid)
			_ = c.Close()
		}
	})
	_, _ = rexApp.Attach(ctx, sid)
	_, _ = rexApp.Own(ctx, sid, []string{bid}, rexstream.OwnTake)
	_ = rexApp.Resize(ctx, sid, bid, 200, 50)

	rexServerEnv := os.Getenv("REX_SERVER")
	env := newTestEnv(t)
	t.Setenv("REX_SERVER", rexServerEnv)
	key := env.agent(bid)
	env.eng.mu.Lock()
	env.eng.agents[0].SessionID = sid
	env.eng.mu.Unlock()

	ts := httptest.NewServer(env.srv)
	defer ts.Close()

	ws, status := dialTestWS(t, ts.URL, "/api/term/ws?key="+key, testHost, testOrigin, testToken, "")
	if status != http.StatusSwitchingProtocols {
		t.Fatalf("live WS status = %d", status)
	}
	defer ws.Close()

	// Read init JSON and initial VT seed.
	op, msg, err := ws.readFrame(3 * time.Second)
	if err != nil || op != wsOpText || !strings.Contains(string(msg), `"type":"init"`) {
		t.Fatalf("live init: op=%d msg=%q err=%v", op, string(msg), err)
	}
	// Resize to 92x32 and take ownership.
	resizeReq, _ := json.Marshal(map[string]any{"type": "resize", "cols": 92, "rows": 32, "own": true})
	if err := ws.writeMasked(wsOpText, resizeReq); err != nil {
		t.Fatal(err)
	}
	for range 6 {
		op, msg, err = ws.readFrame(2 * time.Second)
		if err != nil {
			t.Fatalf("wait resize: %v", err)
		}
		if op == wsOpText && strings.Contains(string(msg), `"cols":92`) && strings.Contains(string(msg), `"owned":true`) {
			break
		}
	}

	// Measure raw binary VT keystroke-to-echo latency!
	t0 := time.Now()
	if err := ws.writeMasked(wsOpBinary, []byte("WS_RAW_VT_ECHO\r\n")); err != nil {
		t.Fatal(err)
	}
	for range 10 {
		op, msg, err = ws.readFrame(2 * time.Second)
		if err != nil {
			t.Fatalf("wait echo: %v", err)
		}
		if op == wsOpBinary && strings.Contains(string(msg), "WS_RAW_VT_ECHO") {
			t.Logf("live /api/term/ws raw VT keystroke-to-binary-echo latency: %s", time.Since(t0).Round(time.Microsecond))
			goto echoed
		}
	}
	t.Fatal("never saw WS_RAW_VT_ECHO")
echoed:

	// Disown -> Rex.app stand-in regains 200x50.
	disownReq, _ := json.Marshal(map[string]any{"type": "disown"})
	if err := ws.writeMasked(wsOpText, disownReq); err != nil {
		t.Fatal(err)
	}
	for range 6 {
		op, msg, err = ws.readFrame(2 * time.Second)
		if err != nil {
			t.Fatalf("wait disown resize: %v", err)
		}
		if op == wsOpText && strings.Contains(string(msg), `"cols":200`) && strings.Contains(string(msg), `"owned":false`) {
			t.Logf("live /api/term/ws disown restored stand-in 200x50 cleanly")
			return
		}
	}
	t.Fatal("never saw disown restore to 200x50")
}
