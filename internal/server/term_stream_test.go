package server

import (
	"bufio"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"agentdesk/internal/agents"
	"agentdesk/internal/rexstream"
)

func TestTermResizeAndDisownForLiveAgent(t *testing.T) {
	env := newTestEnv(t)
	key := env.agent("block:a1")

	code, body := env.call(http.MethodPost, "/api/term/resize", cookieCred, map[string]any{
		"key": key, "cols": 112, "rows": 36, "own": true,
	})
	if code != http.StatusOK || body["ok"] != true {
		t.Fatalf("resize live agent: status %d (%v)", code, body)
	}
	if body["cols"] != float64(112) || body["rows"] != float64(36) {
		t.Fatalf("unexpected cols/rows: %v", body)
	}
	if !strings.Contains(env.calls(), `"columns":112`) || !strings.Contains(env.calls(), `"rows":36`) {
		t.Fatalf("expected rex resize call in log:\n%s", env.calls())
	}

	// Out-of-bounds sizes clamp cleanly.
	code, body = env.call(http.MethodPost, "/api/term/resize", cookieCred, map[string]any{
		"key": key, "cols": 5, "rows": 999,
	})
	if code != http.StatusOK || body["cols"] != float64(minCols) || body["rows"] != float64(maxRows) {
		t.Fatalf("clamped resize: status %d (%v)", code, body)
	}

	// Disown succeeds cleanly even in CLI-fallback mode.
	code, body = env.call(http.MethodPost, "/api/term/disown", cookieCred, map[string]any{"key": key})
	if code != http.StatusOK || body["ok"] != true {
		t.Fatalf("disown live agent: status %d (%v)", code, body)
	}
}

func TestTermStreamFallbackSSE(t *testing.T) {
	env := newTestEnv(t)
	key := env.agent("block:sse1")
	html := `<div style="font-family: monospace">hello from rex</div>`
	if err := os.WriteFile(filepath.Join(env.home, "screen.txt"), []byte(html), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ts := httptest.NewServer(env.srv)
	defer ts.Close()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/term/stream?key="+key, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = testHost
	req.AddCookie(&http.Cookie{Name: cookieName, Value: testToken})

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("stream connect: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("unexpected status/type: %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}

	sc := bufio.NewScanner(resp.Body)
	var eventName, dataLine string
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "event: ") {
			eventName = strings.TrimPrefix(line, "event: ")
		} else if strings.HasPrefix(line, "data: ") {
			dataLine = strings.TrimPrefix(line, "data: ")
			break
		}
	}
	cancel()
	if eventName != "frame" || !strings.Contains(dataLine, "hello from rex") {
		t.Fatalf("unexpected SSE event %q data %q", eventName, dataLine)
	}
}

// mockRexServer speaks minimal RFC 6455 + rex.control.v1 + rex.data.terminal.v1
// over httptest so rexBridge RPC, ownership, typing, and stream fan-out can be
// verified end-to-end without touching any live Rex session.
type mockRexServer struct {
	mu           sync.Mutex
	clientID     string
	cols         int
	rows         int
	owner        string
	html         string
	typed        []string
	attached     map[string]bool
	dataConnects int
	dataCh       chan []byte
	closedCh     chan struct{}
}

func startMockRex(t *testing.T) (*mockRexServer, string) {
	t.Helper()
	m := &mockRexServer{
		clientID: "client:mock-agentdesk",
		cols:     200,
		rows:     60,
		owner:    "client:rex-app",
		html:     `<div style="font-family: monospace">initial screen</div>`,
		attached: map[string]bool{},
		dataCh:   make(chan []byte, 16),
		closedCh: make(chan struct{}),
	}
	srv := httptest.NewServer(http.HandlerFunc(m.serveHTTP))
	t.Cleanup(func() {
		close(m.closedCh)
		srv.Close()
	})
	return m, "ws://" + strings.TrimPrefix(srv.URL, "http://")
}

