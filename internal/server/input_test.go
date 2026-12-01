package server

import (
	"bytes"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var pngBytes = append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 64)...)

// An upload's type comes from its bytes, never its header, and only saved
// image names are served back.
func TestUpload(t *testing.T) {
	env := newTestEnv(t)
	cases := []struct {
		name, contentType string
		body              []byte
		want              int
	}{
		{"png sent as text", "text/plain", pngBytes, http.StatusOK},
		{"html sent as png", "image/png", []byte("<html><script>alert(1)</script></html>"), http.StatusUnsupportedMediaType},
		{"empty", "image/png", nil, http.StatusBadRequest},
		{"over the limit", "image/png", append(pngBytes, make([]byte, maxUpload)...), http.StatusRequestEntityTooLarge},
	}
	saved := ""
	for _, c := range cases {
		// The Mac app posts over the bearer token with no Origin.
		r := env.request("POST", "/api/upload", bearerCred, bytes.NewReader(c.body))
		r.Header.Set("Content-Type", c.contentType)
		w := env.serve(r)
		if w.Code != c.want {
			t.Fatalf("%s: status %d, want %d (%s)", c.name, w.Code, c.want, w.Body.String())
		}
		if c.want == http.StatusOK {
			m := regexp.MustCompile(`"name":"([0-9a-f]{16}\.png)"`).FindStringSubmatch(w.Body.String())
			if m == nil {
				t.Fatalf("%s: no saved name in %s", c.name, w.Body.String())
			}
			saved = m[1]
		}
	}
	got, err := os.ReadFile(filepath.Join(StateDir(), "uploads", saved))
	if err != nil || !bytes.Equal(got, pngBytes) {
		t.Fatalf("saved file: %v", err)
	}
	for path, want := range map[string]int{
		"/api/uploads/" + saved:                  http.StatusOK,
		"/api/uploads/../ui-token":               http.StatusNotFound,
		"/api/uploads/0123456789abcdef.svg":      http.StatusNotFound,
		"/api/uploads/" + strings.ToUpper(saved): http.StatusNotFound,
	} {
		if w := env.serve(env.request("GET", path, cookieCred, nil)); w.Code != want {
			t.Errorf("GET %s: status %d, want %d", path, w.Code, want)
		}
	}
}

// A chat's name is cleaned to one line, kept across restarts, and an empty
// name goes back to the automatic one. A project thread is renamed in its
// project, and an empty name never blanks it.
func TestRename(t *testing.T) {
	env := newTestEnv(t)
	chat := env.agent("block:a1")
	thread := env.agent("block:t1")
	env.eng.projects = threadProject(env.home, "block:t1")
	titles := func() (string, string) {
		var chatTitle, threadTitle string
		for _, c := range env.state()["chats"].([]any) {
			c := c.(map[string]any)
			switch c["key"] {
			case chat:
				chatTitle = c["title"].(string)
			case thread:
				threadTitle = c["title"].(string)
			}
		}
		return chatTitle, threadTitle
	}
	steps := []struct {
		key, title, wantChat, wantThread string
		restart                          bool
	}{
		{chat, "  Fix\tthe\nlogin \x07 bug  ", "Fix the login bug", "Ship it", true},
		{chat, "", "proj", "Ship it", false},
		{thread, " Ship\nit now ", "proj", "Ship it now", false},
		{thread, "", "proj", "Ship it now", false},
	}
	for _, s := range steps {
		if status, body := env.call("POST", "/api/rename", cookieCred, map[string]any{"key": s.key, "title": s.title}); status != http.StatusOK {
			t.Fatalf("rename %s to %q: status %d (%v)", s.key, s.title, status, body)
		}
		if s.restart {
			env.restart()
			env.agent("block:a1")
			env.agent("block:t1")
			env.eng.projects = threadProject(env.home, "block:t1")
		}
		if c, th := titles(); c != s.wantChat || th != s.wantThread {
			t.Fatalf("after renaming %s to %q: chat %q, thread %q; want %q, %q", s.key, s.title, c, th, s.wantChat, s.wantThread)
		}
	}
	if status, _ := env.call("POST", "/api/rename", cookieCred, map[string]any{"key": "agent:block:gone", "title": "x"}); status != http.StatusNotFound {
		t.Fatalf("unknown chat: status %d, want 404", status)
	}
}

