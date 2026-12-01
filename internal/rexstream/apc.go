package rexstream

import (
	"bytes"
	"encoding/json"
	"strconv"
)

// Rex marks its own messages in a terminal stream as an APC escape:
// ESC _ rex1;<nonce>;<json> ESC \ where nonce is the WELCOME's, in decimal.
const (
	apcIntro = "\x1b_rex1;"
	apcEnd   = "\x1b\\"
	// maxAPC bounds a message body; anything longer is a program's lookalike
	// and passes through as output.
	maxAPC = 64 << 10
)

// Message types Rex puts in a terminal stream.
const (
	MsgResize      = "resize"
	MsgTheme       = "theme"
	MsgChildExited = "child_exited"
)

// Message is one of Rex's own messages, at its place in the stream.
type Message struct {
	Type string
	Raw  json.RawMessage
}

// Resize is a resize message: the terminal's size from here on.
type Resize struct {
	Cols  int     `json:"cols"`
	Rows  int     `json:"rows"`
	CellW int     `json:"cell_width_px"`
	CellH int     `json:"cell_height_px"`
	Owner *string `json:"owner"`
}

// Resize decodes a resize message.
func (m Message) Resize() (Resize, error) {
	var r Resize
	err := json.Unmarshal(m.Raw, &r)
	return r, err
}

// Piece is one part of a terminal stream, in order: either program output
// for an emulator or a Rex message to apply at exactly that point.
type Piece struct {
	Output []byte
	Msg    *Message
}

// splitter separates Rex's messages from program output. It keeps state
// across feeds, because a message can straddle WebSocket messages.
type splitter struct {
	nonce []byte // decimal
	buf   []byte // a possible message seen so far, starting at ESC
	out   []Piece
	run   []byte // output not yet put in a piece
}

func newSplitter(nonce uint64) *splitter {
	return &splitter{nonce: strconv.AppendUint(nil, nonce, 10)}
}

// feed returns the pieces p completes. Output at the end of p that may be
// the start of a message is held until the next feed.
func (s *splitter) feed(p []byte) []Piece {
	s.out = nil
	for len(p) > 0 {
		if len(s.buf) == 0 {
			p = s.ground(p)
			continue
		}
		p = s.inSequence(p)
	}
	s.flushRun()
	return s.out
}

// ground copies output up to the next ESC, which may open a message.
func (s *splitter) ground(p []byte) []byte {
	i := bytes.IndexByte(p, 0x1b)
	if i < 0 {
		s.run = append(s.run, p...)
		return nil
	}
	s.run = append(s.run, p[:i]...)
	s.buf = append(s.buf, 0x1b)
	return p[i+1:]
}

// inSequence consumes bytes of a possible message, one at a time.
func (s *splitter) inSequence(p []byte) []byte {
	b := p[0]
	if len(s.buf) < len(apcIntro) {
		if b != apcIntro[len(s.buf)] {
			s.spill() // not ours; b is looked at again in ground
			return p
		}
		s.buf = append(s.buf, b)
		return p[1:]
	}
	s.buf = append(s.buf, b)
	if bytes.HasSuffix(s.buf, []byte(apcEnd)) {
		s.complete()
	} else if len(s.buf) > maxAPC {
		s.spill()
	}
	return p[1:]
}

// complete handles a finished APC: ours becomes a message, a lookalike
// (wrong nonce, printed by a program) stays in the output.
func (s *splitter) complete() {
	body := s.buf[len(apcIntro) : len(s.buf)-len(apcEnd)]
	nonce, js, found := bytes.Cut(body, []byte(";"))
	var head struct {
		Type string `json:"type"`
	}
	if !found || !bytes.Equal(nonce, s.nonce) || json.Unmarshal(js, &head) != nil {
		s.spill()
		return
	}
	s.flushRun()
	raw := append(json.RawMessage(nil), js...)
	s.out = append(s.out, Piece{Msg: &Message{Type: head.Type, Raw: raw}})
	s.buf = s.buf[:0]
}

func (s *splitter) spill() {
	s.run = append(s.run, s.buf...)
	s.buf = s.buf[:0]
}

func (s *splitter) flushRun() {
	if len(s.run) == 0 {
		return
	}
	s.out = append(s.out, Piece{Output: s.run})
	s.run = nil
}
