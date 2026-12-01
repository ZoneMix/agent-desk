// Package keyword keeps Claude Code's trigger words out of the prompts
// Agent Desk writes. Claude Code starts a dynamic workflow for a turn whose
// prompt holds the bare word ultracode, also inside pasted text; the word in
// backticks reads as text. Agent Desk's own prompts (the instructions it
// appends, the doctor's brief) go through Quote, so a project name, brief or
// error message that holds the word never starts one.
package keyword

import (
	"regexp"
	"strings"
)

var trigger = regexp.MustCompile(`(?i)\bultracode\b`)

// Quote wraps each bare trigger word in s in backticks.
func Quote(s string) string {
	matches := trigger.FindAllStringIndex(s, -1)
	if matches == nil {
		return s
	}
	var b strings.Builder
	last := 0
	for _, m := range matches {
		b.WriteString(s[last:m[0]])
		word := s[m[0]:m[1]]
		if quoted(s, m[0], m[1]) {
			b.WriteString(word)
		} else {
			b.WriteString("`" + word + "`")
		}
		last = m[1]
	}
	b.WriteString(s[last:])
	return b.String()
}

// Bare reports whether s holds a trigger word outside backticks.
func Bare(s string) bool {
	for _, m := range trigger.FindAllStringIndex(s, -1) {
		if !quoted(s, m[0], m[1]) {
			return true
		}
	}
	return false
}

func quoted(s string, start, end int) bool {
	return start > 0 && s[start-1] == '`' && end < len(s) && s[end] == '`'
}
