package rexstream

import (
	"bufio"
	"bytes"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"testing"
)

// fakeServer is the server end of a net.Pipe, speaking just enough
// WebSocket to script what Rex would send.
type fakeServer struct {
	conn net.Conn
	br   *bufio.Reader
}

// pipeWS returns a client wsConn and the scripted server behind it.
func pipeWS(t *testing.T, subprotocol string) (*wsConn, *fakeServer) {
	t.Helper()
	cc, sc := net.Pipe()
	t.Cleanup(func() { cc.Close(); sc.Close() })
	srv := &fakeServer{conn: sc, br: bufio.NewReader(sc)}
	accepted := make(chan error, 1)
	go func() { accepted <- srv.accept(subprotocol) }()
	ws, err := handshake(cc, hostForUnix, controlPath, subprotocol)
	if err != nil {
		t.Fatalf("handshake: %v", err)
	}
	if err := <-accepted; err != nil {
		t.Fatalf("accept: %v", err)
	}
	return ws, srv
}

func (f *fakeServer) accept(subprotocol string) error {
	req, err := http.ReadRequest(f.br)
	if err != nil {
		return err
	}
	if req.Header.Get("Sec-WebSocket-Protocol") != subprotocol || req.Header.Get("Sec-WebSocket-Extensions") != "" {
		return fmt.Errorf("bad upgrade headers: %v", req.Header)
	}
	sum := sha1.Sum([]byte(req.Header.Get("Sec-WebSocket-Key") + wsGUID))
	resp := "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n" +
		"Sec-WebSocket-Accept: " + base64.StdEncoding.EncodeToString(sum[:]) + "\r\n" +
		"Sec-WebSocket-Protocol: " + subprotocol + "\r\n\r\n"
	_, err = f.conn.Write([]byte(resp))
	return err
}

// send writes one unmasked server frame.
func (f *fakeServer) send(fin bool, op int, payload []byte) error {
	b0 := byte(op)
	if fin {
		b0 |= 0x80
	}
	frame := []byte{b0}
	switch n := len(payload); {
	case n < 126:
		frame = append(frame, byte(n))
	case n <= 0xFFFF:
		frame = binary.BigEndian.AppendUint16(append(frame, 126), uint16(n))
	default:
		frame = binary.BigEndian.AppendUint64(append(frame, 127), uint64(n))
	}
	_, err := f.conn.Write(append(frame, payload...))
	return err
}

// recv reads one client frame, which must be masked, and unmasks it.
func (f *fakeServer) recv() (int, []byte, error) {
	var head [2]byte
	if _, err := io.ReadFull(f.br, head[:]); err != nil {
		return 0, nil, err
	}
	if head[1]&0x80 == 0 {
		return 0, nil, errors.New("client frame not masked")
	}
	n := uint64(head[1] & 0x7F)
	switch n {
	case 126:
		var ext [2]byte
		if _, err := io.ReadFull(f.br, ext[:]); err != nil {
			return 0, nil, err
		}
		n = uint64(binary.BigEndian.Uint16(ext[:]))
	case 127:
		var ext [8]byte
		if _, err := io.ReadFull(f.br, ext[:]); err != nil {
			return 0, nil, err
		}
		n = binary.BigEndian.Uint64(ext[:])
	}
	buf := make([]byte, 4+n)
	if _, err := io.ReadFull(f.br, buf); err != nil {
		return 0, nil, err
	}
	payload := buf[4:]
	for i := range payload {
		payload[i] ^= buf[i%4]
	}
	return int(head[0] & 0x0F), payload, nil
}

func TestWSFramesAndClose(t *testing.T) {
	ws, srv := pipeWS(t, TerminalProtocol)
	big := bytes.Repeat([]byte("x"), 70000)
	script := make(chan error, 1)
	go func() {
		script <- func() error {
			steps := []func() error{
				func() error { return srv.send(false, opText, []byte("hel")) },
				func() error { return srv.send(true, opContinuation, []byte("lo")) },
				func() error { return srv.send(true, opPing, []byte("p")) },
				func() error {
					op, p, err := srv.recv()
					if err == nil && (op != opPong || string(p) != "p") {
						err = fmt.Errorf("want pong p, got %d %q", op, p)
					}
					return err
				},
				func() error { return srv.send(true, opBinary, bytes.Repeat([]byte("y"), 300)) },
				func() error { return srv.send(true, opBinary, big) },
				func() error { return srv.send(true, opClose, append([]byte{0x0F, 0xA0}, "block closed"...)) },
				func() error {
					op, p, err := srv.recv()
					if err == nil && (op != opClose || binary.BigEndian.Uint16(p) != CloseBlockClosed) {
						err = fmt.Errorf("want close echo 4000, got %d %v", op, p)
					}
					return err
				},
			}
			for _, step := range steps {
				if err := step(); err != nil {
					return err
				}
			}
			return nil
		}()
	}()
	expect := []struct {
		op  int
		len int
	}{{opText, 5}, {opBinary, 300}, {opBinary, len(big)}}
	for _, e := range expect {
		op, msg, err := ws.readMessage()
		if err != nil || op != e.op || len(msg) != e.len {
			t.Fatalf("got op %d len %d err %v, want op %d len %d", op, len(msg), err, e.op, e.len)
		}
	}
	_, _, err := ws.readMessage()
	var ce *CloseError
	if !errors.As(err, &ce) || ce.Code != CloseBlockClosed || ce.Reason != "block closed" {
		t.Fatalf("want CloseError 4000, got %v", err)
	}
	if err := <-script; err != nil {
		t.Fatal(err)
	}
}

func TestWSDropIs1006(t *testing.T) {
	ws, srv := pipeWS(t, TerminalProtocol)
	srv.conn.Close()
	_, _, err := ws.readMessage()
	var ce *CloseError
	if !errors.As(err, &ce) || ce.Code != 1006 {
		t.Fatalf("want 1006, got %v", err)
	}
}

func TestWSRejectsCompressedFrames(t *testing.T) {
	ws, srv := pipeWS(t, TerminalProtocol)
	go srv.conn.Write([]byte{0x80 | 0x40 | opText, 1, 'x'}) // RSV1 set
	if _, _, err := ws.readMessage(); err == nil {
		t.Fatal("a frame with RSV1 must fail: compression was never offered")
	}
}
