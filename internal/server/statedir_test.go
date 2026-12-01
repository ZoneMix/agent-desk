package server

import (
	"path/filepath"
	"testing"

	"agentdesk/internal/store"
)

// Without $HOME the state folder (where the token lives) is still an
// absolute path, never one relative to the folder the engine runs in.
func TestStateDirWithoutHome(t *testing.T) {
	t.Setenv("HOME", "")
	if dir := StateDir(); !filepath.IsAbs(dir) || dir != store.StateDir() {
		t.Errorf("StateDir() = %q, want store.StateDir() %q, absolute", dir, store.StateDir())
	}
}
