package server

import (
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"agentdesk/internal/todos"
)

// The requests API. Reading needs the cookie or the token. The person's
// changes (status, words, the keep-working switches) come only from the
// app, with the cookie: an agent holding the token cannot drop a request or
// switch off the check that keeps it working. The agent's own changes come
// through adesk (POST /api/todos/agent), scoped to the pane it runs in, and
// Claude Code's hooks ask POST /api/todos/hook.
type todoRequest struct {
	Key    string  `json:"key"`  // the engine's key for a running chat
	Chat   string  `json:"chat"` // the tracker's key for any chat (agent:<session id>)
	ID     int     `json:"id"`
	Status string  `json:"status"`
	Text   *string `json:"text"`
	Note   *string `json:"note"`
	Parent int     `json:"parent"`
	On     bool    `json:"on"`
	All    bool    `json:"all"`
	// adesk and the hook
	Op                string `json:"op"`
	Block             string `json:"block"`
	Agent             string `json:"agent"`
	Event             string `json:"event"`
	Session           string `json:"session"`
	Cwd               string `json:"cwd"`
	Transcript        string `json:"transcript"`
	Source            string `json:"source"`
	StopActive        bool   `json:"stopActive"`
	Prompt            string `json:"prompt"`
	TerminationReason string `json:"terminationReason"`
	InvocationNum     int    `json:"invocationNum"`
	FullyIdle         *bool  `json:"fullyIdle"`
}

const (
	personOnly = "requests are changed only from the Agent Desk app"
	agentOnly  = "this route is for adesk"
)

var (
	blockID   = regexp.MustCompile(`^block:[0-9a-f-]{8,64}$`)
	sessionID = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)
	chatKeyID = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)
)

func validTodoChatKey(chat string) bool {
	if len(chat) > maxChatKey || strings.Contains(chat, "..") {
		return false
	}
	if id, ok := strings.CutPrefix(chat, "acp:"); ok {
		return chatKeyID.MatchString(id)
	}
	if id, ok := strings.CutPrefix(chat, "agent:"); ok {
		return chatKeyID.MatchString(id)
	}
	return false
}

func (s *Server) todoRoutes() map[string]func(*http.Request, todoRequest) (any, error) {
	return map[string]func(*http.Request, todoRequest) (any, error){
		"GET /api/todos":           s.todoList,
		"GET /api/todos/project":   s.todoProject,
		"POST /api/todos/edit":     s.todoEdit,
		"POST /api/todos/add":      s.todoAdd,
		"POST /api/todos/settings": s.todoSettings,
		"POST /api/todos/agent":    s.todoAgent,
		"POST /api/todos/hook":     s.todoHook,
	}
}

func todoFail(err error) error {
	switch {
	case errors.Is(err, todos.ErrNoItem), errors.Is(err, todos.ErrNoChat):
		return fail(http.StatusNotFound, err.Error())
	case errors.Is(err, todos.ErrPersonOnly):
		return fail(http.StatusForbidden, err.Error())
	case errors.Is(err, todos.ErrBadStatus), errors.Is(err, todos.ErrEmptyText), todos.IsNoop(err):
		return fail(http.StatusBadRequest, err.Error())
	}
	return fail(http.StatusInternalServerError, err.Error())
}

// chatOf resolves the tracker key a request is about: from the engine key of
// a running chat (rereading its transcript first), or as given.
func (s *Server) chatOf(key, chat string) (string, error) {
	if key == "" {
		if !validTodoChatKey(chat) {
			return "", fail(http.StatusBadRequest, "no chat given")
		}
		return chat, nil
	}
	if isACPKey(key) {
		if !validTodoChatKey(key) {
			return "", fail(http.StatusBadRequest, "bad chat key")
		}
		if m := s.engine.acpManager(); m != nil {
			if _, ok := m.Snapshot(key); ok {
				return key, nil
			}
		}
		if _, known := s.engine.requests.tracker.Chat(key); known {
			return key, nil
		}
		return "", fail(http.StatusNotFound, "that agent is not running any more")
	}
	a, ok := s.engine.freshRequests(key)
	if !ok {
		return "", fail(http.StatusNotFound, "that agent is not running any more")
	}
	return a.ArchiveKey(), nil
}

// todoList is one chat's requests: GET /api/todos?key=K (a running chat) or
// ?chat=C (any chat on record).
func (s *Server) todoList(r *http.Request, _ todoRequest) (any, error) {
	q := r.URL.Query()
	chat, err := s.chatOf(q.Get("key"), q.Get("chat"))
	if err != nil {
		return nil, err
	}
	return s.chatRequests(chat), nil
}