// A new session starts only in a real folder inside the home folder, after
// symlinks are resolved; with no known home folder, nowhere qualifies.
func TestNewFolderInsideHome(t *testing.T) {
	env := newTestEnv(t)
	inside, outside := filepath.Join(env.home, "proj"), t.TempDir()
	mkdir(t, inside)
	link, file := filepath.Join(env.home, "escape"), filepath.Join(env.home, "notes.txt")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, dir, home string
		want            int
	}{
		{"inside", inside, env.home, http.StatusOK},
		{"outside", outside, env.home, http.StatusBadRequest},
		{"symlink out of home", link, env.home, http.StatusBadRequest},
		{"a file", file, env.home, http.StatusBadRequest},
		{"no home folder", outside, "", http.StatusBadRequest},
	}
	for _, c := range cases {
		t.Setenv("HOME", c.home)
		if status, body := env.call("POST", "/api/new", cookieCred, map[string]any{"agent": "claude", "dir": c.dir}); status != c.want {
			t.Errorf("%s: status %d, want %d (%v)", c.name, status, c.want, body)
		}
	}
}

// The audit log keeps one line per action, whatever a caller puts in a key,
// a key name or a fix ID.
func TestAuditLogOneLinePerAction(t *testing.T) {
	env := newTestEnv(t)
	key := env.agent("block:a1")
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	const stamp = "2026/01/01 00:00:00 answered "
	forged := "\n" + stamp + key + ` "forged" via app cookie`
	for _, c := range []struct {
		path string
		cred cred
		body map[string]any
	}{
		{"/api/key", bearerCred, map[string]any{"key": key, "name": "escape" + forged}},
		{"/api/key", bearerCred, map[string]any{"key": key + forged, "name": "escape"}},
		{"/api/fixes/apply", cookieCred, map[string]any{"id": "none" + forged}}, // logged before the ID is checked
	} {
		env.call("POST", c.path, c.cred, c.body)
	}
	for _, line := range strings.Split(buf.String(), "\n") {
		if strings.HasPrefix(line, stamp) {
			t.Fatalf("forged audit line: %q", line)
		}
	}
}

const questionScreen = `Which database should we use?

❯ 1. Postgres
  2. SQLite
  3. Type something.
`

// Only a question's free-text option takes typed text; the text is typed as
// one line, then Enter.
func TestAnswerFreeText(t *testing.T) {
	env := newTestEnv(t)
	key := env.agent("block:a1")
	if err := os.WriteFile(filepath.Join(env.home, "screen.txt"), []byte(questionScreen), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		n     int
		text  string
		want  int
		typed []string // what reaches the terminal, in order, after the option key
	}{
		{1, "", http.StatusOK, nil},
		{1, "MySQL", http.StatusBadRequest, nil},
		{3, "  use\nMySQL\x1b[2J ", http.StatusOK, []string{`"data":"use MySQL [2J"`, `"data":"\r"`}},
		{3, "\n\t ", http.StatusBadRequest, nil},
		{3, strings.Repeat("x", maxAnswerText+1), http.StatusBadRequest, nil},
		{4, "", http.StatusConflict, nil},
	}
	for _, c := range cases {
		before := len(env.calls())
		status, body := env.call("POST", "/api/answer", cookieCred, map[string]any{"key": key, "n": c.n, "text": c.text})
		if status != c.want {
			t.Fatalf("option %d text %q: status %d, want %d (%v)", c.n, c.text, status, c.want, body)
		}
		calls := env.calls()[before:]
		pressed := strings.Contains(calls, "agentdesk key block:a1 "+strconv.Itoa(c.n))
		if pressed != (c.want == http.StatusOK) {
			t.Fatalf("option %d text %q: pressed %v, calls:\n%s", c.n, c.text, pressed, calls)
		}
		rest := calls
		for _, want := range c.typed {
			i := strings.Index(rest, want)
			if i < 0 {
				t.Fatalf("option %d: typed %s not found in order in:\n%s", c.n, want, calls)
			}
			rest = rest[i+len(want):]
		}
		if c.typed == nil && strings.Contains(calls, "terminal.write") {
			t.Fatalf("option %d text %q typed into the terminal:\n%s", c.n, c.text, calls)
		}
	}
}
