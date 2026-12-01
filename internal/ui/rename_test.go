package ui

import (
	"testing"

	"agentdesk/internal/store"
)

// The rename editor stops where the engine does, so what you type is the
// name you get.
func TestRenameEditorKeepsTheTitleLimit(t *testing.T) {
	m := waiting(t)
	m.startRename("agent:b1")
	if m.rename == nil || m.rename.input.CharLimit != store.MaxTitle {
		t.Fatalf("editor limit %v, want %d", m.rename, store.MaxTitle)
	}
}