func (m *mockRexServer) serveHTTP(w http.ResponseWriter, r *http.Request) {
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "no hijack", http.StatusInternalServerError)
		return
	}
	key := r.Header.Get("Sec-WebSocket-Key")
	proto := r.Header.Get("Sec-WebSocket-Protocol")
	sum := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	accept := base64.StdEncoding.EncodeToString(sum[:])

	conn, rw, err := hj.Hijack()
	if err != nil {
		return
	}
	defer conn.Close()

	_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n" +
		"Sec-WebSocket-Accept: " + accept + "\r\nSec-WebSocket-Protocol: " + proto + "\r\n\r\n")
	_ = rw.Flush()

	if r.URL.Path == "/api/data" {
		m.serveData(conn, rw)
		return
	}
	m.serveControl(conn, rw)
}

func (m *mockRexServer) serveControl(conn io.ReadWriteCloser, rw *bufio.ReadWriter) {
	_, helloRaw, err := readWSFrame(rw)
	if err != nil || !strings.Contains(string(helloRaw), `"hello"`) {
		return
	}
	welcome, _ := json.Marshal(map[string]any{
		"type":     "welcome",
		"protocol": "rex.control.v1",
		"client":   map[string]string{"id": m.clientID},
	})
	_ = writeWSFrame(rw, 1, welcome)

	for {
		op, msg, err := readWSFrame(rw)
		if err != nil || op == 8 {
			return
		}
		if op == 9 { // ping -> pong
			_ = writeWSFrame(rw, 10, msg)
			continue
		}
		var req struct {
			ID      string          `json:"id"`
			Method  string          `json:"method"`
			Payload json.RawMessage `json:"payload"`
		}
		if json.Unmarshal(msg, &req) != nil {
			continue
		}
		payload := m.handleMethod(req.Method, req.Payload)
		resp, _ := json.Marshal(map[string]any{"type": "response", "id": req.ID, "seq": 1, "payload": payload})
		if err := writeWSFrame(rw, 1, resp); err != nil {
			return
		}
	}
}

func (m *mockRexServer) handleMethod(method string, raw json.RawMessage) any {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch method {
	case "session.attach":
		var p struct{ SessionID string `json:"session_id"` }
		_ = json.Unmarshal(raw, &p)
		m.attached[p.SessionID] = true
		return map[string]any{"view": map[string]any{"revision": 1}}
	case "session.own_block":
		var p struct {
			BlockIDs []string `json:"block_ids"`
			Mode     string   `json:"mode"`
		}
		_ = json.Unmarshal(raw, &p)
		m.owner = m.clientID
		blocks := make([]map[string]string, 0, len(p.BlockIDs))
		for _, id := range p.BlockIDs {
			blocks = append(blocks, map[string]string{"block_id": id, "owner": m.owner})
		}
		return map[string]any{"blocks": blocks}
	case "session.disown_block":
		var p struct{ BlockIDs []string `json:"block_ids"` }
		_ = json.Unmarshal(raw, &p)
		m.owner = "client:rex-app"
		m.cols, m.rows = 200, 60
		blocks := make([]map[string]string, 0, len(p.BlockIDs))
		for _, id := range p.BlockIDs {
			blocks = append(blocks, map[string]string{"block_id": id, "owner": m.owner})
		}
		return map[string]any{"blocks": blocks}
	case "com.superlogical.terminal.resize":
		var p struct {
			Args struct {
				Columns int `json:"columns"`
				Rows    int `json:"rows"`
			} `json:"args"`
		}
		_ = json.Unmarshal(raw, &p)
		m.cols, m.rows = p.Args.Columns, p.Args.Rows
		return map[string]any{}
	case "com.superlogical.terminal.size":
		return map[string]any{"columns": m.cols, "rows": m.rows, "owner": m.owner}
	case "com.superlogical.terminal.format":
		var p struct {
			Args struct {
				Format string `json:"format"`
			} `json:"args"`
		}
		_ = json.Unmarshal(raw, &p)
		if p.Args.Format == "html" {
			return map[string]any{"content": m.html}
		}
		return map[string]any{"content": "\x1b[1;5H"}
	case "com.superlogical.terminal.write":
		var p struct {
			Args struct {
				Data string `json:"data"`
			} `json:"args"`
		}
		_ = json.Unmarshal(raw, &p)
		m.typed = append(m.typed, p.Args.Data)
		return map[string]any{}
	case "data.connect":
		m.dataConnects++
		ticket := base64.RawURLEncoding.EncodeToString([]byte("0123456789abcdef"))
		return map[string]any{"ticket": ticket}
	}
	return map[string]any{}
}

