package server

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentdesk/internal/agents"
)

// shellCLI is fakeCLI that also opens panes (block:shell1, block:shell2, ...)
// and reports a terminal size, so every shell it opened looks alive.
const shellCLI = `#!/bin/sh
echo "$(basename "$0") $*" >> "$HOME/calls.log"
cat >> "$HOME/calls.log"
echo >> "$HOME/calls.log"
case "$1" in
run|new) n=$(grep -c '^rex run\|^rex new' "$HOME/calls.log"); echo "{\"block_ids\":[\"block:shell$n\"]}" ;;
api) echo '{"columns":80,"rows":24}' ;;
esac
exit 0
`

func shellEnv(t *testing.T) (*testEnv, string) {
	t.Helper()
	env := newTestEnv(t)
	if err := os.WriteFile(filepath.Join(env.home, "rexbin", "rex"), []byte(shellCLI), 0o700); err != nil {
		t.Fatal(err)
	}
	return env, env.agent("block:a")
}

func (env *testEnv) openShell(key, id string) (int, string) {
	env.t.Helper()
	body := map[string]any{"key": key}
	if id != "" {
		body["id"] = id
	}
	code, out := env.call(http.MethodPost, "/api/shell", cookieCred, body)
	s, _ := out["shell"].(string)
	return code, s
}

func TestSeveralShellsPerChat(t *testing.T) {
	env, key := shellEnv(t)
	_, first := env.openShell(key, "")
	_, again := env.openShell(key, "")
	_, second := env.openShell(key, "2")
	if first == "" || first != again || second == "" || second == first {
		t.Fatalf("the first shell is kept, a second id opens another: %q %q %q", first, again, second)
	}
	// A reloaded page finds them without opening any.
	if code, out := env.call(http.MethodGet, "/api/shell?key="+key+"&id=2", cookieCred, nil); code != http.StatusOK || out["shell"] != second {
		t.Fatalf("find the second shell: %d %v", code, out)
	}
	if code, _ := env.call(http.MethodGet, "/api/shell?key="+key+"&id=3", cookieCred, nil); code != http.StatusNotFound {
		t.Fatalf("no third shell: %d", code)
	}
	if code, _ := env.call(http.MethodGet, "/api/shell?key="+key, bearerCred, nil); code != http.StatusForbidden {
		t.Fatalf("agents never look up terminals: %d", code)
	}
	if code, _ := env.openShell(key, "Not OK!"); code != http.StatusBadRequest {
		t.Fatalf("a bad id: %d", code)
	}
	if code, _ := env.call(http.MethodPost, "/api/shell", bearerCred, map[string]any{"key": key, "id": "3"}); code != http.StatusForbidden {
		t.Fatalf("agents never open terminals: %d", code)
	}
	// Closing the second closes only its pane.
	if code, _ := env.call(http.MethodPost, "/api/shell/close", cookieCred, map[string]any{"key": key, "id": "2"}); code != http.StatusOK {
		t.Fatalf("close: %d", code)
	}
	closed := func(block string) bool {
		return strings.Contains(env.calls(), "block.close -\n{\"block_id\":\""+block+"\"}")
	}
	if !closed(second) || closed(first) {
		t.Fatalf("only %s closes: %s", second, env.calls())
	}
	if _, ok := env.eng.shellFor(first); !ok {
		t.Fatal("the first shell stays")
	}
	if _, ok := env.eng.shellFor(second); ok {
		t.Fatal("the second shell is gone")
	}
	// At most maxShellsPerChat at once.
	for i := 2; i <= maxShellsPerChat; i++ {
		if code, _ := env.openShell(key, string(rune('a'+i))); code != http.StatusOK {
			t.Fatalf("shell %d: %d", i, code)
		}
	}
	if code, _ := env.openShell(key, "z"); code != http.StatusConflict {
		t.Fatalf("one too many: %d", code)
	}
}

func TestShellsSurviveARestartAndCloseWithTheirChat(t *testing.T) {
	env, key := shellEnv(t)
	_, first := env.openShell(key, "")
	_, second := env.openShell(key, "2")
	env.restart()
	if _, ok := env.eng.shellFor(first); !ok {
		t.Fatal("the first shell is known after a restart")
	}
	if _, ok := env.eng.shellFor(second); !ok {
		t.Fatal("the second shell is known after a restart")
	}
	// The chat is gone (another agent runs): both its shells are closed.
	env.eng.agents = []agents.Agent{{BlockID: "block:other", Agent: "claude"}}
	env.eng.mu.Lock()
	orphans := env.eng.closeOrphanShellsLocked()
	env.eng.mu.Unlock()
	if len(orphans) != 2 {
		t.Fatalf("both of the chat's shells are orphans: %+v", orphans)
	}
}

func TestShellsFileFromBeforeSeveral(t *testing.T) {
	env := newTestEnv(t)
	old := `{"agent:block:a":{"session":"s","block":"block:old"}}`
	if err := os.WriteFile(shellsFile(), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	env.restart()
	env.eng.mu.Lock()
	ref := env.eng.shells["agent:block:a"]
	env.eng.mu.Unlock()
	if ref.block != "block:old" || ref.chat != "agent:block:a" {
		t.Fatalf("an old entry is the chat's first shell: %+v", ref)
	}
}
