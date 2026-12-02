package server

import (
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
)

// Every route needs the cookie or the bearer token, the Host must be this
// server, and a cookie write must come from this server's own origin.
func TestAuth(t *testing.T) {
	env := newTestEnv(t)
	rename := `{"key":"agent:block:none","title":"x"}` // reaches the handler as 404 "no such chat"
	cases := []struct {
		name, method, path, host, cookie, origin, bearer, body string
		want                                                   int
	}{
		{"wrong host", "GET", "/api/projects", "evil.example:47999", testToken, "", "", "", http.StatusMisdirectedRequest},
		{"localhost host", "GET", "/api/projects", "localhost:47999", testToken, "", "", "", http.StatusOK},
		{"no credentials", "GET", "/api/projects", testHost, "", "", "", "", http.StatusUnauthorized},
		{"wrong cookie", "GET", "/api/projects", testHost, "nope", "", "", "", http.StatusUnauthorized},
		{"wrong bearer", "GET", "/api/projects", testHost, "", "", "nope", "", http.StatusUnauthorized},
		{"bearer read", "GET", "/api/projects", testHost, "", "", testToken, "", http.StatusOK},
		{"cookie write without origin", "POST", "/api/rename", testHost, testToken, "", "", rename, http.StatusForbidden},
		{"cookie write from another origin", "POST", "/api/rename", testHost, testToken, "http://evil.example", "", rename, http.StatusForbidden},
		{"cookie write from own origin", "POST", "/api/rename", testHost, testToken, testOrigin, "", rename, http.StatusNotFound},
		{"bearer write without origin", "POST", "/api/rename", testHost, "", "", testToken, rename, http.StatusNotFound},
		{"health needs nothing", "GET", "/healthz", testHost, "", "", "", "", http.StatusOK},
		{"nonce needs the bearer", "POST", "/auth/nonce", testHost, testToken, testOrigin, "", "", http.StatusUnauthorized},
		{"shutdown needs the bearer", "POST", "/auth/shutdown", testHost, testToken, testOrigin, "", "", http.StatusUnauthorized},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := env.request(c.method, c.path, noCred, strings.NewReader(c.body))
			r.Host = c.host
			r.Header.Set("Content-Type", "application/json")
			if c.cookie != "" {
				r.AddCookie(&http.Cookie{Name: cookieName, Value: c.cookie})
			}
			if c.origin != "" {
				r.Header.Set("Origin", c.origin)
			}
			if c.bearer != "" {
				r.Header.Set("Authorization", "Bearer "+c.bearer)
			}
			if w := env.serve(r); w.Code != c.want {
				t.Fatalf("status %d, want %d (%s)", w.Code, c.want, strings.TrimSpace(w.Body.String()))
			}
		})
	}
}

// A sign-in link works once: it sets the session cookie, then expires.
func TestSignInLinkIsSingleUse(t *testing.T) {
	env := newTestEnv(t)
	status, body := env.call("POST", "/auth/nonce", bearerCred, nil)
	nonce, _ := body["nonce"].(string)
	if status != http.StatusOK || nonce == "" {
		t.Fatalf("nonce: status %d, body %v", status, body)
	}
	login := "/auth/login?nonce=" + url.QueryEscape(nonce)
	w := env.serve(env.request("GET", login, noCred, nil))
	cookies := w.Result().Cookies()
	if w.Code != http.StatusFound || len(cookies) != 1 {
		t.Fatalf("login: status %d, cookies %v", w.Code, cookies)
	}
	if c := cookies[0]; c.Name != cookieName || c.Value != testToken || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
		t.Fatalf("cookie %+v", c)
	}
	if w := env.serve(env.request("GET", login, noCred, nil)); w.Code != http.StatusForbidden {
		t.Fatalf("second use: status %d, want 403", w.Code)
	}
}

// Asking a stopping server to stop again must not crash the handler.
func TestShutdownTwice(t *testing.T) {
	env := newTestEnv(t)
	for i := range 2 {
		if status, _ := env.call("POST", "/auth/shutdown", bearerCred, nil); status != http.StatusOK {
			t.Fatalf("shutdown %d: status %d", i+1, status)
		}
	}
	select {
	case <-env.srv.Quit():
	default:
		t.Fatal("Quit was not closed")
	}
}

