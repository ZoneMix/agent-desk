package server

import (
	"net/http"
	"testing"
)

// errors.js sends detail as an object; the report is recorded, not refused
// as invalid JSON.
func TestErrorReportWithDetail(t *testing.T) {
	env := newTestEnv(t)
	body := map[string]any{"source": "page", "message": "fetch failed", "stack": "at x", "route": "#/chat",
		"detail": map[string]any{"endpoint": "/api/send", "status": 409}, "build": env.eng.doctor.Build()}
	if status, out := env.call("POST", "/api/errors", cookieCred, body); status != http.StatusOK || out["id"] == "" {
		t.Fatalf("status %d (%v)", status, out)
	}
}
