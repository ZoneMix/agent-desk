package server

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"agentdesk/internal/agents"
)

const (
	testPort  = 47999
	testToken = "0123456789abcdef0123456789abcdef" // gitleaks:allow
)

var (
	testHost   = "127.0.0.1:" + strconv.Itoa(testPort)
	testOrigin = "http://" + testHost
)

// fakeCLI stands in for both rex and the agentdesk CLI: it records each call
// (arguments, then stdin) and answers `capture` with $HOME/screen.txt.
const fakeCLI = `#!/bin/sh
echo "$(basename "$0") $*" >> "$HOME/calls.log"
cat >> "$HOME/calls.log"
echo >> "$HOME/calls.log"
if [ "$1" = capture ] && [ -f "$HOME/screen.txt" ]; then cat "$HOME/screen.txt"; fi
if [ "$1" = run ] || [ "$1" = new ]; then echo '{"block_ids":["block:fake"]}'; fi
exit 0
`

type cred int

const (
	noCred cred = iota
	cookieCred
	bearerCred
)

type testEnv struct {
	t       *testing.T
	home    string
	eng     *Engine
	srv     *Server
	reports int // agent state reports so far, for distinct updated_at times
}

// newTestEnv gives each test its own home (so state files, uploads and
// transcripts stay in it) and fake rex and agentdesk CLIs, through the same
// HOME and REX_BIN_DIR settings the engine already reads.
func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("REX_BIN_DIR", filepath.Join(home, "rexbin"))
	t.Setenv("REX_SERVER", "")
	t.Setenv("AGENTDESK_REPO", "")
	for _, p := range []string{filepath.Join(home, "rexbin", "rex"), filepath.Join(home, ".local", "bin", "agentdesk")} {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(fakeCLI), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(StateDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	env := &testEnv{t: t, home: home}
	// Drain ACP sessions and background engine goroutines before t.Setenv restores HOME and REX_BIN_DIR.
	t.Cleanup(func() {
		if env.eng != nil {
			env.eng.Shutdown()
		}
	})
	env.restart()
	return env
}

// restart builds a fresh engine and server over the same home, as after a relaunch.
func (env *testEnv) restart() {
	if env.eng != nil {
		env.eng.Shutdown()
	}
	env.eng = NewEngine(nil)
	env.srv = New(env.eng, testToken, testPort)
}

// agent registers a running agent at its prompt and returns its chat key.
func (env *testEnv) agent(block string) string {
	env.eng.agents = append(env.eng.agents, agents.Agent{
		BlockID: block, Agent: "claude", Project: "proj", Cwd: env.home, State: "idle",
		InPane: true, SessionID: "rex-session", AgentSessionID: "sess-" + block,
	})
	return "agent:" + block
}

func (env *testEnv) request(method, path string, c cred, body io.Reader) *http.Request {
	r := httptest.NewRequest(method, path, body)
	r.Host = testHost
	switch c {
	case cookieCred:
		r.AddCookie(&http.Cookie{Name: cookieName, Value: testToken})
		r.Header.Set("Origin", testOrigin)
	case bearerCred:
		r.Header.Set("Authorization", "Bearer "+testToken)
	}
	return r
}

func (env *testEnv) serve(r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	env.srv.ServeHTTP(w, r)
	return w
}

// call sends a JSON API request and returns the status and decoded body.
func (env *testEnv) call(method, path string, c cred, body any) (int, map[string]any) {
	env.t.Helper()
	var rd io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			env.t.Fatal(err)
		}
		rd = strings.NewReader(string(data))
	}
	r := env.request(method, path, c, rd)
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	w := env.serve(r)
	out := map[string]any{}
	if strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			env.t.Fatalf("%s %s: unreadable JSON %q", method, path, w.Body.String())
		}
	}
	return w.Code, out
}

// state reads the first event of the live stream, which is what a page sees on connect.
func (env *testEnv) state() map[string]any {
	env.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // the stream sends the state, then sees the page has gone
	w := env.serve(env.request(http.MethodGet, "/api/events", cookieCred, nil).WithContext(ctx))
	sc := bufio.NewScanner(strings.NewReader(w.Body.String()))
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		if data, found := strings.CutPrefix(sc.Text(), "data: "); found {
			out := map[string]any{}
			if err := json.Unmarshal([]byte(data), &out); err != nil {
				env.t.Fatalf("unreadable state: %v", err)
			}
			return out
		}
	}
	env.t.Fatalf("no state event in %q", w.Body.String())
	return nil
}

func mkdir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
}

// calls is what the fake CLIs were asked to do, in order.
func (env *testEnv) calls() string {
	data, err := os.ReadFile(filepath.Join(env.home, "calls.log"))
	if err != nil && !os.IsNotExist(err) {
		env.t.Fatal(err)
	}
	return string(data)
}
