package transcript

import (
	"io"
	"os"
	"regexp"
	"strings"
	"sync"

	"agentdesk/internal/cache"
)

const (
	titleHeadBytes = 512 << 10 // the first prompt is near the start of the file
	titleChars     = 52
)

var (
	sentenceEnd = regexp.MustCompile(`[.!?](\s|$)`)
	markdown    = regexp.MustCompile("[`*_#>]+")
	listMark    = regexp.MustCompile(`^\s*([-+]|\d+[.)])\s+`)
)

// FirstPrompts remembers each transcript's first real prompt. It reads the
// head of the file, unlike Read, which keeps only the recent tail; so a
// title made from it does not change as the conversation grows.
type FirstPrompts struct {
	mu    sync.Mutex
	found *cache.Bounded[string]
}

func NewFirstPrompts() *FirstPrompts { return &FirstPrompts{found: cache.New[string](titleFiles)} }

func (f *FirstPrompts) Get(path, agent string) string {
	if path == "" {
		return ""
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if p, ok := f.found.Get(path); ok {
		return p
	}
	fh, err := os.Open(path)
	if err != nil {
		return "" // not written yet; try again next time
	}
	defer fh.Close()
	buf, err := io.ReadAll(io.LimitReader(fh, titleHeadBytes))
	if err != nil {
		return ""
	}
	lines := strings.Split(string(buf), "\n")
	if len(buf) == titleHeadBytes {
		lines = lines[:len(lines)-1] // the last line may be cut off
	}
	t := parseLines(lines, agent, Transcript{})
	for _, m := range t.Messages {
		if realPrompt(m) {
			f.found.Put(path, m.Text)
			return m.Text
		}
	}
	return "" // no prompt yet; found stays empty so a later call looks again
}

// ShortTitle turns a prompt into a short name: its first line or sentence,
// without markdown, cut at a word boundary.
func ShortTitle(prompt string) string {
	text := strings.TrimSpace(prompt)
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		text = text[:i]
	}
	text = listMark.ReplaceAllString(text, "")
	if loc := sentenceEnd.FindStringIndex(text); loc != nil && loc[0] >= 12 {
		text = text[:loc[0]]
	}
	text = strings.TrimSpace(spaces.ReplaceAllString(markdown.ReplaceAllString(text, ""), " "))
	text = strings.TrimRight(text, ":;,")
	r := []rune(text)
	if len(r) <= titleChars {
		return text
	}
	cut := string(r[:titleChars])
	if i := strings.LastIndexByte(cut, ' '); i > titleChars/2 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,;:-") + "…"
}
