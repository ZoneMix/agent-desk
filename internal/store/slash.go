package store

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Slash is one command or skill the message box can complete after "/".
type Slash struct {
	Command, Description, Kind string
}

// Built-in commands of each agent's own CLI.
var claudeCommands = [][2]string{
	{"add-dir", "Add a working folder"}, {"agents", "Manage subagents"}, {"clear", "Start a fresh conversation"},
	{"compact", "Summarize the conversation to free up context"}, {"config", "Open settings"},
	{"context", "Show what is using the context window"}, {"cost", "Show this session's cost"},
	{"doctor", "Check the installation"}, {"effort", "Set the effort level"}, {"export", "Export the conversation"},
	{"fast", "Turn fast mode on or off"}, {"help", "Show help"}, {"hooks", "Manage hooks"},
	{"init", "Write a CLAUDE.md for this project"}, {"mcp", "Manage MCP servers"}, {"memory", "Edit memory files"},
	{"model", "Choose the model"}, {"output-style", "Choose the output style"}, {"permissions", "Manage allow and deny rules"},
	{"plugin", "Manage plugins"}, {"release-notes", "Show what changed"}, {"resume", "Resume an earlier conversation"},
	{"review", "Review the current changes"}, {"rewind", "Go back to an earlier point"},
	{"security-review", "Review the changes for security issues"}, {"status", "Show version, model and account"},
	{"statusline", "Set up the status line"}, {"todos", "Show the to-do list"}, {"usage", "Show plan usage"},
}

var grokCommands = [][2]string{
	{"clear", "Start a fresh conversation"}, {"compact", "Summarize the conversation to free up context"},
	{"context", "Show what is using the context window"}, {"effort", "Set the effort level"}, {"hooks", "Manage hooks"},
	{"model", "Choose the model"}, {"models", "Refresh the model list"}, {"plan", "Turn plan mode on or off"},
}

var agyCommands = [][2]string{
	{"add-dir", "Add a directory to the workspace"}, {"agents", "Open the Agent Manager panel"},
	{"artifact", "Open the Artifact Review panel"}, {"boost", "Run deep reasoning loop"},
	{"browser", "Delegate web browsing task"}, {"btw", "Ask a side question"},
	{"changelog", "Show release notes"}, {"clear", "Start a fresh conversation"},
	{"codesearch", "Open Code Search panel"}, {"compact", "Summarize the conversation to free up context"},
	{"config", "Open settings"}, {"context", "Show context usage"},
	{"copy", "Copy the last response"}, {"credits", "View AI credits"},
	{"diff", "Open diff viewer"}, {"effort", "Set the reasoning effort level"},
	{"fork", "Branch this conversation"}, {"goal", "Run autonomously until goal is verified"},
	{"grill-me", "Stress-test a plan interactively"}, {"help", "Show help"},
	{"hooks", "Browse hooks"}, {"keybindings", "Open keybindings editor"},
	{"learn", "Capture corrections as rules or skills"}, {"mcp", "Manage MCP servers"},
	{"model", "Choose the model"}, {"permissions", "Manage tool permissions"},
	{"plan", "Draft an implementation plan"}, {"plugin", "Manage plugins"},
	{"rename", "Rename this conversation"}, {"resume", "Switch or resume conversation"},
	{"rewind", "Roll back conversation history"}, {"schedule", "Set a timer or cron job"},
	{"skills", "Browse loaded skills"}, {"statusline", "Customize the status bar"},
	{"swarm", "Run a swarm of workers"}, {"tasks", "Open background task manager"},
	{"teamwork", "Launch multi-agent team"}, {"usage", "Show model quota usage"},
}

// maxCommandDepth bounds how deep command folders are searched.
const maxCommandDepth = 3

// skillsIn lists the skills in dir (one folder with a SKILL.md each), their
// names prefixed by prefix (a plugin's "name:").
func skillsIn(dir, prefix string) []Slash {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil // no skills folder
	}
	var out []Slash
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(dir, e.Name(), "SKILL.md"))
		if err != nil {
			continue // not a skill folder
		}
		front := ""
		if m := frontmatter.FindStringSubmatch(string(data)); m != nil {
			front = m[1]
		}
		name := field(front, "name")
		if name == "" {
			name = e.Name()
		}
		out = append(out, Slash{Command: "/" + prefix + name, Description: field(front, "description"), Kind: "skill"})
	}
	return out
}

