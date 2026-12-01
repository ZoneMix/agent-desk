package ui

import (
	"encoding/json"
	"image/color"
	"os"
	"path/filepath"
	"strings"

	"charm.land/lipgloss/v2"
)

// Palette holds Claude Code's theme colors, so Agent Desk looks like the
// Claude Code the user already runs. Values come from capturing a live
// Claude Code pane (text, inactive, path, rule, user fill, warning) and from
// Claude Code's theme definitions.
type Palette struct {
	Text, Inactive, Rule, Path, UserFill           color.Color
	Claude, Shimmer, Permission, Plan, AcceptEdits color.Color
	Error, Warning, Success                        color.Color
	DiffAddBG, DiffDelBG                           color.Color
	DiffAddMark, DiffDelMark, DiffText             color.Color
}

func rgb(r, g, b uint8) color.Color { return color.RGBA{R: r, G: g, B: b, A: 0xff} }

// darkDaltonized is Claude Code's "dark-daltonized" theme (colour-blind
// friendly: blue for success and added lines).
var darkDaltonized = Palette{
	Text: rgb(255, 255, 255), Inactive: rgb(153, 153, 153), Rule: rgb(136, 136, 136),
	Path: rgb(153, 204, 255), UserFill: rgb(55, 55, 55),
	Claude: rgb(255, 153, 51), Shimmer: rgb(255, 183, 101), Permission: rgb(153, 204, 255), Plan: rgb(102, 153, 153),
	AcceptEdits: rgb(175, 135, 255), Error: rgb(255, 102, 102), Warning: rgb(255, 204, 0), Success: rgb(51, 153, 255),
	// Diff colors as captured from Claude Code's own Edit output in Rex.
	DiffAddBG: rgb(0, 27, 41), DiffDelBG: rgb(61, 1, 0),
	DiffAddMark: rgb(81, 160, 200), DiffDelMark: rgb(220, 90, 90), DiffText: rgb(248, 248, 242),
}

// darkStandard is Claude Code's "dark" theme.
var darkStandard = Palette{
	Text: rgb(255, 255, 255), Inactive: rgb(153, 153, 153), Rule: rgb(136, 136, 136),
	Path: rgb(153, 204, 255), UserFill: rgb(55, 55, 55),
	Claude: rgb(215, 119, 87), Shimmer: rgb(235, 159, 127), Permission: rgb(177, 185, 249), Plan: rgb(72, 150, 140),
	AcceptEdits: rgb(175, 135, 255), Error: rgb(255, 107, 128), Warning: rgb(255, 193, 7), Success: rgb(78, 186, 101),
	DiffAddBG: rgb(34, 92, 43), DiffDelBG: rgb(122, 41, 54),
	DiffAddMark: rgb(56, 166, 96), DiffDelMark: rgb(179, 89, 107), DiffText: rgb(248, 248, 242),
}

// ansiPalette is used with a light Claude Code theme: the terminal palette.
var ansiPalette = Palette{
	Text: lipgloss.NoColor{}, Inactive: lipgloss.Color("8"), Rule: lipgloss.Color("8"),
	Path: lipgloss.Color("4"), Claude: lipgloss.Color("3"), Shimmer: lipgloss.Color("3"), Permission: lipgloss.Color("4"),
	Plan: lipgloss.Color("6"), AcceptEdits: lipgloss.Color("5"),
	Error: lipgloss.Color("1"), Warning: lipgloss.Color("3"), Success: lipgloss.Color("2"),
}

const defaultClaudeTheme = "dark-daltonized"

// claudeTheme reads the theme name from ~/.claude.json once; a missing or
// unreadable file means the default.
func claudeTheme() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return defaultClaudeTheme
	}
	data, err := os.ReadFile(filepath.Join(home, ".claude.json"))
	if err != nil {
		return defaultClaudeTheme
	}
	var cfg struct {
		Theme string `json:"theme"`
	}
	if json.Unmarshal(data, &cfg) != nil || cfg.Theme == "" {
		return defaultClaudeTheme
	}
	return cfg.Theme
}

func paletteFor(name string) (Palette, bool) {
	switch {
	case name == "dark":
		return darkStandard, true
	case strings.HasPrefix(name, "light"):
		return ansiPalette, false
	}
	return darkDaltonized, true
}

// Theme maps Agent Desk's elements onto Claude Code's color roles. Fills
// appear only where Claude Code fills: the user message row and diff lines.
type Theme struct {
	P                                Palette
	Dark, claude                     bool
	Fg, Muted, Faint, Border, Accent color.Color
	Needs, Error                     color.Color
	Surface, Raised                  color.Color // always nil: rows and boxes are unfilled
}

// NewTheme builds the theme from the Claude Code theme in ~/.claude.json.
func NewTheme() Theme {
	p, dark := paletteFor(claudeTheme())
	return Theme{
		P: p, Dark: dark, claude: dark,
		Fg: p.Text, Muted: p.Inactive, Faint: p.Inactive, Border: p.Rule, Accent: p.Claude,
		Needs: p.Permission, Error: p.Error,
	}
}

func (t Theme) fg(c color.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }

// on is a style on background bg, or a plain style when bg is nil.
func (t Theme) on(bg color.Color) lipgloss.Style {
	if bg == nil {
		return lipgloss.NewStyle()
	}
	return lipgloss.NewStyle().Background(bg)
}

// box is a rounded-border box, unfilled.
func (t Theme) box(border, bg color.Color) lipgloss.Style {
	s := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(border).Padding(0, 1)
	if bg != nil {
		s = s.Background(bg)
	}
	return s
}

// chip is a control label in color fg; model, effort and mode names come
// from transcripts.
func (t Theme) chip(text string, fg color.Color) string {
	return lipgloss.NewStyle().Foreground(fg).Render(printable(text))
}

// mark styles a selected label: bold claude orange with a Claude palette,
// reverse video with the terminal palette.
func (t Theme) mark(s lipgloss.Style) lipgloss.Style {
	if t.claude {
		return s.Foreground(t.P.Claude).Bold(true)
	}
	return s.Reverse(true).Bold(true)
}

func (t Theme) stateColor(state string) color.Color {
	switch state {
	case "blocked":
		return t.P.Permission
	case "working":
		return t.P.Claude
	case "done":
		return t.P.Success
	case "waiting":
		return t.P.Plan
	case "error":
		return t.P.Error
	}
	return t.P.Inactive
}

// modeColor is the color Claude Code gives each permission mode.
func (t Theme) modeColor(mode string) color.Color {
	switch mode {
	case "acceptEdits":
		return t.P.AcceptEdits
	case "plan":
		return t.P.Plan
	case "auto":
		return t.P.Warning
	case "bypassPermissions", "dontAsk":
		return t.P.Error
	}
	return t.P.Inactive
}

var stateLabel = map[string]string{
	"blocked": "Needs you", "working": "Working", "waiting": "Waiting on helpers", "done": "Done", "idle": "Idle", "error": "Stopped",
}
