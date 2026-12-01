package ui

import (
	"fmt"
	"image/color"
	"reflect"
	"strings"
	"time"
	"unicode"

	"charm.land/glamour/v2"
	gansi "charm.land/glamour/v2/ansi"
	"charm.land/glamour/v2/styles"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"agentdesk/internal/transcript"
)

const maxToolLines = 4

// colorString turns a palette color into Glamour's color syntax: "#rrggbb"
// for Claude palettes, or the ANSI index for the terminal palette.
func colorString(c color.Color, ansiFallback string) *string {
	if rgba, ok := c.(color.RGBA); ok {
		s := fmt.Sprintf("#%02x%02x%02x", rgba.R, rgba.G, rgba.B)
		return &s
	}
	return &ansiFallback
}

// paletteStyle is Glamour's style with every color and background removed,
// then Claude Code's markdown colors put back: inline code and links in the
// path color, headings bold white (no "#" marks), code blocks unfilled with
// a faint rule down the left.
func paletteStyle(t Theme) gansi.StyleConfig {
	cfg := styles.DarkStyleConfig
	if !t.Dark {
		cfg = styles.LightStyleConfig
	}
	stripColors(reflect.ValueOf(&cfg).Elem())
	cfg.CodeBlock.Chroma, cfg.CodeBlock.Theme = nil, ""
	zero, one, bold := uint(0), uint(1), true
	rule := "│ "
	cfg.Document.Margin = &zero
	cfg.Document.BlockPrefix, cfg.Document.BlockSuffix = "", ""
	for _, h := range []*gansi.StyleBlock{&cfg.Heading, &cfg.H1, &cfg.H2, &cfg.H3, &cfg.H4, &cfg.H5, &cfg.H6} {
		h.Color, h.Bold, h.Prefix, h.Suffix = colorString(t.P.Text, "15"), &bold, "", ""
	}
	path := colorString(t.P.Path, "4")
	cfg.Link.Color, cfg.LinkText.Color, cfg.Code.Color = path, path, path
	cfg.CodeBlock.Color, cfg.CodeBlock.Margin = colorString(t.P.Inactive, "8"), &zero
	cfg.CodeBlock.Indent, cfg.CodeBlock.IndentToken = &one, &rule
	cfg.BlockQuote.Color = colorString(t.P.Inactive, "8")
	cfg.HorizontalRule.Color = colorString(t.P.Rule, "8")
	return cfg
}

// stripColors clears every Color and BackgroundColor field, at any depth.
func stripColors(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			stripColors(v.Elem())
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			f := v.Field(i)
			name := v.Type().Field(i).Name
			if (name == "Color" || name == "BackgroundColor") && f.Kind() == reflect.Pointer && f.CanSet() {
				f.Set(reflect.Zero(f.Type()))
				continue
			}
			if f.CanSet() {
				stripColors(f)
			}
		}
	}
}

// Renderer turns messages into styled text, caching markdown by width.
type Renderer struct {
	theme Theme
	glam  map[int]*glamour.TermRenderer
	cache map[string]string
}

func NewRenderer(t Theme) *Renderer {
	return &Renderer{theme: t, glam: map[int]*glamour.TermRenderer{}, cache: map[string]string{}}
}

func (r *Renderer) markdown(text string, w int) string {
	key := fmt.Sprintf("%d|%s", w, text)
	if s, ok := r.cache[key]; ok {
		return s
	}
	g := r.glam[w]
	if g == nil {
		var err error
		g, err = glamour.NewTermRenderer(glamour.WithStyles(paletteStyle(r.theme)), glamour.WithWordWrap(w))
		if err != nil {
			return text // plain text beats nothing
		}
		r.glam[w] = g
	}
	out, err := g.Render(text)
	if err != nil {
		out = text
	}
	out = strings.Trim(out, "\n")
	r.cache[key] = out
	return out
}

// wrapLines wraps plain text to width w.
func wrapLines(text string, w int) []string {
	var out []string
	for _, l := range strings.Split(lipgloss.NewStyle().Width(max(1, w)).Render(printable(text)), "\n") {
		out = append(out, strings.TrimRight(l, " "))
	}
	return out
}

// user is Claude Code's user row: "❯ " and the text on a fill the full
// width of the column.
func (r *Renderer) user(m transcript.Message, w int) string {
	t := r.theme
	on := t.on(t.P.UserFill)
	text := m.Text
	if m.Images > 0 {
		text += fmt.Sprintf("\n[%d image(s)]", m.Images)
	}
	textColor := t.P.Text
	if m.Pending {
		textColor = t.P.Inactive
	}
	var rows []string
	if m.From != "" {
		rows = append(rows, t.fg(t.P.Inactive).Render("from "+printable(m.From)))
	}
	for i, l := range wrapLines(text, w-2) {
		lead := "  "
		if i == 0 {
			lead = "❯ "
		}
		rows = append(rows, fill(t.P.UserFill, w, on.Foreground(t.P.Inactive).Render(lead), on.Foreground(textColor).Render(l)))
	}
	return strings.Join(rows, "\n")
}

// assistant is the agent's text after a white "⏺", indented under it.
func (r *Renderer) assistant(m transcript.Message, w int) string {
	lines := strings.Split(r.markdown(printable(m.Text), w-2), "\n")
	for i := range lines {
		lead := "  "
		if i == 0 {
			lead = r.theme.fg(r.theme.P.Text).Render("⏺") + " "
		}
		lines[i] = lead + lines[i]
	}
	return strings.Join(lines, "\n")
}

