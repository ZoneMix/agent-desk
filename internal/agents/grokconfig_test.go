package agents

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const userConfig = "[ui]\nyolo = false\n"

func testGuard(path string) grokGuard {
	return grokGuard{path: path, wait: time.Second, poll: 5 * time.Millisecond}
}

// grokWrites stands in for Grok saving a switch as its default, a little
// after the command was typed.
func grokWrites(t *testing.T, path string) func() error {
	return func() error {
		go func() {
			time.Sleep(30 * time.Millisecond)
			if err := os.WriteFile(path, []byte(userConfig+"\n[models]\ndefault = \"grok-4.6\"\n"), 0o644); err != nil {
				t.Error(err)
			}
		}()
		return nil
	}
}

func TestGrokGuardRestoresByteForByte(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(userConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := testGuard(path).around(grokWrites(t, path)); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != userConfig || info.Mode().Perm() != 0o600 {
		t.Errorf("after the switch: mode %v, %q", info.Mode().Perm(), data)
	}
}

// A symlinked config (dotfiles) keeps its link; the file it points to is restored.
func TestGrokGuardKeepsSymlink(t *testing.T) {
	dir := t.TempDir()
	real, link := filepath.Join(dir, "dotfiles-config.toml"), filepath.Join(dir, "config.toml")
	if err := os.WriteFile(real, []byte(userConfig), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if err := testGuard(link).around(grokWrites(t, link)); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the link was replaced: %v", err)
	}
	if data, _ := os.ReadFile(real); string(data) != userConfig {
		t.Errorf("the linked file holds %q", data)
	}
}

// A config Grok creates during the switch is removed again.
func TestGrokGuardRemovesNewConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := testGuard(path).around(grokWrites(t, path)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("the config Grok wrote is still there: %v", err)
	}
}

// A failed send is reported, and a file nobody wrote is left alone.
func TestGrokGuardFailedSend(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(userConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	before, _ := os.Stat(path)
	boom := errors.New("not at its prompt")
	start := time.Now()
	if err := testGuard(path).around(func() error { return boom }); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if time.Since(start) > 500*time.Millisecond {
		t.Error("waited for a write after a failed send")
	}
	after, _ := os.Stat(path)
	if !after.ModTime().Equal(before.ModTime()) {
		t.Error("the config was rewritten though Grok never wrote it")
	}
}

func TestGrokConfigPath(t *testing.T) {
	t.Setenv("GROK_CONFIG_PATH", "")
	t.Setenv("GROK_HOME", "/tmp/grokhome")
	if got := GrokConfigPath(); got != "/tmp/grokhome/config.toml" {
		t.Errorf("with GROK_HOME: %s", got)
	}
	t.Setenv("GROK_CONFIG_PATH", "/tmp/elsewhere.toml")
	if got := GrokConfigPath(); got != "/tmp/elsewhere.toml" {
		t.Errorf("with GROK_CONFIG_PATH: %s", got)
	}
}

func TestGrokOverlay(t *testing.T) {
	if got := GrokOverlay("", ""); got != nil {
		t.Errorf("no choices: %q", got)
	}
	got := GrokOverlay("grok-4.6", "low")
	if len(got) != 2 || got[0] != "/usr/bin/env" || !strings.HasPrefix(got[1], "GROK_CONFIG=") {
		t.Fatalf("overlay %q", got)
	}
	var cfg map[string]map[string]string
	if err := json.Unmarshal([]byte(strings.TrimPrefix(got[1], "GROK_CONFIG=")), &cfg); err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"default": "grok-4.6", "default_reasoning_effort": "low"}; !reflect.DeepEqual(cfg["models"], want) {
		t.Errorf("models %v", cfg["models"])
	}
}