func (m *mockRexServer) serveData(conn io.ReadWriteCloser, rw *bufio.ReadWriter) {
	_, _, err := readWSFrame(rw)
	if err != nil {
		return
	}
	welcome := make([]byte, 32)
	welcome[0] = 0x81
	copy(welcome[1:17], []byte("token0123456789a"))
	binary.LittleEndian.PutUint32(welcome[20:24], 5000)
	binary.LittleEndian.PutUint64(welcome[24:32], 42)
	if err := writeWSFrame(rw, 2, welcome); err != nil {
		return
	}
	// Send snapshot followed by initial resize APC.
	initResize := []byte("GHOSTSNP\x1b_rex1;42;{\"type\":\"resize\",\"cols\":200,\"rows\":60}\x1b\\")
	if err := writeWSFrame(rw, 2, initResize); err != nil {
		return
	}
	go func() {
		for {
			op, _, err := readWSFrame(rw)
			if err != nil || op == 8 {
				_ = conn.Close()
				return
			}
		}
	}()
	for {
		select {
		case chunk := <-m.dataCh:
			if err := writeWSFrame(rw, 2, chunk); err != nil {
				return
			}
		case <-m.closedCh:
			return
		}
	}
}

func readWSFrame(r *bufio.ReadWriter) (byte, []byte, error) {
	head := make([]byte, 2)
	if _, err := io.ReadFull(r, head); err != nil {
		return 0, nil, err
	}
	op := head[0] & 0x0f
	masked := head[1]&0x80 != 0
	n := uint64(head[1] & 0x7f)
	if n == 126 {
		var ext [2]byte
		if _, err := io.ReadFull(r, ext[:]); err != nil {
			return 0, nil, err
		}
		n = uint64(binary.BigEndian.Uint16(ext[:]))
	} else if n == 127 {
		var ext [8]byte
		if _, err := io.ReadFull(r, ext[:]); err != nil {
			return 0, nil, err
		}
		n = binary.BigEndian.Uint64(ext[:])
	}
	var mask [4]byte
	if masked {
		if _, err := io.ReadFull(r, mask[:]); err != nil {
			return 0, nil, err
		}
	}
	payload := make([]byte, n)
	if _, err := io.ReadFull(r, payload); err != nil {
		return 0, nil, err
	}
	if masked {
		for i := range payload {
			payload[i] ^= mask[i%4]
		}
	}
	return op, payload, nil
}

func writeWSFrame(w *bufio.ReadWriter, op byte, payload []byte) error {
	var head []byte
	head = append(head, 0x80|op)
	switch {
	case len(payload) < 126:
		head = append(head, byte(len(payload)))
	case len(payload) <= 0xffff:
		head = append(head, 126, byte(len(payload)>>8), byte(len(payload)))
	default:
		var ext [8]byte
		binary.BigEndian.PutUint64(ext[:], uint64(len(payload)))
		head = append(head, 127)
		head = append(head, ext[:]...)
	}
	if _, err := w.Write(head); err != nil {
		return err
	}
	if _, err := w.Write(payload); err != nil {
		return err
	}
	return w.Flush()
}

