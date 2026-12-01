package agents

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const hookBlock = "block:0123abcd-0000-4000-8000-00000000beef"

// fakePS answers `ps -o ppid=,tty=,comm= -p PID` from $FAKE_PS (lines of
// "pid ppid tty comm") and `ps -o command= -p PID` with $FAKE_ARGS; fakeLsof
// prints $FAKE_EXE as the program of any pid.
const (
	fakePS   = "#!/bin/sh\n[ \"$2\" = command= ] && { printf '%s\\n' \"$FAKE_ARGS\"; exit 0; }\nawk -v p=\"$4\" '$1 == p { $1 = \"\"; sub(/^ /, \"\"); print; found = 1 } END { exit !found }' \"$FAKE_PS\"\n"
	fakeLsof = "#!/bin/sh\nprintf 'p1\\nftxt\\nn%s\\n' \"$FAKE_EXE\"\n"
)

// runHook runs scripts/agentdesk-hook as an agent's hook would, with the
// process chain above it faked, and returns the agent kind it registered.
func runHook(t *testing.T, comm, exe, args string) string {
	t.Helper()
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("the hook needs jq")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"ps": fakePS, "lsof": fakeLsof} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// The hook's parent is this test; above it, a shell, then the program. The
	// tty is one no terminal has, and AGENTDESK_TTY_DIR keeps writes in dir.
	table := fmt.Sprintf("%d 9001 ttys9999999 /bin/zsh\n9001 9002 ttys9999999 %s\n9002 1 ttys9999999 rex\n", os.Getpid(), comm)
	if err := os.WriteFile(filepath.Join(dir, "ps.txt"), []byte(table), 0o600); err != nil {
		t.Fatal(err)
	}
	hook, err := filepath.Abs(filepath.Join("..", "..", "scripts", "agentdesk-hook"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/sh", hook, "session")
	cmd.Env = append(os.Environ(), "HOME="+dir, "PATH="+bin+":"+os.Getenv("PATH"), "FAKE_PS="+filepath.Join(dir, "ps.txt"), "FAKE_EXE="+exe, "FAKE_ARGS="+args,
		"REX_BLOCK="+hookBlock, "TMUX=", "AGENTDESK_TODOS=off", "AGENTDESK_STATE_DIR="+filepath.Join(dir, "state"), "AGENTDESK_TTY_DIR="+dir)
	cmd.Stdin = strings.NewReader(`{"session_id":"s1","cwd":"/tmp/proj"}`)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("hook: %v %s", err, out)
	}
	data, err := os.ReadFile(filepath.Join(dir, "state", "agents", strings.TrimPrefix(hookBlock, "block:")+".json"))
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	var entry struct {
		Agent string `json:"agent"`
		PID   int    `json:"pid"`
	}
	if err := json.Unmarshal(data, &entry); err != nil {
		t.Fatal(err)
	}
	if entry.PID != 9001 {
		t.Errorf("%s: registered pid %d, want the program's 9001", comm, entry.PID)
	}
	return entry.Agent
}

// The hook recognises every agent by its process name: Grok also when it
// runs as `agent`, but only if that program is Grok's, so another tool
// named agent is never taken for it. Gemini runs as node, so node counts
// only when its command line runs the gemini script.
func TestHookFindsAgent(t *testing.T) {
	const grokExe = "/Users/someone/.grok/downloads/grok-1.0.92-macos-aarch64"
	cases := []struct{ comm, exe, want, args string }{
		{"claude", "", "claude", ""},
		{"grok", "", "grok", ""},
		{"agent", grokExe, "grok", ""},
		{"agent", "/usr/local/bin/cursor-agent", "", ""},
		{"codex", "", "codex", ""},
		{"codex-aarch64-apple-darwin", "", "codex", ""},
		{"/Users/someone/.opencode/bin/opencode", "", "opencode", ""},
		{"codexd", "", "", ""},
		{"ssh-agent", "", "", ""},
		{"agentd", grokExe, "", ""},
		{"/opt/homebrew/opt/node/bin/node", "", "gemini", "/opt/homebrew/opt/node/bin/node /opt/homebrew/bin/gemini"},
		{"node", "", "gemini", "node --max-old-space-size=18432 /opt/homebrew/bin/gemini -p hi"},
		{"node", "", "gemini", "node /x/node_modules/@google/gemini-cli/dist/index.js"},
		{"gemini", "", "gemini", ""},
		{"agy", "", "agy", ""},
		{"/Users/someone/.local/bin/agy", "", "agy", ""},
		{"agyd", "", "", ""},
		{"node", "", "", "node /opt/homebrew/bin/some-server"},
	}
	for _, c := range cases {
		if got := runHook(t, c.comm, c.exe, c.args); got != c.want {
			t.Errorf("%s (program %q): registered %q, want %q", c.comm, c.exe, got, c.want)
		}
	}
}
