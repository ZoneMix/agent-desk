// Package server is Agent Desk's local engine for the GUIs: it serves the
// page and a JSON API on 127.0.0.1 and pushes live changes over SSE. Every
// route needs the session cookie (or the bearer token from a 0600 file);
// the Host header must be this server, and writes must come from its origin.
package server

import (
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"agentdesk/internal/store"
)

//go:embed web
var webFiles embed.FS

const (
	defaultPort = 47321
	cookieName  = "agentdesk_session"
	nonceTTL    = time.Minute
	keepalive   = 25 * time.Second
	csp         = "default-src 'none'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self'; img-src 'self' data:; connect-src 'self' ws://127.0.0.1:* ws://localhost:*; font-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
)

// Port is the engine's port, from AGENTDESK_PORT when that is set.
func Port() int {
	if p, err := strconv.Atoi(os.Getenv("AGENTDESK_PORT")); err == nil && p > 0 {
		return p
	}
	return defaultPort
}

// BaseURL is where the engine answers.
func BaseURL() string { return "http://127.0.0.1:" + strconv.Itoa(Port()) }

// StateDir is where Agent Desk keeps its files (store.StateDir).
func StateDir() string { return store.StateDir() }

// Token reads the shared secret, creating it (mode 600) on first use.
func Token() (string, error) {
	path := filepath.Join(StateDir(), "ui-token")
	if b, err := os.ReadFile(path); err == nil && len(strings.TrimSpace(string(b))) >= 32 {
		return strings.TrimSpace(string(b)), nil
	}
	if err := os.MkdirAll(StateDir(), 0o700); err != nil {
		return "", err
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	tok := hex.EncodeToString(buf)
	return tok, os.WriteFile(path, []byte(tok+"\n"), 0o600)
}

type Server struct {
	engine   *Engine
	token    string
	port     int
	mu       sync.Mutex
	nonces   map[string]time.Time
	quit     chan struct{}
	quitOnce sync.Once // a second shutdown request finds quit already closed
	// continued is when each Desktop chat last went to Rex (continue.go), under mu.
	continued map[string]time.Time
}

func New(e *Engine, token string, port int) *Server {
	pruneUploads()
	return &Server{engine: e, token: token, port: port, nonces: map[string]time.Time{}, quit: make(chan struct{}), continued: map[string]time.Time{}}
}

// Quit is closed when a client asks the server to stop.
func (s *Server) Quit() <-chan struct{} { return s.quit }

func eq(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

func (s *Server) bearer(r *http.Request) bool {
	h := r.Header.Get("Authorization")
	return strings.HasPrefix(h, "Bearer ") && eq(strings.TrimPrefix(h, "Bearer "), s.token)
}

func (s *Server) authed(r *http.Request) bool {
	if c, err := r.Cookie(cookieName); err == nil && eq(c.Value, s.token) {
		return true
	}
	return s.bearer(r)
}

// hosts are the two names this server answers to, with its port.
func (s *Server) hosts() [2]string {
	p := ":" + strconv.Itoa(s.port)
	return [2]string{"127.0.0.1" + p, "localhost" + p}
}

func (s *Server) hostOK(r *http.Request) bool {
	h := s.hosts()
	return r.Host == h[0] || r.Host == h[1]
}

func (s *Server) originOK(r *http.Request) bool {
	o, h := r.Header.Get("Origin"), s.hosts()
	return o == "http://"+h[0] || o == "http://"+h[1]
}

func headers(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Security-Policy", csp)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	headers(w)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v) // the client may have gone away
}

func (s *Server) issueNonce() string {
	buf := make([]byte, 24)
	_, _ = rand.Read(buf) // crypto/rand does not fail on macOS
	n := hex.EncodeToString(buf)
	s.mu.Lock()
	for old, exp := range s.nonces {
		if time.Now().After(exp) {
			delete(s.nonces, old) // a sign-in link nobody opened
		}
	}
	s.nonces[n] = time.Now().Add(nonceTTL)
	s.mu.Unlock()
	return n
}

func (s *Server) redeem(n string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	exp, ok := s.nonces[n]
	delete(s.nonces, n)
	return ok && time.Now().Before(exp)
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !s.hostOK(r) {
		http.Error(w, "wrong host", http.StatusMisdirectedRequest)
		return
	}
	switch r.URL.Path {
	case "/healthz":
		_, _ = w.Write([]byte("ok"))
		return
	case "/auth/nonce", "/auth/shutdown":
		s.authRoute(w, r)
		return
	case "/auth/login":
		if !s.redeem(r.URL.Query().Get("nonce")) {
			http.Error(w, "That link has expired. Open Agent Desk again.", http.StatusForbidden)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: cookieName, Value: s.token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	if !s.authed(r) {
		http.Error(w, "Open Agent Desk from Rex (ctrl+s then d) or the Agent Desk app.", http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodGet && !s.bearer(r) && !s.originOK(r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	switch {
	case r.URL.Path == "/api/events":
		s.events(w, r)
	case r.URL.Path == "/api/term/stream":
		s.termStream(w, r)
	case r.URL.Path == "/api/term/ws":
		s.termWS(w, r)
	case r.URL.Path == "/api/upload":
		s.upload(w, r)
	case strings.HasPrefix(r.URL.Path, "/api/uploads/"):
		s.uploaded(w, r)
	case strings.HasPrefix(r.URL.Path, "/api/toolimages/"):
		s.toolImage(w, r)
	case strings.HasPrefix(r.URL.Path, "/api/"):
		s.api(w, r)
	default:
		s.static(w, r)
	}
}

func (s *Server) authRoute(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || !s.bearer(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if r.URL.Path == "/auth/shutdown" {
		writeJSON(w, http.StatusOK, map[string]bool{"stopping": true})
		s.quitOnce.Do(func() { close(s.quit) })
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"nonce": s.issueNonce()})
}

func (s *Server) api(w http.ResponseWriter, r *http.Request) {
	route := r.Method + " " + r.URL.Path
	if h, found := s.todoRoutes()[route]; found {
		var q todoRequest
		serveJSON(w, r, &q, func() (any, error) { return h(r, q) })
		return
	}
	if h, found := s.projectRoutes()[route]; found {
		var q projectRequest
		serveJSON(w, r, &q, func() (any, error) { return h(r, q) })
		return
	}
	if h, found := s.queueRoutes()[route]; found {
		var q queueRequest
		if r.Method != http.MethodPost {
			q.Key = r.URL.Query().Get("key")
		}
		serveJSON(w, r, &q, func() (any, error) { return h(r, q) })
		return
	}
	h, found := s.routes()[route]
	if !found {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	var q request
	if r.Method != http.MethodPost {
		q.Key = r.URL.Query().Get("key")
	}
	serveJSON(w, r, &q, func() (any, error) { return h(r, q) })
}

// serveJSON reads a POST's JSON body into q, runs h, and writes its result,
// or its error with the status the error carries.
func serveJSON(w http.ResponseWriter, r *http.Request, q any, h func() (any, error)) {
	var out any
	var err error
	if r.Method == http.MethodPost {
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			err = fail(http.StatusUnsupportedMediaType, "expected application/json")
		} else if json.NewDecoder(io.LimitReader(r.Body, maxBody)).Decode(q) != nil {
			err = fail(http.StatusBadRequest, "invalid JSON")
		}
	}
	if err == nil {
		out, err = h()
	}
	if err == nil {
		writeJSON(w, http.StatusOK, out)
		return
	}
	status := http.StatusInternalServerError
	var he httpError
	if errors.As(err, &he) {
		status = he.status
	}
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	headers(w)
	w.Header().Set("Content-Type", "text/event-stream")
	ch, stop := s.engine.Subscribe()
	defer stop()
	state, _ := json.Marshal(s.engine.State())
	fmt.Fprintf(w, "event: state\ndata: %s\n\n", state)
	flusher.Flush()
	tick := time.NewTicker(keepalive)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case ev := <-ch:
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Name, ev.Data)
			flusher.Flush()
		case <-tick.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}

func (s *Server) static(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	sub, _ := fs.Sub(webFiles, "web")
	headers(w)
	http.FileServer(http.FS(sub)).ServeHTTP(w, r)
}
