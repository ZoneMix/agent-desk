package server

import (
	"testing"

	"agentdesk/internal/contextuse"
)

func TestBreakdownFitsTheLiveTotal(t *testing.T) {
	o := contextuse.Overhead{Window: 200000, Buffer: 33000, Categories: []contextuse.Item{{Name: "System prompt", Tokens: 4000}, {Name: "Skills", Tokens: 6000}}}
	v := breakdown(o, 50000, 1000000)
	if v.Window != 1000000 || v.Messages != 40000 || v.Free != 917000 || v.Estimated {
		t.Fatalf("live: %+v", v)
	}
	v = breakdown(o, 0, 0)
	if !v.Estimated || v.Used != 10000 || v.Messages != 0 || v.Window != 200000 || v.Free != 157000 {
		t.Fatalf("no status line yet: %+v", v)
	}
	if v = breakdown(o, 5000, 0); v.Messages != 0 {
		t.Fatalf("a total under the fixed part must not go negative: %+v", v)
	}
}
