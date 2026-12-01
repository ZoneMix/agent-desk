package rexstream

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"time"
)

// Data connection handshake (little-endian, fixed layouts).
const (
	dataPath   = "/api/data"
	msgHello   = 0x01
	msgResume  = 0x02
	msgWelcome = 0x81
	msgReject  = 0x82
	ticketLen  = 16
	welcomeLen = 32
)

// RejectError is the server's REJECT of a data handshake.
type RejectError struct{ Reason byte }

var rejectReasons = map[byte]string{
	0x01: "unknown, expired, used or foreign ticket",
	0x02: "this client already streams that block",
	0x03: "stream unavailable",
	0x04: "limit reached",
	0x05: "malformed or late handshake",
	0x06: "server failed",
	0x07: "ticket is for another subprotocol",
}

func (e *RejectError) Error() string {
	if why, ok := rejectReasons[e.Reason]; ok {
		return fmt.Sprintf("data handshake rejected: 0x%02x %s", e.Reason, why)
	}
	return fmt.Sprintf("data handshake rejected: 0x%02x", e.Reason)
}

// Stream is one terminal's output stream. Pieces come in order: first the
// snapshot (in Ghostty's snapshot format), ending at the first resize
// message, then everything the program writes.
type Stream struct {
	addr     Address
	ws       *wsConn
	nonce    uint64
	token    [ticketLen]byte // secret: never log
	keepFor  time.Duration
	received uint64
	split    *splitter
}

// OpenStream redeems a ticket from Client.Ticket for a terminal stream.
func OpenStream(ctx context.Context, addr Address, ticket string) (*Stream, error) {
	raw, err := base64.RawURLEncoding.DecodeString(ticket)
	if err != nil || len(raw) != ticketLen {
		return nil, fmt.Errorf("ticket is not %d base64url bytes", ticketLen)
	}
	hello := append([]byte{msgHello}, raw...)
	s := &Stream{addr: addr}
	if err := s.handshake(ctx, hello); err != nil {
		return nil, err
	}
	s.split = newSplitter(s.nonce)
	return s, nil
}

func (s *Stream) handshake(ctx context.Context, first []byte) (err error) {
	ws, err := dialWS(ctx, s.addr, dataPath, TerminalProtocol)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = ws.close(CloseNormal) // cleanup only: the handshake error is the one to report
		}
	}()
	if deadline, ok := ctx.Deadline(); ok {
		if err := ws.conn.SetReadDeadline(deadline); err != nil {
			return err
		}
	}
	if err := ws.writeFrame(opBinary, first); err != nil {
		return fmt.Errorf("send handshake: %w", err)
	}
	_, msg, err := ws.readMessage()
	if err != nil {
		return fmt.Errorf("read handshake: %w", err)
	}
	if err := s.welcome(msg); err != nil {
		return err
	}
	if err := ws.conn.SetReadDeadline(time.Time{}); err != nil {
		return err
	}
	s.ws = ws
	return nil
}

func (s *Stream) welcome(msg []byte) error {
	if len(msg) == 2 && msg[0] == msgReject {
		return &RejectError{Reason: msg[1]}
	}
	if len(msg) != welcomeLen || msg[0] != msgWelcome {
		return fmt.Errorf("unexpected handshake reply (%d bytes)", len(msg))
	}
	nonce := binary.LittleEndian.Uint64(msg[24:32])
	if nonce == 0 || (s.nonce != 0 && nonce != s.nonce) {
		return errors.New("handshake reply has a bad channel nonce")
	}
	copy(s.token[:], msg[1:17])
	s.keepFor = time.Duration(binary.LittleEndian.Uint32(msg[20:24])) * time.Millisecond
	s.nonce = nonce
	return nil
}

// Nonce is the channel nonce that marks Rex's own messages.
func (s *Stream) Nonce() uint64 { return s.nonce }

// KeepFor is how long the server holds the stream for a resume.
func (s *Stream) KeepFor() time.Duration { return s.keepFor }

// Received counts stream bytes used so far, across resumes.
func (s *Stream) Received() uint64 { return s.received }

// Next blocks for the next part of the stream. It returns *CloseError when
// the stream ends; CloseBlockClosed means the block is gone for good.
func (s *Stream) Next() ([]Piece, error) {
	for {
		op, msg, err := s.ws.readMessage()
		if err != nil {
			return nil, err
		}
		if op != opBinary {
			continue // the stream is binary; a text message isn't part of it
		}
		s.received += uint64(len(msg))
		if pieces := s.split.feed(msg); len(pieces) > 0 {
			return pieces, nil
		}
	}
}

// Resume continues the stream on a new connection after this one dropped,
// from the first byte not yet received. No ticket or control connection.
func (s *Stream) Resume(ctx context.Context) error {
	if s.ws != nil {
		_ = s.ws.conn.Close() // the old connection is already gone or being replaced
	}
	msg := make([]byte, 0, 25)
	msg = append(msg, msgResume)
	msg = append(msg, s.token[:]...)
	msg = binary.LittleEndian.AppendUint64(msg, s.received)
	return s.handshake(ctx, msg)
}

// Close ends the stream for good (status 1000).
func (s *Stream) Close() error { return s.ws.close(CloseNormal) }

// Drop cuts the connection without a close frame, as a network loss would;
// the server then holds the stream for KeepFor, awaiting Resume.
func (s *Stream) Drop() error { return s.ws.conn.Close() }
