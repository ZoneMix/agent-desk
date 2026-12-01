package todos

import (
	"reflect"
	"testing"
)

func TestSplit(t *testing.T) {
	cases := []struct {
		name, text string
		want       []string
	}{
		{"one sentence", "Fix the login redirect", nil},
		{"one bullet is one request", "Please:\n- fix the login redirect", nil},
		{"dash list with a lead-in", "Two things:\n- fix the login redirect\n- add a retry flag", []string{"fix the login redirect", "add a retry flag"}},
		{"numbered list", "1. rename the flag\n2) update the docs\n3. run the tests", []string{"rename the flag", "update the docs", "run the tests"}},
		{"wrapped lines and nested items stay with their item", "- fix the header\n  it overlaps on phones\n  - also the footer\n- add dark mode", []string{"fix the header\n  it overlaps on phones\n  - also the footer", "add dark mode"}},
		{"a closing paragraph with enough words is one more request", "- fix a\n- fix b\n\nThen run the whole test suite again", []string{"fix a", "fix b", "Then run the whole test suite again"}},
		{"a short sign-off is not", "- fix a\n- fix b\n\nThanks!", []string{"fix a", "fix b"}},
		{"lists inside code never split", "Run this:\n```\n- not a request\n- nor this\n```", nil},
		{"a code block inside an item stays in it", "- run\n  ```\n  - x\n  ```\n- then stop", []string{"run\n  ```\n  - x\n  ```", "then stop"}},
	}
	for _, c := range cases {
		if got := Split(c.text); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
