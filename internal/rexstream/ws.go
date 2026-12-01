// Package rexstream talks to a Rex server directly: one long-lived control
// connection for method calls and events, and data connections that stream a
// terminal's output as it happens, so nothing has to spawn the rex CLI or poll.
//
// The wire protocol is the one the server documents at GET /llms.txt.
package rexstream

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// WebSocket opcodes and limits (RFC 6455).
const (
	opContinuation = 0x0
	opText         = 0x1
	opBinary       = 0x2
	opClose        = 0x8
	opPing         = 0x9
	opPong         = 0xA

	wsGUID          = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
	maxControlFrame = 125
	// maxMessage bounds one reassembled message. Rex sends at most 1 MiB on
	// the control connection and 64 KiB per data message.
	maxMessage = 4 << 20

	CloseNormal    = 1000
	CloseGoingAway = 1001
	// CloseBlockClosed is Rex's status for a data stream whose block closed.
	CloseBlockClosed = 4000
	// CloseReconnectRequired means start a new stream with a new ticket.
	CloseReconnectRequired = 1013
)

// CloseError is a close frame from the server, or the absence of one.
type CloseError struct {
	Code   int
	Reason string
}

func (e *CloseError) Error() string {
	return fmt.Sprintf("websocket closed: %d %s", e.Code, e.Reason)
}

// wsConn is a minimal client WebSocket: enough for Rex's two connection kinds.
// Reads happen on one goroutine; writes may come from any (wmu orders them).
type wsConn struct {
	conn net.Conn
	br   *bufio.Reader
	wmu  sync.Mutex
	// closeSent is set once a close frame went out, so it goes out only once.
	closeSent bool
}

// dialWS opens a WebSocket on addr at path, asking for subprotocol.
func dialWS(ctx context.Context, addr Address, path, subprotocol string) (*wsConn, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, addr.Network, addr.Address)
	if err != nil {
		return nil, fmt.Errorf("dial rex server: %w", err)
	}
	if deadline, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(deadline); err != nil {
			conn.Close()
			return nil, err
		}
	}
	ws, err := handshake(conn, addr.Host, path, subprotocol)
	if err != nil {
		conn.Close()
		return nil, err
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		conn.Close()
		return nil, err
	}
	return ws, nil
}

func handshake(conn net.Conn, host, path, subprotocol string) (*wsConn, error) {
	keyBytes := make([]byte, 16)
	if _, err := rand.Read(keyBytes); err != nil {
		return nil, err
	}
	key := base64.StdEncoding.EncodeToString(keyBytes)
	req, err := http.NewRequest(http.MethodGet, "http://"+host+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Sec-WebSocket-Key", key)
	req.Header.Set("Sec-WebSocket-Version", "13")
	req.Header.Set("Sec-WebSocket-Protocol", subprotocol)
	if err := req.Write(conn); err != nil {
		return nil, fmt.Errorf("send upgrade: %w", err)
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		return nil, fmt.Errorf("read upgrade: %w", err)
	}
	if err := checkUpgrade(resp, key, subprotocol); err != nil {
		return nil, err
	}
	return &wsConn{conn: conn, br: br}, nil
}

func checkUpgrade(resp *http.Response, key, subprotocol string) error {
	if resp.StatusCode != http.StatusSwitchingProtocols {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512)) // best effort: the status already says it failed
		return fmt.Errorf("upgrade refused: %s %s", resp.Status, strings.TrimSpace(string(body)))
	}
	if !strings.EqualFold(resp.Header.Get("Upgrade"), "websocket") {
		return errors.New("upgrade refused: no websocket upgrade header")
	}
	sum := sha1.Sum([]byte(key + wsGUID))
	if resp.Header.Get("Sec-WebSocket-Accept") != base64.StdEncoding.EncodeToString(sum[:]) {
		return errors.New("upgrade refused: bad Sec-WebSocket-Accept")
	}
	if got := resp.Header.Get("Sec-WebSocket-Protocol"); got != subprotocol {
		return fmt.Errorf("server chose subprotocol %q, want %q", got, subprotocol)
	}
	return nil
}

// readMessage returns the next text or binary message, answering pings and
// reassembling fragments on the way. A close frame returns *CloseError.
func (w *wsConn) readMessage() (int, []byte, error) {
	var opcode int
	var msg []byte
	for {
		fin, op, payload, err := w.readFrame()
		if err != nil {
			return 0, nil, err
		}
		switch op {
		case opPing:
			if err := w.writeFrame(opPong, payload); err != nil {
				return 0, nil, err
			}
			continue
		case opPong:
			continue
		case opClose:
			return 0, nil, w.onClose(payload)
		case opContinuation:
			if opcode == 0 {
				return 0, nil, errors.New("websocket: continuation without a message")
			}
		default:
			if opcode != 0 {
				return 0, nil, errors.New("websocket: new message inside a fragmented one")
			}
			opcode = op
		}
		if len(msg)+len(payload) > maxMessage {
			return 0, nil, errors.New("websocket: message too large")
		}
		msg = append(msg, payload...)
		if fin {
			return opcode, msg, nil
		}
	}
}

