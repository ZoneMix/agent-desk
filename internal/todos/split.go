package todos

import (
	"regexp"
	"strings"
)

// Splitting is a plain text heuristic, so it costs no model calls: a message
// becomes several requests only when it holds a list of two or more items at
// its outermost level, each marked "-", "*", "+", a bullet, "1." or "1)" or
// "a)". Lines under an item (wrapped text, nested lists, code) stay with it.
// The lead-in before the list stays with the whole message; a closing
// paragraph after it becomes one more request when it has at least
// minTailWords words. Lists inside fenced code never split.
const (
	minParts     = 2
	maxParts     = 30
	minTailWords = 4
)

var listMark = regexp.MustCompile(`^(\s*)(?:[-*+\x{2022}]|\d{1,3}[.)]|[a-zA-Z][.)])\s+(.*)$`)

type line struct {
	text   string
	indent int
	item   string // the text after a list mark, when the line starts an item
	isItem bool
	fenced bool // inside (or opening or closing) fenced code
}

func scan(text string) []line {
	var out []line
	inFence := false
	for _, raw := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(raw)
		fence := strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~")
		l := line{text: raw, indent: len(raw) - len(strings.TrimLeft(raw, " \t")), fenced: inFence || fence}
		if fence {
			inFence = !inFence
		}
		if m := listMark.FindStringSubmatch(raw); m != nil && !l.fenced && strings.TrimSpace(m[2]) != "" {
			l.item, l.isItem = m[2], true
		}
		out = append(out, l)
	}
	return out
}

// outerIndent is the smallest indent of a list item, or -1 with none.
func outerIndent(lines []line) int {
	least := -1
	for _, l := range lines {
		if l.isItem && (least < 0 || l.indent < least) {
			least = l.indent
		}
	}
	return least
}

type splitter struct {
	outer int
	parts []string
	cur   []string // the item being read
	tail  []string // a paragraph after the list
	state int
	blank bool
}

const (
	inLead = iota
	inList
	afterList
)

func (s *splitter) flushItem() {
	if len(s.cur) > 0 {
		s.parts = append(s.parts, strings.TrimSpace(strings.Join(s.cur, "\n")))
		s.cur = nil
	}
}

func (s *splitter) flushTail() {
	if t := strings.Join(s.tail, " "); len(strings.Fields(t)) >= minTailWords {
		s.parts = append(s.parts, t)
	}
	s.tail = nil
}

func (s *splitter) feed(l line) {
	empty := strings.TrimSpace(l.text) == ""
	if l.isItem && l.indent == s.outer {
		s.flushItem()
		s.flushTail()
		s.cur, s.state, s.blank = []string{l.item}, inList, false
		return
	}
	switch {
	case s.state == inLead || empty && s.state == afterList:
		// The lead-in stays with the whole message.
	case s.state == afterList:
		s.tail = append(s.tail, strings.TrimSpace(l.text))
	case empty:
		s.blank = true
		s.cur = append(s.cur, "")
	case s.blank && l.indent <= s.outer && !l.fenced && !l.isItem:
		// A paragraph back at the margin after a blank line ends the list.
		s.flushItem()
		s.state, s.tail = afterList, []string{strings.TrimSpace(l.text)}
	default:
		s.cur = append(s.cur, strings.TrimRight(l.text, " \t"))
		s.blank = false
	}
}

// Split returns a message's parts, or nil when it is one request.
func Split(text string) []string {
	lines := scan(text)
	s := &splitter{outer: outerIndent(lines)}
	if s.outer < 0 {
		return nil
	}
	for _, l := range lines {
		s.feed(l)
	}
	s.flushItem()
	s.flushTail()
	if len(s.parts) < minParts || len(s.parts) > maxParts {
		return nil
	}
	return s.parts
}