// toolLine is Claude Code's tool call: "⏺ Name(args)" with the bullet in
// the success color.
func (r *Renderer) toolLine(tool transcript.Tool, w int) string {
	t := r.theme
	line := t.fg(t.P.Success).Render("⏺") + " " + t.fg(t.P.Text).Bold(true).Render(printable(tool.Name))
	if tool.Summary != "" {
		line += t.fg(t.P.Text).Render("(" + printable(tool.Summary) + ")")
	}
	return ansi.Truncate(line, w, "…")
}

// diffLine is one line of a diff, on Claude Code's added or removed fill.
func (r *Renderer) diffLine(d transcript.DiffLine, w int) string {
	t := r.theme
	lead, text := t.fg(t.P.Inactive).Render("  ⎿  "), printable(d.Text)
	if d.Op == ' ' {
		return lead + t.fg(t.P.Inactive).Render(text)
	}
	bg, mark := t.P.DiffAddBG, t.P.DiffAddMark
	if d.Op == '-' {
		bg, mark = t.P.DiffDelBG, t.P.DiffDelMark
	}
	if bg == nil { // terminal palette: color the text instead
		c := t.P.Success
		if d.Op == '-' {
			c = t.P.Error
		}
		return lead + t.fg(c).Render(truncate(string(d.Op)+" "+text, w-6))
	}
	on := t.on(bg)
	return lead + fill(bg, w-5, on.Foreground(mark).Render(string(d.Op)+" "), on.Foreground(t.P.DiffText).Render(text))
}

// tools shows a run of tool calls one per line, like Claude Code; with
// details on, each call's diff follows it.
func (r *Renderer) tools(m transcript.Message, w int, expanded bool) string {
	t := r.theme
	var lines []string
	for i, tool := range m.Tools {
		if !expanded && i == maxToolLines {
			lines = append(lines, t.fg(t.P.Inactive).Render(fmt.Sprintf("  ⎿  +%d more tool calls (ctrl+t shows them)", len(m.Tools)-maxToolLines)))
			break
		}
		lines = append(lines, r.toolLine(tool, w))
		if expanded {
			for _, d := range tool.Diff {
				lines = append(lines, r.diffLine(d, w))
			}
		}
	}
	return strings.Join(lines, "\n")
}

// question is a question the agent asked, shown in the conversation the way
// the live prompt card is: the question in bold, then each option after a
// dim number badge.
func (r *Renderer) question(m transcript.Message, w int, who string) string {
	t := r.theme
	var lines []string
	for _, q := range m.Questions {
		for _, l := range wrapLines(q.Question, w) {
			lines = append(lines, t.fg(t.P.Text).Bold(true).Render(l))
		}
		for i, o := range q.Options {
			lines = append(lines, "  "+t.fg(t.P.Inactive).Render(fmt.Sprintf(" %d ", i+1))+" "+t.fg(t.P.Text).Render(truncate(o, w-optionIndent)))
		}
	}
	if len(lines) == 0 {
		lines = append(lines, t.fg(t.P.Inactive).Render(who+" asked a question"))
	}
	return strings.Join(lines, "\n")
}

func (r *Renderer) divider(meta transcript.Meta, first string, w int) string {
	label := printable(strings.TrimSpace(meta.Model + "  " + meta.Effort))
	if label == "" {
		return ""
	}
	if t := parseTime(first); !t.IsZero() {
		label = t.Local().Format("15:04") + "   " + label
	}
	side := max(2, (w-lipgloss.Width(label)-2)/2)
	t := r.theme
	return t.fg(t.P.Rule).Render(strings.Repeat("─", side)) + " " + t.fg(t.P.Inactive).Render(label) + " " + t.fg(t.P.Rule).Render(strings.Repeat("─", side))
}

// Conversation renders every message of a pane at width w.
func (r *Renderer) Conversation(p *Pane, w int, expanded bool) string {
	who := "Claude"
	if p.agentKind == "grok" {
		who = "Grok"
	} else if p.agentKind == "agy" {
		who = "Antigravity"
	}
	var blocks []string
	first := ""
	if len(p.messages) > 0 {
		first = p.messages[0].TS
	}
	if d := r.divider(p.meta, first, w); d != "" {
		blocks = append(blocks, d)
	}
	if p.truncated {
		blocks = append(blocks, r.theme.fg(r.theme.Faint).Render("Earlier messages are not shown."))
	}
	for _, m := range append(append([]transcript.Message(nil), p.messages...), p.pending...) {
		switch m.Kind {
		case transcript.KindUser:
			blocks = append(blocks, r.user(m, w))
		case transcript.KindAssistant:
			blocks = append(blocks, r.assistant(m, w))
		case transcript.KindTool:
			blocks = append(blocks, r.tools(m, w, expanded))
		case transcript.KindQuestion:
			blocks = append(blocks, r.question(m, w, who))
		}
	}
	return strings.Join(blocks, "\n\n")
}

// printable drops the control characters that start terminal sequences
// from text that agents, files or screens supplied, keeping newlines and
// tabs. Bubble Tea passes device control and application strings through
// to the terminal, and a terminal answers some of them as typed input.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, s)
}

func truncate(s string, w int) string {
	if w <= 1 {
		return ""
	}
	s = printable(strings.ReplaceAll(s, "\n", " "))
	if lipgloss.Width(s) <= w {
		return s
	}
	r := []rune(s)
	for len(r) > 0 && lipgloss.Width(string(r))+1 > w {
		r = r[:len(r)-1]
	}
	return string(r) + "…"
}

func ago(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}