func TestRexBridgeStreamingOwnershipAndFanout(t *testing.T) {
	mock, wsURL := startMockRex(t)
	env := newTestEnv(t)
	t.Setenv("REX_SERVER", wsURL)

	key := env.agent("block:live1")
	env.eng.mu.Lock()
	env.eng.agents[0].SessionID = "session:mock-1"
	a := env.eng.agents[0]
	env.eng.mu.Unlock()

	// 1. Resize + OwnTake claims ownership and updates size over the open socket.
	code, body := env.call(http.MethodPost, "/api/term/resize", cookieCred, map[string]any{
		"key": key, "cols": 94, "rows": 32, "own": true,
	})
	if code != http.StatusOK || body["owned"] != true || body["cols"] != float64(94) {
		t.Fatalf("resize+own failed: %d %v", code, body)
	}

	// 2. Typing routes directly through rexBridge over WebSocket (zero rex subprocess calls).
	code, _ = env.call(http.MethodPost, "/api/term/type", cookieCred, map[string]any{"key": key, "text": "ls\r"})
	if code != http.StatusOK {
		t.Fatalf("type status %d", code)
	}
	mock.mu.Lock()
	typed := strings.Join(mock.typed, "")
	mock.mu.Unlock()
	if typed != "ls\r" {
		t.Fatalf("typed = %q, want %q", typed, "ls\r")
	}

	// 3. Two concurrent subscribers fan out over ONE single data.connect stream.
	ctx := context.Background()
	ch1, _, unsub1, err := env.eng.subscribeTerm(ctx, a, false)
	if err != nil {
		t.Fatalf("sub1: %v", err)
	}
	defer unsub1()
	ch2, _, unsub2, err := env.eng.subscribeTerm(ctx, a, false)
	if err != nil {
		t.Fatalf("sub2: %v", err)
	}
	defer unsub2()

	// Drain initial frame on both subscribers.
	waitFrame := func(ch <-chan termEvent, want string) termFrame {
		t.Helper()
		deadline := time.After(3 * time.Second)
		for {
			select {
			case ev := <-ch:
				if ev.Frame != nil {
					for _, row := range ev.Frame.Lines {
						for _, run := range row {
							if strings.Contains(run.Text, want) {
								return *ev.Frame
							}
						}
					}
				}
			case <-deadline:
				t.Fatalf("timed out waiting for frame containing %q", want)
			}
		}
	}

	f1 := waitFrame(ch1, "initial screen")
	f2 := waitFrame(ch2, "initial screen")
	if !f1.Owned || !f2.Owned || f1.Cols != 94 {
		t.Fatalf("unexpected initial frames: %+v %+v", f1, f2)
	}

	// Push live terminal bytes -> both subscribers get the updated frame from ONE stream.
	mock.mu.Lock()
	mock.html = `<div style="font-family: monospace">streamed update</div>`
	connects := mock.dataConnects
	mock.mu.Unlock()
	if connects > 1 {
		t.Fatalf("expected at most 1 data.connect for 2 subscribers, got %d", connects)
	}
	mock.dataCh <- []byte("streamed update\r\n")
	waitFrame(ch1, "streamed update")
	waitFrame(ch2, "streamed update")

	// 4. Disown immediately restores Rex.app's ownership and original 200x60 dimensions.
	code, _ = env.call(http.MethodPost, "/api/term/disown", cookieCred, map[string]any{"key": key})
	if code != http.StatusOK {
		t.Fatalf("disown status %d", code)
	}
	frame, err := env.eng.captureTermFrame(ctx, a)
	if err != nil {
		t.Fatalf("capture after disown: %v", err)
	}
	if frame.Owned || frame.Cols != 200 || frame.Rows != 60 {
		t.Fatalf("after disown got owned=%t %dx%d, want false 200x60", frame.Owned, frame.Cols, frame.Rows)
	}
}

