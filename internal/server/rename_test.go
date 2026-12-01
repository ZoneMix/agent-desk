package server

import (
	"net/http"
	"testing"

	"agentdesk/internal/desktop"
)

// A Desktop session is renamed only when the sidebar lists it: an unknown
// desktop: key saves nothing.
func TestRenameDesktopNeedsKnownSession(t *testing.T) {
	env := newTestEnv(t)
	env.eng.sessions = []desktop.Session{{ID: "d1", Project: "proj"}}
	if status, body := env.call("POST", "/api/rename", cookieCred, map[string]any{"key": "desktop:nope", "title": "x"}); status != http.StatusNotFound {
		t.Errorf("unknown desktop key: status %d (%v)", status, body)
	}
	if _, saved := env.eng.titles["desktop:nope"]; saved {
		t.Error("a name was saved for an unknown session")
	}
	if status, body := env.call("POST", "/api/rename", cookieCred, map[string]any{"key": "desktop:d1", "title": "Kept"}); status != http.StatusOK {
		t.Errorf("listed session: status %d (%v)", status, body)
	}
	if env.eng.titles["desktop:d1"] != "Kept" {
		t.Errorf("titles = %v", env.eng.titles)
	}
}
