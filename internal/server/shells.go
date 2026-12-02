package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"agentdesk/internal/agents"
)

// A chat's Terminal views are shells of its own: each a new pane in the
// agent's Rex session, started in the agent's folder. None is the agent's
// terminal. A chat can have several, told apart by an id the page picks
// (none for the first, as before there were several). Each closes when you
// close it, or when the agent it sits beside is gone.

const (
	shellWindow      = "terminal"
	maxShellsPerChat = 6
	shellSep         = "#" // between a chat key and a shell id, in the shells map and its file
)

var (
	shellArgv = []string{"/bin/zsh", "-l"}
	shellID   = regexp.MustCompile(`^[a-z0-9-]{1,16}$`)
)

type shellRef struct {
	session, block, chat string
}

func (r shellRef) agent() agents.Agent { return agents.Agent{SessionID: r.session, BlockID: r.block} }

// shellKey names a chat's shell in e.shells: the chat key for its first
// shell, then the key and the shell's id.
func shellKey(chat, id string) string {
	if id == "" {
		return chat
	}
	return chat + shellSep + id
}

func checkShellID(id string) error {
	if id != "" && !shellID.MatchString(id) {
		return fail(http.StatusBadRequest, "a terminal id is up to 16 lowercase letters, digits or dashes")
	}
	return nil
}

// openShell returns the chat's shell with q.ID, starting one if needed.
func (s *Server) openShell(r *http.Request, q request) (any, error) {
	if s.bearer(r) {
		return nil, fail(http.StatusForbidden, "terminals open only from the Agent Desk app")
	}
	if err := checkShellID(q.ID); err != nil {
		return nil, err
	}
	a, err := s.agent(q.Key)
	if err != nil {
		return nil, err
	}
	e := s.engine
	name := shellKey(q.Key, q.ID)
	e.mu.Lock()
	if e.openingShell[name] {
		e.mu.Unlock()
		return nil, fail(http.StatusConflict, "that terminal is already opening")
	}
	ref, found := e.shells[name]
	open := e.shellCountLocked(q.Key)
	for k := range e.openingShell {
		if (k == q.Key || strings.HasPrefix(k, q.Key+shellSep)) && e.shells[k].block == "" {
			open++
		}
	}
	e.openingShell[name] = true
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		delete(e.openingShell, name)
		e.mu.Unlock()
	}()
	if found {
		if e.termAlive(r.Context(), ref.agent()) {
			return map[string]string{"shell": ref.block}, nil
		}
		open-- // its pane is gone: this one replaces it
	}
	if open >= maxShellsPerChat {
		return nil, fail(http.StatusConflict, "this chat has as many terminals as it can; close one first")
	}
	session := a.Session
	if session == "" {
		session = filepath.Base(a.Cwd)
	}
	block, err := agents.Launch(session, shellWindow, a.Cwd, shellArgv)
	if err != nil {
		return nil, fail(http.StatusConflict, "could not open a terminal: "+err.Error())
	}
	storedSession := session
	if a.Session != "" && a.SessionID != "" {
		storedSession = a.SessionID
	}
	e.mu.Lock()
	e.shells[name] = shellRef{session: storedSession, block: block, chat: q.Key}
	e.saveShellsLocked()
	e.mu.Unlock()
	logAction(r, "opened a terminal", q.Key, a.Cwd)
	return map[string]string{"shell": block}, nil
}

// findShell reports the chat's open shell with id (GET /api/shell?key=K&id=I)
// while its pane is still there, so a page that was reloaded finds the
// terminals it showed. It never opens one.
func (s *Server) findShell(r *http.Request, _ request) (any, error) {
	if s.bearer(r) {
		return nil, fail(http.StatusForbidden, "terminals are only for the Agent Desk app")
	}
	q := r.URL.Query()
	if err := checkShellID(q.Get("id")); err != nil {
		return nil, err
	}
	e := s.engine
	e.mu.Lock()
	ref, found := e.shells[shellKey(q.Get("key"), q.Get("id"))]
	e.mu.Unlock()
	if !found {
		return nil, fail(http.StatusNotFound, "no terminal is open there")
	}
	if !e.termAlive(r.Context(), ref.agent()) {
		return nil, fail(http.StatusNotFound, "that terminal's pane was closed")
	}
	return map[string]string{"shell": ref.block}, nil
}

func (e *Engine) shellCountLocked(chat string) int {
	n := 0
	for _, ref := range e.shells {
		if ref.chat == chat {
			n++
		}
	}
	return n
}

// closeShell closes the chat's shell pane with q.ID; its other shells stay.
func (s *Server) closeShell(r *http.Request, q request) (any, error) {
	if s.bearer(r) {
		return nil, fail(http.StatusForbidden, "terminals close only from the Agent Desk app")
	}
	if err := checkShellID(q.ID); err != nil {
		return nil, err
	}
	e := s.engine
	name := shellKey(q.Key, q.ID)
	e.mu.Lock()
	ref, found := e.shells[name]
	delete(e.shells, name)
	e.saveShellsLocked()
	e.mu.Unlock()
	if !found {
		return map[string]bool{"ok": true}, nil
	}
	return ok(agents.CloseBlock(ref.session, ref.block))
}

// shellFor finds an open shell by its block, for the live view and typing.
func (e *Engine) shellFor(block string) (agents.Agent, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, ref := range e.shells {
		if ref.block == block {
			return ref.agent(), true
		}
	}
	return agents.Agent{}, false
}

// closeOrphanShellsLocked lists shells whose chat is gone; the caller closes them.
func (e *Engine) closeOrphanShellsLocked() []shellRef {
	if len(e.agents) == 0 {
		return nil // the agent list failed to load or is empty: never close everything on a hiccup
	}
	live := map[string]bool{}
	for _, a := range e.agents {
		live["agent:"+a.BlockID] = true
	}
	var out []shellRef
	for name, ref := range e.shells {
		if !live[ref.chat] {
			out = append(out, ref)
			delete(e.shells, name)
		}
	}
	if len(out) > 0 {
		e.saveShellsLocked()
	}
	return out
}

// Open shells are saved, so an engine restart still knows (and can close)
// the terminal panes it opened. Files from before there were several
// shells per chat have no chat field: the name is the chat key.
type savedShell struct {
	Session string `json:"session"`
	Block   string `json:"block"`
	Chat    string `json:"chat,omitempty"`
}

func shellsFile() string { return filepath.Join(StateDir(), "shells.json") }

func (e *Engine) saveShellsLocked() {
	out := map[string]savedShell{}
	for name, r := range e.shells {
		out[name] = savedShell{Session: r.session, Block: r.block, Chat: r.chat}
	}
	data, err := json.Marshal(out)
	if err == nil {
		err = os.WriteFile(shellsFile(), data, 0o600)
	}
	if err != nil {
		e.agentErr = "Saving terminals: " + err.Error()
	}
}

func (e *Engine) loadShells() {
	data, err := os.ReadFile(shellsFile())
	if err != nil {
		return // none saved yet
	}
	var in map[string]savedShell
	if json.Unmarshal(data, &in) != nil {
		return // a damaged file only loses track of old terminals
	}
	for name, s := range in {
		chat := s.Chat
		if chat == "" {
			chat = name
		}
		e.shells[name] = shellRef{session: s.Session, block: s.Block, chat: chat}
	}
}