// Agents and adesk hold the bearer token; what only the person at the app
// may do (widen permissions, answer prompts, type into terminals) is refused
// over it, and the same request from the app is not. Escape still works.
func TestBearerRefusals(t *testing.T) {
	env := newTestEnv(t)
	dir := filepath.Join(env.home, "proj")
	mkdir(t, dir)
	cases := []struct {
		path string
		body map[string]any
	}{
		{"/api/mode", map[string]any{"key": "agent:block:none", "value": bypassMode}},
		{"/api/mode", map[string]any{"key": "agent:block:none", "value": "acceptEdits"}},
		{"/api/key", map[string]any{"key": "agent:block:none", "name": "shift+tab"}},
		{"/api/answer", map[string]any{"key": "agent:block:none", "n": 1}},
		{"/api/bypass", map[string]any{"key": "agent:block:none", "confirm": bypassConfirm}},
		{"/api/new", map[string]any{"agent": "claude", "dir": dir, "bypass": true, "confirm": bypassConfirm}},
		{"/api/threads/new", map[string]any{"project": "none", "title": "t", "prompt": "p", "bypass": true, "confirm": bypassConfirm}},
		{"/api/term/type", map[string]any{"shell": "block:none", "text": "ls"}},
		{"/api/term/resize", map[string]any{"shell": "block:none", "cols": 80, "rows": 24}},
		{"/api/term/resize", map[string]any{"key": "agent:block:none", "cols": 80, "rows": 24, "own": true}},
		{"/api/term/disown", map[string]any{"key": "agent:block:none"}},
		{"/api/shell", map[string]any{"key": "agent:block:none"}},
		{"/api/shell/close", map[string]any{"key": "agent:block:none"}},
		{"/api/errors", map[string]any{"message": ""}},
		{"/api/fixes/apply", map[string]any{"id": "none"}},
		{"/api/fixes/rollback", map[string]any{"id": "none"}},
		{"/api/fixes/dismiss", map[string]any{"id": "none"}},
		{"/api/doctor", map[string]any{"enabled": false}},
		{"/api/projects/settings", map[string]any{"project": "none", "settings": map[string]any{"name": "x"}}},
		{"/api/projects/memory/file", map[string]any{"project": "none", "file": "a.md", "content": "x"}},
		{"/api/projects/memory/delete", map[string]any{"project": "none", "file": "a.md"}},
		{"/api/projects/memory/note", map[string]any{"project": "none", "text": "x"}},
		{"/api/projects/adopt", map[string]any{"project": "none", "key": "agent:block:none"}},
		{"/api/threads/detach", map[string]any{"project": "none", "thread": "none"}},
		{"/api/worktree/commit", map[string]any{"key": "agent:block:none", "message": "test"}},
		{"/api/worktree/merge", map[string]any{"key": "agent:block:none"}},
		{"/api/worktree/pr", map[string]any{"key": "agent:block:none", "title": "PR"}},
		{"/api/worktree/remove", map[string]any{"key": "agent:block:none"}},
	}
	for _, c := range cases {
		t.Run(c.path, func(t *testing.T) {
			if status, body := env.call("POST", c.path, bearerCred, c.body); status != http.StatusForbidden {
				t.Fatalf("bearer: status %d, want 403 (%v)", status, body)
			}
			if status, body := env.call("POST", c.path, cookieCred, c.body); status == http.StatusForbidden {
				t.Fatalf("app: refused (%v)", body)
			}
		})
	}
	key := env.agent("block:a1")
	if status, body := env.call("POST", "/api/key", bearerCred, map[string]any{"key": key, "name": "escape"}); status != http.StatusOK ||
		!strings.Contains(env.calls(), "agentdesk key block:a1 escape") {
		t.Fatalf("escape over the bearer token: status %d (%v)", status, body)
	}
}

// Bypass permissions mode needs the word "bypass" confirmed, also when asked
// for as a mode; once confirmed a new session starts with the bypass flag.
func TestBypassConfirmWord(t *testing.T) {
	env := newTestEnv(t)
	dir := filepath.Join(env.home, "proj")
	mkdir(t, dir)
	cases := []struct {
		path, confirm string
		extra         map[string]any
		want          int
	}{
		{"/api/bypass", "", map[string]any{"key": "agent:block:none"}, http.StatusBadRequest},
		{"/api/bypass", "Bypass", map[string]any{"key": "agent:block:none"}, http.StatusBadRequest},
		{"/api/bypass", bypassConfirm, map[string]any{"key": "agent:block:none"}, http.StatusNotFound},
		{"/api/mode", "", map[string]any{"key": "agent:block:none", "value": bypassMode}, http.StatusBadRequest},
		{"/api/mode", bypassConfirm, map[string]any{"key": "agent:block:none", "value": bypassMode}, http.StatusNotFound},
		{"/api/new", "yes", map[string]any{"agent": "claude", "dir": dir, "bypass": true}, http.StatusForbidden},
		{"/api/threads/new", "", map[string]any{"project": "none", "title": "t", "prompt": "p", "bypass": true}, http.StatusForbidden},
		{"/api/threads/new", bypassConfirm, map[string]any{"project": "none", "title": "t", "prompt": "p", "bypass": true}, http.StatusBadRequest},
	}
	for _, c := range cases {
		c.extra["confirm"] = c.confirm
		if status, body := env.call("POST", c.path, cookieCred, c.extra); status != c.want {
			t.Errorf("%s confirm %q: status %d, want %d (%v)", c.path, c.confirm, status, c.want, body)
		}
	}
	if strings.Contains(env.calls(), bypassMode) {
		t.Fatalf("an unconfirmed request launched in bypass mode:\n%s", env.calls())
	}
	env.call("POST", "/api/new", cookieCred, map[string]any{"agent": "claude", "dir": dir, "bypass": true, "confirm": bypassConfirm})
	if !strings.Contains(env.calls(), "--permission-mode "+bypassMode) {
		t.Fatalf("confirmed bypass did not launch with the flag:\n%s", env.calls())
	}
}