func (s *Server) chatRequests(chat string) map[string]any {
	tr := s.engine.requests.tracker
	c, known := tr.Chat(chat)
	n, _ := tr.Count(chat)
	items := tr.Items(chat)
	if items == nil {
		items = []todos.Owned{}
	}
	out := map[string]any{
		"chat": chat, "known": known, "title": c.Title, "counts": n, "items": items,
		"gateOn": !c.GateOff, "gateAllOn": !tr.Settings().GateOff,
	}
	if err := tr.LoadError(); err != nil {
		out["error"] = err.Error()
	}
	return out
}

// todoProject rolls up the requests of every chat in a project's folder:
// GET /api/todos/project?project=ID.
func (s *Server) todoProject(r *http.Request, _ todoRequest) (any, error) {
	e := s.engine
	e.mu.Lock()
	p := e.projectLocked(r.URL.Query().Get("project"))
	dir := ""
	if p != nil {
		dir = p.Dir
	}
	e.mu.Unlock()
	if p == nil {
		return nil, fail(http.StatusNotFound, "no such project")
	}
	type chatView struct {
		Chat   string        `json:"chat"`
		Live   string        `json:"live,omitempty"`
		Title  string        `json:"title"`
		Agent  string        `json:"agent"`
		Cwd    string        `json:"cwd"`
		Counts todos.Counts  `json:"counts"`
		Items  []todos.Owned `json:"items"`
	}
	chats := []chatView{}
	var total todos.Counts
	for _, c := range e.requests.tracker.Under(dir) {
		v := chatView{Chat: c.Key, Title: c.Title, Agent: c.Agent, Cwd: c.Cwd, Counts: c.Count(), Items: []todos.Owned{}}
		for i := len(c.Items) - 1; i >= 0; i-- {
			v.Items = append(v.Items, todos.Owned{Item: c.Items[i], Chat: c.Key})
		}
		e.mu.Lock()
		v.Live = e.liveKeyLocked(c.Key)
		e.mu.Unlock()
		if v.Live == "" && isACPKey(c.Key) {
			if m := e.acpManager(); m != nil {
				if _, ok := m.Snapshot(c.Key); ok {
					v.Live = c.Key
				}
			}
		}
		total = todos.Counts{Open: total.Open + v.Counts.Open, Doing: total.Doing + v.Counts.Doing, Done: total.Done + v.Counts.Done, Total: total.Total + v.Counts.Total}
		chats = append(chats, v)
	}
	return map[string]any{"project": p.ID, "dir": dir, "counts": total, "chats": chats}, nil
}

// todoEdit is the person changing a request: its status, its words.
func (s *Server) todoEdit(r *http.Request, q todoRequest) (any, error) {
	if s.bearer(r) {
		return nil, fail(http.StatusForbidden, personOnly)
	}
	chat, err := s.chatOf(q.Key, q.Chat)
	if err != nil {
		return nil, err
	}
	it, err := s.engine.requests.tracker.Update(chat, q.ID, todos.Change{Status: q.Status, Text: q.Text, Note: q.Note, By: todos.ByPerson}, time.Now())
	if err != nil {
		return nil, todoFail(err)
	}
	s.engine.publish()
	return map[string]any{"item": it}, nil
}

// todoAdd is the person adding a request by hand.
func (s *Server) todoAdd(r *http.Request, q todoRequest) (any, error) {
	if s.bearer(r) {
		return nil, fail(http.StatusForbidden, personOnly)
	}
	chat, err := s.chatOf(q.Key, q.Chat)
	if err != nil {
		return nil, err
	}
	text := ""
	if q.Text != nil {
		text = *q.Text
	}
	it, err := s.engine.requests.tracker.Add(chat, q.Parent, text, todos.ByPerson, time.Now())
	if err != nil {
		return nil, todoFail(err)
	}
	s.engine.publish()
	return map[string]any{"item": it}, nil
}

// todoSettings turns keeping the agent working on or off, for one chat or
// (all) for every chat.
func (s *Server) todoSettings(r *http.Request, q todoRequest) (any, error) {
	if s.bearer(r) {
		return nil, fail(http.StatusForbidden, personOnly)
	}
	chat := ""
	if !q.All {
		var err error
		if chat, err = s.chatOf(q.Key, q.Chat); err != nil {
			return nil, err
		}
	}
	if err := s.engine.requests.tracker.SetGate(chat, q.On); err != nil {
		return nil, todoFail(err)
	}
	return map[string]bool{"ok": true}, nil
}