// commandsIn lists the custom commands in dir: each .md file, named by its
// path with ":" between folders (as Claude Code names them).
func commandsIn(dir, prefix string) []Slash {
	var out []Slash
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // an unreadable entry is skipped, the rest still count
		}
		rel, _ := filepath.Rel(dir, path) // path is under dir, so this can't fail
		if d.IsDir() {
			if strings.Count(rel, string(filepath.Separator)) >= maxCommandDepth {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".md") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil // as above
		}
		front, desc := "", ""
		if m := frontmatter.FindStringSubmatch(string(data)); m != nil {
			front = m[1]
		}
		if desc = field(front, "description"); desc == "" {
			desc = firstLine(strings.TrimSpace(frontmatter.ReplaceAllString(string(data), "")))
		}
		name := strings.ReplaceAll(strings.TrimSuffix(rel, ".md"), string(filepath.Separator), ":")
		out = append(out, Slash{Command: "/" + prefix + name, Description: desc, Kind: "command"})
		return nil
	})
	if err != nil {
		return nil // no commands folder
	}
	return out
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return strings.TrimSpace(strings.TrimLeft(line, "# "))
}

// pluginRoot is an installed plugin's folder and the name its skills and
// commands are prefixed with.
type pluginRoot struct{ name, dir string }

// claudePlugins finds the plugins Claude Code loads: those enabled in the
// user's settings (installed under ~/.claude/plugins/cache) and those synced
// from claude.ai.
func claudePlugins(home string) []pluginRoot {
	var settings struct {
		Enabled map[string]bool `json:"enabledPlugins"`
	}
	if data, err := os.ReadFile(filepath.Join(home, ".claude/settings.json")); err == nil {
		_ = json.Unmarshal(data, &settings) // unreadable settings just enable nothing
	}
	var installed struct {
		Plugins map[string][]struct {
			InstallPath string `json:"installPath"`
		} `json:"plugins"`
	}
	if data, err := os.ReadFile(filepath.Join(home, ".claude/plugins/installed_plugins.json")); err == nil {
		_ = json.Unmarshal(data, &installed) // as above
	}
	var out []pluginRoot
	for id, on := range settings.Enabled {
		if !on || len(installed.Plugins[id]) == 0 {
			continue
		}
		name, _, _ := strings.Cut(id, "@")
		out = append(out, pluginRoot{name: name, dir: installed.Plugins[id][0].InstallPath})
	}
	synced, _ := filepath.Glob(filepath.Join(home, ".claude/plugins/synced/*/*")) // a bad pattern is impossible here
	for _, dir := range synced {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			out = append(out, pluginRoot{name: filepath.Base(dir), dir: dir})
		}
	}
	return out
}

// SlashItems lists what an agent can run after "/": its CLI's built-in
// commands, and for Claude also the user's and the project's skills and
// commands and those of enabled plugins (named "plugin:name"). Sorted by
// name, each listed once.
func SlashItems(agent, cwd string) []Slash {
	home, _ := os.UserHomeDir() // empty only when $HOME is unset; then only built-ins are found
	var out []Slash
	builtins := claudeCommands
	switch agent {
	case "grok":
		builtins = grokCommands
	case "agy":
		builtins = agyCommands
	}
	for _, c := range builtins {
		out = append(out, Slash{Command: "/" + c[0], Description: c[1], Kind: "command"})
	}
	if home == "" {
		return Unique(out)
	}
	switch agent {
	case "grok":
		return Unique(out)
	case "agy":
		for _, dir := range []string{
			filepath.Join(home, ".gemini/config/skills"),
			filepath.Join(home, ".gemini/skills"),
			filepath.Join(home, ".agents/skills"),
		} {
			out = append(out, skillsIn(dir, "")...)
		}
		if cwd != "" {
			out = append(out, skillsIn(filepath.Join(cwd, ".gemini/skills"), "")...)
			out = append(out, skillsIn(filepath.Join(cwd, ".agents/skills"), "")...)
		}
		return Unique(out)
	}
	out = append(out, skillsIn(filepath.Join(home, ".claude/skills"), "")...)
	// Skills synced from claude.ai, which Claude Code names "anthropic-skills:name".
	synced, _ := filepath.Glob(filepath.Join(home, ".claude/skills/synced/*")) // a bad pattern is impossible here
	for _, dir := range synced {
		out = append(out, skillsIn(dir, "anthropic-skills:")...)
	}
	out = append(out, commandsIn(filepath.Join(home, ".claude/commands"), "")...)
	if cwd != "" {
		out = append(out, skillsIn(filepath.Join(cwd, ".claude/skills"), "")...)
		out = append(out, commandsIn(filepath.Join(cwd, ".claude/commands"), "")...)
	}
	for _, p := range claudePlugins(home) {
		out = append(out, skillsIn(filepath.Join(p.dir, "skills"), p.name+":")...)
		out = append(out, commandsIn(filepath.Join(p.dir, "commands"), p.name+":")...)
	}
	return Unique(out)
}

// Unique drops later repeats of a command and sorts by name.
func Unique(items []Slash) []Slash {
	seen := map[string]bool{}
	var out []Slash
	for _, s := range items {
		if !seen[s.Command] {
			seen[s.Command] = true
			out = append(out, s)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Command < out[j].Command })
	return out
}
