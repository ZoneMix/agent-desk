package ui

import (
	"strings"

	"charm.land/lipgloss/v2"

	"agentdesk/internal/store"
)

const menuRows = 12

type MenuItem struct {
	Label, Detail, Value string
}

// Menu is a filterable list shown over the panes: the command palette, the
// "/" menu, and the model, effort and mode pickers.
type Menu struct {
	Kind, Title string
	Items       []MenuItem
	Filter      string
	Index       int
}

var claudeModels = [][2]string{
	{"claude-opus-5-5", "Opus 5.5"}, {"claude-sonnet-5-5", "Sonnet 5.5"}, {"claude-haiku-5-5", "Haiku 5.5"},
	{"claude-fable-5-2", "Fable 5.2"}, {"claude-mythos-5-2", "Mythos 5.2"}, {"default", "Default"},
}

var grokModels = [][2]string{
	{"grok-4.7", "Grok 4.7"}, {"grok-4.7-build-fast", "Grok 4.7 Fast"}, {"grok-4.6", "Grok 4.6"}, {"grok-4.5", "Grok 4.5"},
}

var agyModels = [][2]string{
	{"gemini-4-neon", "Gemini 4 Neon"}, {"gemini-4-carbon", "Gemini 4 Carbon"},
	{"gemini-4-hydrogen", "Gemini 4 Hydrogen"}, {"gemini-pro-orchestrator-neon", "Orchestrator (Neon)"},
	{"gemini-pro-orchestrator", "Orchestrator (Carbon)"}, {"claude-opus-5-5", "Claude Opus 5.5"},
	{"claude-sonnet-5-5", "Claude Sonnet 5.5"}, {"gemini-4-argon", "Gemini 4 Argon"},
	{"gemini-3.8-flash", "Gemini 3.8 Flash"}, {"gpt-oss-120b", "GPT-OSS 120B"},
}

var claudeModes = [][3]string{
	{"manual", "Manual", "Ask before each action"}, {"acceptEdits", "Accept edits", "Edit files without asking"},
	{"plan", "Plan", "Read and plan only"}, {"auto", "Auto", "Approve safe actions automatically"},
}

func modelName(id string) string {
	for _, list := range [][][2]string{claudeModels, grokModels, agyModels} {
		for _, m := range list {
			if m[0] == id {
				return m[1]
			}
		}
	}
	return strings.TrimPrefix(id, "claude-")
}

func modeName(id string) string {
	if id == "default" {
		return "Manual" // transcripts name manual mode "default"
	}
	for _, m := range claudeModes {
		if m[0] == id {
			return m[1]
		}
	}
	return id
}

func modelMenu(agent string) *Menu {
	list := claudeModels
	switch agent {
	case "grok":
		list = grokModels
	case "agy":
		list = agyModels
	}
	m := &Menu{Kind: "model", Title: "Model"}
	for _, x := range list {
		m.Items = append(m.Items, MenuItem{x[1], x[0], x[0]})
	}
	return m
}

// Efforts per harness, and the models whose own list differs (the same
// lists as the web UI's choices.js).
var (
	claudeEfforts = []string{"low", "medium", "high", "xhigh", "max"}
	grokEfforts   = []string{"low", "medium", "high", "xhigh"}
	agyEfforts    = []string{"low", "medium", "high", "xhigh"}
	modelEfforts  = map[string][]string{
		"grok-4.5":                     {"low", "medium", "high"},
		"gemini-4-carbon":              {"low", "medium", "high"},
		"gemini-4-argon":               {"low", "medium", "high"},
		"gemini-3.8-flash":             {"low", "medium", "high"},
		"gemini-pro-orchestrator-neon": {},
		"gemini-pro-orchestrator":      {},
		"gpt-oss-120b":                 {},
	}
)

// effortsFor is what the effort menu offers for an agent on model.
func effortsFor(agent, model string) []string {
	if agent == "agy" && (model == "claude-opus-5-5" || model == "claude-sonnet-5-5") {
		return []string{"low", "medium", "high"}
	}
	if own, ok := modelEfforts[model]; ok {
		return own
	}
	switch agent {
	case "grok":
		return grokEfforts
	case "agy":
		return agyEfforts
	}
	return claudeEfforts
}

func effortMenu(agent, model string) *Menu {
	m := &Menu{Kind: "effort", Title: "Effort"}
	for _, l := range effortsFor(agent, model) {
		m.Items = append(m.Items, MenuItem{l, "", l})
	}
	return m
}

func modeMenu(agent string) *Menu {
	m := &Menu{Kind: "mode", Title: "Permission mode"}
	if agent == "grok" {
		m.Items = []MenuItem{{"Plan mode on or off", "/plan", "plan-toggle"}}
		return m
	}
	for _, x := range claudeModes {
		m.Items = append(m.Items, MenuItem{x[1], x[2], x[0]})
	}
	return m
}

func slashMenu(items []store.Slash) *Menu {
	m := &Menu{Kind: "slash", Title: "Skills and commands", Items: []MenuItem{
		{"Model…", "Choose the model", "picker:model"},
		{"Effort…", "Choose the effort level", "picker:effort"},
		{"Permission mode…", "Manual, accept edits, plan, auto", "picker:mode"},
	}}
	for _, s := range items {
		m.Items = append(m.Items, MenuItem{s.Command, s.Description, "insert:" + s.Command})
	}
	return m
}

func (m *Menu) visible() []MenuItem {
	f := strings.ToLower(m.Filter)
	if f == "" {
		return m.Items
	}
	var out []MenuItem
	for _, it := range m.Items {
		if strings.Contains(strings.ToLower(it.Label+" "+it.Detail), f) {
			out = append(out, it)
		}
	}
	return out
}

func (m *Menu) move(d int) {
	if n := len(m.visible()); n > 0 {
		m.Index = (m.Index + d + n) % n
	}
}

func (m *Menu) picked() *MenuItem {
	v := m.visible()
	if m.Index < len(v) {
		return &v[m.Index]
	}
	return nil
}

func (m *Menu) view(t Theme, w int) string {
	items := m.visible()
	start := max(0, min(m.Index-menuRows+1, len(items)-menuRows))
	end := min(len(items), start+menuRows)
	inner := w - 4
	on := t.on(t.Raised)
	filter := on.Foreground(t.Faint).Render("Type to filter")
	if m.Filter != "" {
		filter = on.Foreground(t.Fg).Render(m.Filter)
	}
	lines := []string{
		fill(t.Raised, inner, on.Bold(true).Foreground(t.Fg).Render(m.Title)),
		fill(t.Raised, inner, on.Foreground(t.Faint).Render("/ "), filter),
		fill(t.Raised, inner),
	}
	for i := start; i < end; i++ {
		it := items[i]
		label := truncate(it.Label, inner-4)
		pointer := on.Render("  ")
		name := on.Foreground(t.Fg).Render(label)
		if i == m.Index {
			pointer = on.Foreground(t.Accent).Render("▌ ")
			name = t.mark(on.Foreground(t.Fg)).Render(label)
		}
		parts := []string{pointer, name}
		if rest := inner - lipgloss.Width(label) - 6; rest > 4 && it.Detail != "" {
			parts = append(parts, on.Foreground(t.Faint).Render("  "+truncate(it.Detail, rest)))
		}
		lines = append(lines, fill(t.Raised, inner, parts...))
	}
	if len(items) == 0 {
		lines = append(lines, fill(t.Raised, inner, on.Foreground(t.Faint).Render("  Nothing matches.")))
	}
	return t.box(t.Border, t.Raised).Render(strings.Join(lines, "\n"))
}