// TestLiveRexBridge exercises rexBridge against the live local Rex server when
// REXSTREAM_LIVE=1 is set. It creates its own throwaway ad-spike-bridge session,
// simulates Rex.app holding 210x58 while Agent Desk takes 88x30 and disowns back,
// measures real keystroke-to-frame push latency, and destroys the spike session.
func TestLiveRexBridge(t *testing.T) {
	if os.Getenv("REXSTREAM_LIVE") != "1" {
		t.Skip("set REXSTREAM_LIVE=1 to run against live Rex server")
	}
	addr, err := rexstream.AddressFromEnv()
	if err != nil {
		t.Fatalf("REX_SERVER: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	rexApp, err := rexstream.Dial(ctx, addr, rexstream.ClientInfo{Kind: "other", Name: "bridge-rexapp-standin"})
	if err != nil {
		t.Fatalf("dial standin: %v", err)
	}
	defer rexApp.Close()

	sid, bid, err := rexApp.NewSession(ctx, "ad-spike-bridge", map[string]any{
		"shell":   "none",
		"command": []string{"/bin/cat"},
		"size":    map[string]int{"columns": 210, "rows": 58},
	})
	if err != nil {
		t.Fatalf("new spike session: %v", err)
	}
	t.Cleanup(func() {
		cCtx, cCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cCancel()
		c, derr := rexstream.Dial(cCtx, addr, rexstream.ClientInfo{Kind: "other", Name: "bridge-cleanup"})
		if derr == nil {
			_, _ = c.Attach(cCtx, sid)
			_ = c.DestroySession(cCtx, sid)
			_ = c.Close()
		}
	})
	if _, err := rexApp.Attach(ctx, sid); err != nil {
		t.Fatalf("standin attach: %v", err)
	}
	if _, err := rexApp.Own(ctx, sid, []string{bid}, rexstream.OwnTake); err != nil {
		t.Fatalf("standin own: %v", err)
	}
	if err := rexApp.Resize(ctx, sid, bid, 210, 58); err != nil {
		t.Fatalf("standin resize: %v", err)
	}

	bridge := newRexBridge()
	defer bridge.Close()
	target := agents.Agent{SessionID: sid, BlockID: bid}

	// Subscribe via bridge and verify live stream receives echoed keystrokes fast.
	ch, _, unsub, err := bridge.Subscribe(ctx, target, false)
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	defer unsub()

	// Wait for initial frame.
	select {
	case ev := <-ch:
		if ev.Frame == nil || ev.Frame.Cols != 210 || ev.Frame.Rows != 58 || ev.Frame.Owned {
			t.Fatalf("initial live frame: %+v", ev.Frame)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for initial live frame")
	}

	// Agent Desk takes ownership and resizes to panel width 88x30.
	owned, err := bridge.Resize(ctx, target, 88, 30, true)
	if err != nil || !owned {
		t.Fatalf("bridge resize+own: owned=%t err=%v", owned, err)
	}
	deadline := time.After(2 * time.Second)
	for {
		select {
		case ev := <-ch:
			if ev.Frame != nil && ev.Frame.Owned && ev.Frame.Cols == 88 && ev.Frame.Rows == 30 {
				goto resizedOK
			}
		case <-deadline:
			t.Fatal("timed out waiting for resized 88x30 owned frame")
		}
	}
resizedOK:

	// Measure end-to-end keystroke -> streamed rendered HTML frame latency.
	t0 := time.Now()
	marker := "BRIDGE_LIVE_OK"
	if err := bridge.Type(ctx, target, marker+"\r\n"); err != nil {
		t.Fatalf("bridge type: %v", err)
	}
	deadline = time.After(2 * time.Second)
	for {
		select {
		case ev := <-ch:
			if ev.Frame != nil {
				for _, line := range ev.Frame.Lines {
					for _, run := range line {
						if strings.Contains(run.Text, marker) {
							t.Logf("live keystroke-to-rendered-SSE-frame latency: %s (cols=%d rows=%d owned=%t)",
								time.Since(t0).Round(time.Microsecond), ev.Frame.Cols, ev.Frame.Rows, ev.Frame.Owned)
							goto typedOK
						}
					}
				}
			}
		case <-deadline:
			t.Fatalf("timed out waiting for %q in live frame", marker)
		}
	}
typedOK:

	// Disown -> Rex.app stand-in immediately regains 210x58.
	if err := bridge.Disown(ctx, target); err != nil {
		t.Fatalf("bridge disown: %v", err)
	}
	deadline = time.After(2 * time.Second)
	for {
		select {
		case ev := <-ch:
			if ev.Frame != nil && !ev.Frame.Owned && ev.Frame.Cols == 210 && ev.Frame.Rows == 58 {
				t.Logf("disown cleanly restored stand-in size: %dx%d owned=%t", ev.Frame.Cols, ev.Frame.Rows, ev.Frame.Owned)
				return
			}
		case <-deadline:
			t.Fatal("timed out waiting for disowned 210x58 restore frame")
		}
	}
}
