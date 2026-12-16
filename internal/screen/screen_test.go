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

func TestParseAgyFooter(t *testing.T) {
	const sep = " \u00b7 "
	cases := []struct {
		name   string
		screen string
		want   AgyFooter
	}{
		{
			name:   "auto with Claude Opus 5.5 and medium",
			screen: "? for shortcuts        auto" + sep + "Claude Opus 5.5" + sep + "medium",
			want:   AgyFooter{Mode: "auto", Model: "claude-opus-5-5", Effort: "medium"},
		},
		{
			name:   "plan with Gemini 4 Neon and xhigh",
			screen: "? for shortcuts        plan" + sep + "Gemini 4 Neon" + sep + "xhigh",
			want:   AgyFooter{Mode: "plan", Model: "gemini-4-neon", Effort: "xhigh"},
		},
		{
			name:   "accept-edits with Gemini 4 Carbon and high",
			screen: "? for shortcuts        accept-edits" + sep + "Gemini 4 Carbon" + sep + "high",
			want:   AgyFooter{Mode: "acceptEdits", Model: "gemini-4-carbon", Effort: "high"},
		},
		{
			name:   "manual with Gemini 4 Neon and xhigh",
			screen: "? for shortcuts        Gemini 4 Neon" + sep + "xhigh",
			want:   AgyFooter{Mode: "manual", Model: "gemini-4-neon", Effort: "xhigh"},
		},
		{
			name:   "manual with Orchestrator (Neon) and empty effort",
			screen: "? for shortcuts        Orchestrator (Neon)" + sep + "project",
			want:   AgyFooter{Mode: "manual", Model: "gemini-pro-orchestrator-neon", Effort: ""},
		},
		{
			name:   "auto with Orchestrator (Neon) and no effort segment",
			screen: "esc to cancel          auto" + sep + "Orchestrator (Neon)",
			want:   AgyFooter{Mode: "auto", Model: "gemini-pro-orchestrator-neon", Effort: ""},
		},
		{
			name:   "narrow terminal auto without left hint",
			screen: "auto" + sep + "Claude Opus 5.5" + sep + "medium",
			want:   AgyFooter{Mode: "auto", Model: "claude-opus-5-5", Effort: "medium"},
		},
		{
			name:   "narrow terminal manual without left hint",
			screen: "Gemini 4 Neon" + sep + "xhigh",
			want:   AgyFooter{Mode: "manual", Model: "gemini-4-neon", Effort: "xhigh"},
		},
		{
			name:   "trailing effort suffix in model label",
			screen: "auto" + sep + "Gemini 4 Hydrogen (Max)",
			want:   AgyFooter{Mode: "auto", Model: "gemini-4-hydrogen", Effort: "max"},
		},
		{
			name:   "orchestrator carbon and argon variants",
			screen: "plan" + sep + "Orchestrator (Argon)",
			want:   AgyFooter{Mode: "plan", Model: "gemini-pro-orchestrator-argon", Effort: ""},
		},
		{
			name:   "plain output",
			screen: "just some output\nnothing here",
			want:   AgyFooter{},
		},
	}
	for _, c := range cases {
		if got := ParseAgyFooter(c.screen); got != c.want {
			t.Errorf("%s: ParseAgyFooter = %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestParseTrustPrompt(t *testing.T) {
	claude21348 := strings.Join([]string{
		"────────────────────────────────────────",
		" Accessing workspace:",
		"",
		" /home/user/project",
		"",
		" Quick safety check: Is this a project you created or one you trust?",
		"",
		" ❯ No, exit",
		"   Yes, I trust this folder",
		"",
		" enter to confirm",
	}, "\n")
	tp := ParseTrustPrompt(claude21348)
	if tp == nil {
		t.Fatal("expected trust prompt to match Claude 2.1.348 screen")
	}
	if tp.Folder != "/home/user/project" || tp.TrustIdx != 1 || tp.SelectedIdx != 0 {
		t.Fatalf("unexpected trust prompt parse: %+v", tp)
	}
	if want := []string{"\x1b[B", "\r"}; !reflect.DeepEqual(tp.ConfirmKeys(), want) {
		t.Fatalf("ConfirmKeys = %q, want %q", tp.ConfirmKeys(), want)
	}

	alreadySelected := strings.Join([]string{
		"Do you trust the files in this folder?",
		" ❯ 1. Yes, I trust this folder",
		"   2. No, exit",
	}, "\n")
	tp2 := ParseTrustPrompt(alreadySelected)
	if tp2 == nil || tp2.TrustIdx != 0 || tp2.SelectedIdx != 0 {
		t.Fatalf("unexpected numbered trust prompt parse: %+v", tp2)
	}
	if want := []string{"\r"}; !reflect.DeepEqual(tp2.ConfirmKeys(), want) {
		t.Fatalf("ConfirmKeys = %q, want %q", tp2.ConfirmKeys(), want)
	}

	proseOnly := "You can click Yes, I trust this folder or No, exit in the terminal."
	if got := ParseTrustPrompt(proseOnly); got != nil {
		t.Fatalf("prose should not parse as trust prompt, got %+v", got)
	}
}
