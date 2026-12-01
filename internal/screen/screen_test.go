package screen

import (
	"reflect"
	"strings"
	"testing"
)

func TestParsePrompt(t *testing.T) {
	cases := []struct {
		name  string
		lines []string
		want  *Prompt
	}{
		{
			name: "permission prompt with a wrapped option",
			lines: []string{
				"⏺ Bash(go test ./...)",
				" Do you want to proceed?",
				" ❯ 1. Yes",
				"   2. Yes, and don't ask again for go test commands in",
				"      /home/user/project",
				"   3. No",
				"",
			},
			want: &Prompt{Question: "Do you want to proceed?", Options: []Option{
				{N: 1, Label: "Yes", Selected: true},
				{N: 2, Label: "Yes, and don't ask again for go test commands in /home/user/project"},
				{N: 3, Label: "No"},
			}},
		},
		{
			name:  "question above a rule",
			lines: []string{" Which database?", " ────────", " 1. Postgres", " › 2. SQLite"},
			want: &Prompt{Question: "Which database?", Options: []Option{
				{N: 1, Label: "Postgres"},
				{N: 2, Label: "SQLite", Selected: true},
			}},
		},
		{
			name:  "numbered list in a reply has no marker",
			lines: []string{"Next steps:", "1. Write the parser", "2. Add tests"},
		},
		{
			name:  "one option is not a prompt",
			lines: []string{" Continue?", " ❯ 1. Yes"},
		},
	}
	for _, c := range cases {
		if got := ParsePrompt(strings.Join(c.lines, "\n")); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestFooterMode(t *testing.T) {
	const sep = " \u00b7 "
	cases := []struct {
		name, screen, want string
	}{
		{"claude auto", "footer\nAuto mode on", "auto"},
		{"claude accept edits", "Accept edits on (shift+tab to cycle)", "acceptEdits"},
		{"agy auto", "? for shortcuts        auto" + sep + "Gemini 4 Neon" + sep + "xhigh", "auto"},
		{"agy plan", "? for shortcuts        plan" + sep + "Gemini 4 Neon" + sep + "xhigh", "plan"},
		{"agy accept-edits", "? for shortcuts        accept-edits" + sep + "Gemini 4 Neon" + sep + "xhigh", "acceptEdits"},
		{"agy default/manual", "? for shortcuts        Gemini 4 Neon" + sep + "xhigh", "manual"},
		{"agy working auto", "esc to cancel          auto" + sep + "Gemini 4 Neon" + sep + "high", "auto"},
		{"agy orchestrator manual", "? for shortcuts        Orchestrator (Neon)" + sep + "project", "manual"},
		{"plain text", "just some output\nnothing here", ""},
	}
	for _, c := range cases {
		if got := FooterMode(c.screen); got != c.want {
			t.Errorf("%s: FooterMode = %q, want %q", c.name, got, c.want)
		}
	}
}
