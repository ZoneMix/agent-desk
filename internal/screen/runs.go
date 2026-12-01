package screen

import (
	"html"
	"regexp"
	"strings"
)

// Run is a stretch of screen text in one style, for drawing a terminal in
// the GUI without trusting HTML from the terminal.
type Run struct {
	Text   string `json:"t"`
	FG     string `json:"fg,omitempty"`
	BG     string `json:"bg,omitempty"`
	Bold   bool   `json:"b,omitempty"`
	Italic bool   `json:"i,omitempty"`
	Under  bool   `json:"u,omitempty"`
	Dim    bool   `json:"d,omitempty"`
}

var cssColor = regexp.MustCompile(`^rgb\(\d{1,3}, \d{1,3}, \d{1,3}\)$`)

func styleOf(css string, base Run, p Palette) Run {
	r := base
	r.Text = ""
	for _, decl := range strings.Split(css, ";") {
		k, v, ok := strings.Cut(decl, ":")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		switch {
		case k == "color" && p.resolve(v) != "":
			r.FG = p.resolve(v)
		case k == "background-color" && p.resolve(v) != "":
			r.BG = p.resolve(v)
		case k == "font-weight" && v == "bold":
			r.Bold = true
		case k == "font-style" && v == "italic":
			r.Italic = true
		case strings.HasPrefix(k, "text-decoration") && strings.Contains(v, "underline"):
			r.Under = true
		case k == "opacity":
			r.Dim = true
		}
	}
	return r
}

// HTMLRuns turns Rex's HTML capture of a terminal into lines of styled runs.
// Only the inline-style divs Rex writes are understood; links become text.
func HTMLRuns(capture string, p Palette) [][]Run {
	start := strings.Index(capture, ">")
	if start < 0 {
		return nil
	}
	rest := capture[start+1:]
	lines := [][]Run{{}}
	stack := []Run{{}}
	add := func(text string) {
		parts := strings.Split(html.UnescapeString(text), "\n")
		for i, p := range parts {
			if i > 0 {
				lines = append(lines, []Run{})
			}
			if p != "" {
				r := stack[len(stack)-1]
				r.Text = strings.ReplaceAll(p, "\u00a0", " ")
				lines[len(lines)-1] = append(lines[len(lines)-1], r)
			}
		}
	}
	for rest != "" {
		i := strings.IndexByte(rest, '<')
		if i < 0 {
			add(rest)
			break
		}
		add(rest[:i])
		rest = rest[i:]
		end := strings.IndexByte(rest, '>')
		if end < 0 {
			break
		}
		tag := rest[:end+1]
		rest = rest[end+1:]
		switch {
		case strings.HasPrefix(tag, `<div style="`):
			css := strings.TrimSuffix(strings.TrimPrefix(tag, `<div style="`), `">`)
			if strings.Contains(css, "display: inline") {
				stack = append(stack, styleOf(css, stack[len(stack)-1], p))
			} else {
				stack = stack[:1] // a new scrollback container block
			}
		case tag == "</div>":
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
		}
		// <a href> and </a> carry no style: their text is kept as plain text.
	}
	return lines
}