// onClose answers the server's close frame and reports its status.
func (w *wsConn) onClose(payload []byte) error {
	ce := &CloseError{Code: 1005}
	if len(payload) >= 2 {
		ce.Code = int(binary.BigEndian.Uint16(payload))
		ce.Reason = string(payload[2:])
	}
	// Echo the status, as RFC 6455 asks; the connection is ending either way.
	if err := w.sendClose(ce.Code, ""); err != nil && !errors.Is(err, net.ErrClosed) {
		return errors.Join(ce, err)
	}
	return ce
}

func (w *wsConn) readFrame() (bool, int, []byte, error) {
	var head [2]byte
	if _, err := io.ReadFull(w.br, head[:]); err != nil {
		return false, 0, nil, w.dropped(err)
	}
	fin := head[0]&0x80 != 0
	op := int(head[0] & 0x0F)
	if head[0]&0x70 != 0 {
		return false, 0, nil, errors.New("websocket: reserved bits set (compression was not offered)")
	}
	if head[1]&0x80 != 0 {
		return false, 0, nil, errors.New("websocket: server frame is masked")
	}
	n, err := w.readLength(head[1] & 0x7F)
	if err != nil {
		return false, 0, nil, w.dropped(err)
	}
	if op >= opClose && (n > maxControlFrame || !fin) {
		return false, 0, nil, errors.New("websocket: bad control frame")
	}
	if n > maxMessage {
		return false, 0, nil, errors.New("websocket: frame too large")
	}
	payload := make([]byte, n)
	if _, err := io.ReadFull(w.br, payload); err != nil {
		return false, 0, nil, w.dropped(err)
	}
	return fin, op, payload, nil
}

func (w *wsConn) readLength(b byte) (uint64, error) {
	switch b {
	case 126:
		var ext [2]byte
		_, err := io.ReadFull(w.br, ext[:])
		return uint64(binary.BigEndian.Uint16(ext[:])), err
	case 127:
		var ext [8]byte
		_, err := io.ReadFull(w.br, ext[:])
		return binary.BigEndian.Uint64(ext[:]), err
	default:
		return uint64(b), nil
	}
}

// dropped turns a connection that ended without a close frame into status 1006.
func (w *wsConn) dropped(err error) error {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return &CloseError{Code: 1006, Reason: "connection dropped"}
	}
	return err
}

// writeFrame sends one masked, final frame.
func (w *wsConn) writeFrame(op int, payload []byte) error {
	w.wmu.Lock()
	defer w.wmu.Unlock()
	if w.closeSent {
		return net.ErrClosed
	}
	return w.writeFrameLocked(op, payload)
}

func (w *wsConn) writeFrameLocked(op int, payload []byte) error {
	frame := make([]byte, 0, len(payload)+14)
	frame = append(frame, 0x80|byte(op))
	n := len(payload)
	switch {
	case n < 126:
		frame = append(frame, 0x80|byte(n))
	case n <= 0xFFFF:
		frame = append(frame, 0x80|126)
		frame = binary.BigEndian.AppendUint16(frame, uint16(n))
	default:
		frame = append(frame, 0x80|127)
		frame = binary.BigEndian.AppendUint64(frame, uint64(n))
	}
	var mask [4]byte
	if _, err := rand.Read(mask[:]); err != nil {
		return err
	}
	frame = append(frame, mask[:]...)
	start := len(frame)
	frame = append(frame, payload...)
	for i := range payload {
		frame[start+i] ^= mask[i%4]
	}
	_, err := w.conn.Write(frame)
	return err
}

// sendClose sends a close frame once; later writes fail with net.ErrClosed.
func (w *wsConn) sendClose(code int, reason string) error {
	w.wmu.Lock()
	defer w.wmu.Unlock()
	if w.closeSent {
		return nil
	}
	w.closeSent = true
	payload := binary.BigEndian.AppendUint16(nil, uint16(code))
	payload = append(payload, reason...)
	if len(payload) > maxControlFrame {
		payload = payload[:maxControlFrame]
	}
	return w.writeFrameLocked(opClose, payload)
}

// close ends the connection: a close frame with code, then the socket.
func (w *wsConn) close(code int) error {
	sendErr := w.sendClose(code, "")
	closeErr := w.conn.Close()
	if sendErr != nil && !errors.Is(sendErr, net.ErrClosed) {
		return sendErr
	}
	return closeErr
}
