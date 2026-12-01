package agents

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Grok saves a typed /model or /effort, and a launch's -m or
// --reasoning-effort, as its default for new sessions ([models] in
// ~/.grok/config.toml). It has no session-only switch for a running chat,
// so Agent Desk copies the file before a switch and puts it back byte for
// byte once Grok has written it; later turns don't write it again. New
// chats get their model from a GROK_CONFIG overlay instead, which Grok
// reads and never writes.

const (
	grokWriteWait = 5 * time.Second
	grokPoll      = 100 * time.Millisecond
)

// grokConfigMu keeps two switches from copying each other's change.
var grokConfigMu sync.Mutex

// GrokConfigPath is the settings file Grok writes its defaults to.
func GrokConfigPath() string {
	if p := os.Getenv("GROK_CONFIG_PATH"); p != "" {
		return p
	}
	if h := os.Getenv("GROK_HOME"); h != "" {
		return filepath.Join(h, "config.toml")
	}
	return filepath.Join(home(), ".grok", "config.toml")
}

type fileCopy struct {
	data   []byte
	mode   fs.FileMode
	exists bool
}

func copyOf(path string) (fileCopy, error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return fileCopy{}, nil
	}
	if err != nil {
		return fileCopy{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return fileCopy{}, err
	}
	return fileCopy{data: data, mode: info.Mode().Perm(), exists: true}, nil
}

func (c fileCopy) matches(path string) bool {
	now, err := copyOf(path)
	return err == nil && now.exists == c.exists && bytes.Equal(now.data, c.data)
}

// restore puts the copy back: through a temp file and a rename in the
// file's real folder, so a symlinked config stays a symlink.
func (c fileCopy) restore(path string) error {
	if !c.exists {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(real), ".agentdesk-restore-*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(c.data)
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr, os.Chmod(tmp.Name(), c.mode)); err != nil {
		_ = os.Remove(tmp.Name()) // the write failed; the temp file is only litter
		return err
	}
	return os.Rename(tmp.Name(), real)
}

type grokGuard struct {
	path       string
	wait, poll time.Duration
}

func newGrokGuard() grokGuard {
	return grokGuard{path: GrokConfigPath(), wait: grokWriteWait, poll: grokPoll}
}

// around runs switchFn, waits for Grok to write its settings file, and puts
// the file back as it was.
func (g grokGuard) around(switchFn func() error) error {
	grokConfigMu.Lock()
	defer grokConfigMu.Unlock()
	before, err := copyOf(g.path)
	if err != nil {
		return fmt.Errorf("could not read %s before the switch, so nothing was sent: %w", g.path, err)
	}
	runErr := switchFn()
	deadline := time.Now().Add(g.wait)
	if runErr != nil {
		deadline = time.Now() // nothing was typed, most likely; look once
	}
	for before.matches(g.path) && time.Now().Before(deadline) {
		time.Sleep(g.poll)
	}
	if before.matches(g.path) {
		return runErr
	}
	if err := before.restore(g.path); err != nil {
		return errors.Join(runErr, fmt.Errorf("Grok saved the switch as your default and putting %s back failed: %w", g.path, err))
	}
	return runErr
}

// GrokOverlay is the start of a command that launches Grok on model and
// effort for that chat only: an env GROK_CONFIG overlay, where -m and
// --reasoning-effort would save them as the defaults. Nil when both are
// empty.
func GrokOverlay(model, effort string) []string {
	models := map[string]string{}
	if model != "" {
		models["default"] = model
	}
	if effort != "" {
		models["default_reasoning_effort"] = effort
	}
	if len(models) == 0 {
		return nil
	}
	data, err := json.Marshal(map[string]any{"models": models})
	if err != nil {
		return nil // a map of strings always encodes
	}
	return []string{"/usr/bin/env", "GROK_CONFIG=" + string(data)}
}
