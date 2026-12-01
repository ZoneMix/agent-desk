package ui

import (
	"slices"
	"testing"
)

// The effort menu offers what the chat's model takes: Grok 4.5 has no
// xhigh, other Grok models do, and Claude models go up to max.
func TestEffortMenuFollowsTheModel(t *testing.T) {
	values := func(m *Menu) []string {
		var out []string
		for _, it := range m.Items {
			out = append(out, it.Value)
		}
		return out
	}
	cases := []struct {
		agent, model string
		want         []string
	}{
		{"grok", "grok-4.5", []string{"low", "medium", "high"}},
		{"grok", "grok-4.7", []string{"low", "medium", "high", "xhigh"}},
		{"grok", "", []string{"low", "medium", "high", "xhigh"}},
		{"claude", "claude-opus-5-5", []string{"low", "medium", "high", "xhigh", "max"}},
		{"claude", "", []string{"low", "medium", "high", "xhigh", "max"}},
	}
	for _, c := range cases {
		if got := values(effortMenu(c.agent, c.model)); !slices.Equal(got, c.want) {
			t.Errorf("%s on %q: %v, want %v", c.agent, c.model, got, c.want)
		}
	}
}
