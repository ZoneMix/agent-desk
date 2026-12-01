package rexstream

import (
	"bytes"
	"strconv"
	"strings"
	"testing"
)

const testNonce = 18446744073709551557 // near the top of uint64, in decimal

func rexAPC(nonce, js string) string { return "\x1b_rex1;" + nonce + ";" + js + "\x1b\\" }

// joined runs a split and returns all output and the messages' types, each
// message tagged with how much output came before it.
func joined(s *splitter, chunks [][]byte) (string, []string) {
	var out bytes.Buffer
	var msgs []string
	for _, c := range chunks {
		for _, p := range s.feed(c) {
			if p.Msg != nil {
				msgs = append(msgs, p.Msg.Type+"@"+strconv.Itoa(out.Len()))
				continue
			}
			out.Write(p.Output)
		}
	}
	return out.String(), msgs
}

func TestSplitterEveryOffset(t *testing.T) {
	ours := rexAPC("18446744073709551557", `{"type":"resize","cols":80,"rows":24}`)
	lookalike := rexAPC("12345", `{"type":"resize","cols":1,"rows":1}`)
	other := "\x1b_Gf=24;AAAA\x1b\\" // a kitty graphics APC: not Rex's
	stream := "hello" + ours + "\x1b[31mred\x1b[0m" + lookalike + other + "\x1b"
	wantOut := "hello" + "\x1b[31mred\x1b[0m" + lookalike + other
	for cut := 0; cut <= len(stream); cut++ {
		s := newSplitter(testNonce)
		out, msgs := joined(s, [][]byte{[]byte(stream[:cut]), []byte(stream[cut:])})
		if out != wantOut {
			t.Fatalf("cut %d: output %q", cut, out)
		}
		if len(msgs) != 1 || msgs[0] != "resize@5" {
			t.Fatalf("cut %d: messages %v", cut, msgs)
		}
		if string(s.buf) != "\x1b" {
			t.Fatalf("cut %d: a trailing ESC should wait for the next feed, held %q", cut, s.buf)
		}
	}
}

func TestSplitterByteAtATime(t *testing.T) {
	stream := "a" + rexAPC("18446744073709551557", `{"type":"theme","background":"#000000"}`) + "b"
	var chunks [][]byte
	for i := range stream {
		chunks = append(chunks, []byte{stream[i]})
	}
	out, msgs := joined(newSplitter(testNonce), chunks)
	if out != "ab" || len(msgs) != 1 || msgs[0] != "theme@1" {
		t.Fatalf("output %q, messages %v", out, msgs)
	}
}

func TestSplitterOversizedPassesThrough(t *testing.T) {
	huge := "\x1b_rex1;18446744073709551557;" + strings.Repeat("x", maxAPC+10)
	out, msgs := joined(newSplitter(testNonce), [][]byte{[]byte(huge)})
	if out != huge || len(msgs) != 0 {
		t.Fatalf("oversized APC: %d bytes out, messages %v", len(out), msgs)
	}
}

func TestResizeMessage(t *testing.T) {
	out := newSplitter(testNonce).feed([]byte(rexAPC("18446744073709551557", `{"type":"resize","cols":132,"rows":41,"cell_width_px":8,"cell_height_px":16,"owner":"client:x"}`)))
	if len(out) != 1 || out[0].Msg == nil {
		t.Fatalf("pieces %+v", out)
	}
	r, err := out[0].Msg.Resize()
	if err != nil || r.Cols != 132 || r.Rows != 41 || r.Owner == nil || *r.Owner != "client:x" {
		t.Fatalf("resize %+v, %v", r, err)
	}
}
