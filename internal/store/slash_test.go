package store

import (
	"os"
	"path/filepath"
	"testing"
)

func writeTestFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSlashItemsFindsEverySource(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	plug := filepath.Join(home, "plugin-install")
	writeTestFile(t, filepath.Join(home, ".claude/commands/today.md"), "---\ndescription: Plan the day\n---\nbody")
	writeTestFile(t, filepath.Join(home, ".claude/commands/git/push.md"), "# Push the branch\n")
	writeTestFile(t, filepath.Join(home, ".claude/skills/diagrams/SKILL.md"), "---\nname: diagrams\ndescription: Draw diagrams\n---\n")
	writeTestFile(t, filepath.Join(home, ".claude/skills/synced/acct/deep-research/SKILL.md"), "---\nname: deep-research\ndescription: Research a topic\n---\n")
	writeTestFile(t, filepath.Join(home, ".claude/settings.json"), `{"enabledPlugins":{"demo@market":true,"off@market":false}}`)
	writeTestFile(t, filepath.Join(home, ".claude/plugins/installed_plugins.json"),
		`{"plugins":{"demo@market":[{"installPath":"`+plug+`"}],"off@market":[{"installPath":"`+plug+`-off"}]}}`)
	writeTestFile(t, filepath.Join(plug, "skills/deploy/SKILL.md"), "---\nname: deploy\n---\n")
	writeTestFile(t, filepath.Join(plug, "commands/ship.md"), "Ship it\n")
	writeTestFile(t, filepath.Join(plug+"-off", "commands/hidden.md"), "Never listed\n")

	got := map[string]Slash{}
	for _, s := range SlashItems("claude", "") {
		got[s.Command] = s
	}
	for cmd, desc := range map[string]string{
		"/today": "Plan the day", "/git:push": "Push the branch", "/diagrams": "Draw diagrams",
		"/anthropic-skills:deep-research": "Research a topic", "/demo:deploy": "", "/demo:ship": "Ship it", "/compact": "Summarize the conversation to free up context",
	} {
		s, ok := got[cmd]
		if !ok {
			t.Errorf("missing %s", cmd)
			continue
		}
		if s.Description != desc {
			t.Errorf("%s description %q, want %q", cmd, s.Description, desc)
		}
	}
	if _, ok := got["/off:hidden"]; ok {
		t.Error("a disabled plugin's command was listed")
	}
	for _, s := range SlashItems("grok", "") {
		if s.Command == "/today" {
			t.Error("Grok was offered Claude's commands")
		}
	}
}
