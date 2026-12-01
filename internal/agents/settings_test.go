package agents

import (
	"reflect"
	"testing"
)

func TestWithSessionSettings(t *testing.T) {
	cases := []struct{ in, want []string }{
		{[]string{"claude", "-n", "x"}, []string{"claude", "--settings", ClaudeSettings, "-n", "x"}},
		{[]string{"claude", "--settings", "{}"}, []string{"claude", "--settings", "{}"}},
		{[]string{"grok", "-m", "y"}, []string{"grok", "-m", "y"}},
		{nil, nil},
	}
	for _, c := range cases {
		if got := withSessionSettings(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("withSessionSettings(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
