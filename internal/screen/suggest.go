package screen

import (
	"html"
	"regexp"
	"strings"
)

// Claude Code shows a suggested next prompt as dim text after an empty "❯ "
// prompt. In Rex's HTML capture the glyph is followed by a run styled
// "opacity: 0.5". Typed text is not dim, so it never reads as a suggestion.
var (
	promptGlyph  = "&#10095;&#160;"
	dimRun       = regexp.MustCompile(`^<div style="display: inline;opacity: 0\.5;">([^<]*)</div>`)
	placeholder  = regexp.MustCompile(`^Try "`)
	tags         = regexp.MustCompile(`<[^>]*>`)
	maxSuggested = 300
)

// ParseSuggestion returns the suggestion in the last prompt line of an HTML
// capture, or "" when there is none (or only the generic placeholder).
func ParseSuggestion(capture string) string {
	i := strings.LastIndex(capture, promptGlyph)
	if i < 0 {
		return ""
	}
	rest := capture[i+len(promptGlyph):]
	var parts []string
	for {
		m := dimRun.FindStringSubmatch(rest)
		if m == nil {
			break
		}
		parts = append(parts, m[1])
		rest = rest[len(m[0]):]
	}
	text := strings.TrimSpace(html.UnescapeString(strings.Join(parts, "")))
	text = strings.ReplaceAll(text, "\u00a0", " ")
	// Visible text after the dim run, on the same line, means typed text is mixed in.
	line := rest
	if j := strings.IndexByte(rest, '\n'); j >= 0 {
		line = rest[:j]
	}
	after := strings.TrimSpace(strings.ReplaceAll(html.UnescapeString(tags.ReplaceAllString(line, "")), "\u00a0", " "))
	if text == "" || placeholder.MatchString(text) || after != "" {
		return ""
	}
	if r := []rune(text); len(r) > maxSuggested {
		text = string(r[:maxSuggested])
	}
	return text
}
