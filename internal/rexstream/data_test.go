package rexstream

import (
	"encoding/binary"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func welcomeMsg(nonce uint64, keepMs uint32) []byte {
	m := make([]byte, 0, welcomeLen)
	m = append(m, msgWelcome)
	for i := 0; i < ticketLen; i++ {
		m = append(m, byte(i+1))
	}
	m = append(m, 0, 0, 0)
	m = binary.LittleEndian.AppendUint32(m, keepMs)
	return binary.LittleEndian.AppendUint64(m, nonce)
}

func TestWelcome(t *testing.T) {
	var s Stream
	if err := s.welcome(welcomeMsg(42, 60000)); err != nil {
		t.Fatal(err)
	}
	if s.Nonce() != 42 || s.KeepFor() != time.Minute || s.token[0] != 1 || s.token[15] != 16 {
		t.Errorf("parsed %+v", s)
	}
	if err := s.welcome(welcomeMsg(43, 60000)); err == nil {
		t.Error("a resume that changes the nonce must fail")
	}
	var fresh Stream
	if err := fresh.welcome(welcomeMsg(0, 1)); err == nil {
		t.Error("a zero nonce must fail")
	}
}

func TestReject(t *testing.T) {
	var s Stream
	err := s.welcome([]byte{msgReject, 0x02})
	var re *RejectError
	if !errors.As(err, &re) || re.Reason != 0x02 || !strings.Contains(err.Error(), "already streams") {
		t.Fatalf("got %v", err)
	}
}

func TestOpenStreamRejectsBadTicket(t *testing.T) {
	if _, err := OpenStream(t.Context(), Address{}, "not-a-ticket"); err == nil {
		t.Fatal("want an error for a malformed ticket")
	}
}

func TestParseAddress(t *testing.T) {
	cases := []struct {
		in, network, addr string
		ok                bool
	}{
		{"unix:///tmp/rex%20dir/server.sock", "unix", "/tmp/rex dir/server.sock", true},
		{"/tmp/server.sock", "unix", "/tmp/server.sock", true},
		{"ws://127.0.0.1:7000", "tcp", "127.0.0.1:7000", true},
		{"ssh://host", "", "", false},
		{"", "", "", false},
	}
	for _, c := range cases {
		a, err := ParseAddress(c.in)
		if (err == nil) != c.ok || a.Network != c.network || a.Address != c.addr {
			t.Errorf("%q: got %+v, %v", c.in, a, err)
		}
	}
}

func TestInputQueueChunksOnRuneBoundaries(t *testing.T) {
	q := NewInputQueue(nil, "", "", nil)
	text := strings.Repeat("abé猫", maxWrite/3)
	q.pending = []byte(text)
	q.busy = true
	var got strings.Builder
	for {
		chunk, more := q.take()
		if !more {
			break
		}
		if len(chunk) > maxWrite || !utf8.ValidString(chunk) {
			t.Fatalf("chunk of %d bytes, valid=%t", len(chunk), utf8.ValidString(chunk))
		}
		got.WriteString(chunk)
	}
	if got.String() != text || q.busy {
		t.Fatalf("reassembled %d of %d bytes, busy=%t", got.Len(), len(text), q.busy)
	}
}
