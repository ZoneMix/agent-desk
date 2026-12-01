package server

import (
	"net/http"
	"path/filepath"
	"testing"
)

// A project's icon saves through its settings, shows in the live state the
// sidebar reads, and a bad one is refused.
func TestProjectIcon(t *testing.T) {
	env := newTestEnv(t)
	p := env.project(filepath.Join(env.home, "demo"))
	if _, body := env.call("GET", "/api/projects/settings?project="+p.ID, cookieCred, nil); body["icon"] != "" {
		t.Fatalf("a new project's icon: %v", body["icon"])
	}
	status, body := env.call("POST", "/api/projects/settings", cookieCred, map[string]any{"project": p.ID, "settings": map[string]any{"icon": "🚀"}})
	if status != http.StatusOK || body["icon"] != "🚀" {
		t.Fatalf("set icon: %d %v", status, body)
	}
	list, _ := env.state()["projects"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["icon"] != "🚀" {
		t.Fatalf("state projects: %v", list)
	}
	if status, _ := env.call("POST", "/api/projects/settings", cookieCred, map[string]any{"project": p.ID, "settings": map[string]any{"icon": "<img src=x>"}}); status != http.StatusBadRequest {
		t.Fatalf("bad icon: status %d, want 400", status)
	}
	if _, body := env.call("GET", "/api/projects/settings?project="+p.ID, cookieCred, nil); body["icon"] != "🚀" {
		t.Errorf("a refused icon changed it to %v", body["icon"])
	}
}
