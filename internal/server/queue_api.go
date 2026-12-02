package server

import (
	"agentdesk/internal/agents"
	"fmt"
	"net/http"
	"strings"

	"agentdesk/internal/store"
)

// The queue's routes. Writes follow POST /api/send's policy (the app's
// cookie from its own origin, or the bearer token) and each is logged with
// what sent it. Draft saves are not logged: they come with every pause in
// typing.

type queueRequest struct {
	Key   string       `json:"key"`
	ID    string       `json:"id"`
	Text  string       `json:"text"`
	Draft string       `json:"draft"`
	Chips []store.Chip `json:"chips"`
	Queue []importItem `json:"queue"`
}

func (s *Server) queueRoutes() map[string]func(*http.Request, queueRequest) (any, error) {
	return map[string]func(*http.Request, queueRequest) (any, error){
		"GET /api/queue":          s.queueList,
		"POST /api/queue/add":     s.queueAdd,
		"POST /api/queue/remove":  s.queueRemove,
		"POST /api/queue/edit":    s.queueEdit,
		"POST /api/queue/first":   s.queueFirst,
		"POST /api/queue/pull":    s.queuePull,
		"POST /api/queue/combine": s.queueCombine,
		"POST /api/queue/import":  s.queueImport,
		"GET /api/draft":          s.draftGet,
		"POST /api/draft":         s.draftSave,
	}
}

func queueKey(key string) error {
	if (!isAgentKey(key) && !isACPKey(key)) || len(key) > maxChatKey || strings.ContainsAny(key, "\n\r\t") {
		return fail(http.StatusBadRequest, "not an agent")
	}
	return nil
}

func messageText(text string) error {
	if strings.TrimSpace(text) == "" || len(text) > maxMessage {
		return fail(http.StatusBadRequest, "type a message first")
	}
	return nil
}

// queued is what a write answers: the chat's queue as it now stands.
func (s *Server) queued(key string, extra map[string]any) map[string]any {
	out := map[string]any{"ok": true, "items": s.engine.queue.items(key)}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

// changed tries the queue at once (an agent at its prompt gets the message
// now), and pushes the new state to every page.
func (s *Server) changed() {
	s.engine.drainQueues()
	s.engine.publish()
}

func (s *Server) queueList(_ *http.Request, q queueRequest) (any, error) {
	if err := queueKey(q.Key); err != nil {
		return nil, err
	}
	return map[string]any{"items": s.engine.queue.items(q.Key)}, nil
}

func (s *Server) queueAdd(r *http.Request, q queueRequest) (any, error) {
	if err := queueKey(q.Key); err != nil {
		return nil, err
	}
	if err := messageText(q.Text); err != nil {
		return nil, err
	}
	var target *agents.Agent
	if isACPKey(q.Key) {
		m := s.engine.acpManager()
		if m == nil {
			return nil, fail(http.StatusNotFound, "that agent is not running any more")
		}
		if _, ok := m.Snapshot(q.Key); !ok {
			return nil, fail(http.StatusNotFound, "that agent is not running any more")
		}
	} else {
		a, running := s.engine.Agent(q.Key)
		if !running {
			return nil, fail(http.StatusNotFound, "that agent is not running any more")
		}
		target = &a
	}
	// The engine types it later, so the same rule as a send applies now.
	if err := s.refuseCommand(r, target, q.Key, q.Text); err != nil {
		return nil, err
	}
	item, err := s.engine.queue.add(q.Key, q.Text)
	if err != nil {
		return nil, err
	}
	logAction(r, "queued", q.Key, fmt.Sprintf("%s, %d characters", item.ID, len(q.Text)))
	s.changed()
	return s.queued(q.Key, map[string]any{"item": item}), nil
}

func (s *Server) queueRemove(r *http.Request, q queueRequest) (any, error) {
	if err := queueKey(q.Key); err != nil {
		return nil, err
	}
	if err := s.engine.queue.remove(q.Key, q.ID); err != nil {
		return nil, err
	}
	logAction(r, "removed queued", q.Key, q.ID)
	s.changed()
	return s.queued(q.Key, nil), nil
}

func (s *Server) queueEdit(r *http.Request, q queueRequest) (any, error) {
	if err := queueKey(q.Key); err != nil {
		return nil, err
	}
	if err := messageText(q.Text); err != nil {
		return nil, err
	}
	var target *agents.Agent
	if a, running := s.engine.Agent(q.Key); running {
		target = &a
	}
	if err := s.refuseCommand(r, target, q.Key, q.Text); err != nil {
		return nil, err
	}
	if err := s.engine.queue.edit(q.Key, q.ID, q.Text); err != nil {
		return nil, err
	}
	logAction(r, "edited queued", q.Key, fmt.Sprintf("%s, %d characters", q.ID, len(q.Text)))
	s.changed()
	return s.queued(q.Key, nil), nil
}

func (s *Server) queueFirst(r *http.Request, q queueRequest) (any, error) {
	if err := queueKey(q.Key); err != nil {
		return nil, err
	}
	if err := s.engine.queue.first(q.Key, q.ID); err != nil {
		return nil, err
	}
	logAction(r, "moved queued to the front", q.Key, q.ID)
	s.changed()
	return s.queued(q.Key, nil), nil
}

// queuePull takes a waiting message (the newest, without an id) back into
// the chat's draft.
func (s *Server) queuePull(r *http.Request, q queueRequest) (any, error) {
	if err := queueKey(q.Key); err != nil {
		return nil, err
	}
	text, err := s.engine.queue.pull(q.Key, q.ID)
	if err != nil {
		return nil, err
	}
	logAction(r, "took back queued", q.Key, fmt.Sprintf("%s, %d characters", q.ID, len(text)))
	s.changed()
	return s.queued(q.Key, map[string]any{"text": text}), nil
}

// queueCombine merges the waiting messages into one, sent next.
func (s *Server) queueCombine(r *http.Request, q queueRequest) (any, error) {
	if err := queueKey(q.Key); err != nil {
		return nil, err
	}
	item, n, err := s.engine.queue.combine(q.Key)
	if err != nil {
		return nil, err
	}
	logAction(r, "combined queued", q.Key, fmt.Sprintf("%d messages into %s", n, item.ID))
	s.changed()
	return s.queued(q.Key, map[string]any{"item": item}), nil
}

// queueImport takes in one chat's box as a page kept it in its own
// storage; the page forgets it only after this answers.
func (s *Server) queueImport(r *http.Request, q queueRequest) (any, error) {
	if err := boxKey(q.Key); err != nil {
		return nil, err
	}
	if s.bearer(r) {
		return nil, fail(http.StatusForbidden, "only the Agent Desk app moves its saved boxes in")
	}
	res, err := s.engine.queue.importBox(q.Key, q.Draft, q.Chips, q.Queue)
	if err != nil {
		return nil, err
	}
	logAction(r, "imported queued", q.Key, fmt.Sprintf("%d new, %d already taken in, draft %t", res.Queued, res.Known, res.Draft))
	s.changed()
	return map[string]any{"ok": true, "result": res}, nil
}

func (s *Server) draftGet(_ *http.Request, q queueRequest) (any, error) {
	if err := boxKey(q.Key); err != nil {
		return nil, err
	}
	d := s.engine.queue.draft(q.Key)
	if d.Chips == nil {
		d.Chips = []store.Chip{}
	}
	return d, nil
}

func (s *Server) draftSave(_ *http.Request, q queueRequest) (any, error) {
	if err := boxKey(q.Key); err != nil {
		return nil, err
	}
	if err := s.engine.queue.saveDraft(q.Key, q.Draft, q.Chips); err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, nil
}
