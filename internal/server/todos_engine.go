package server

import (
	"path/filepath"
	"slices"
	"sort"
	"time"

	"agentdesk/internal/agents"
	"agentdesk/internal/store"
	"agentdesk/internal/todos"
	"agentdesk/internal/transcript"
)

// Requests: every message the person sends in an agent chat is recorded as
// a request (internal/todos), read from the chat's transcript each time it
// grows, so a message typed in Rex and one sent from Agent Desk count alike.
type requestState struct {
	tracker *todos.Tracker
	sizes   map[string]int64 // the transcript size last captured, by chat key (under e.mu)
}

// reqCounts is a chat's request progress, as its header shows it.
type reqCounts = todos.Counts

func newRequestState() (*requestState, string) {
	tr := todos.Load(filepath.Join(store.StateDir(), "todos"), time.Now())
	msg := ""
	if err := tr.LoadError(); err != nil {
		msg = "Reading requests: " + err.Error()
	}
	return &requestState{tracker: tr, sizes: map[string]int64{}}, msg
}

// promptsOf is what the person sent in a transcript, in the order sent:
// messages at the prompt, and those typed while the agent was busy.
func promptsOf(t transcript.Transcript) []todos.Prompt {
	var out []todos.Prompt
	for _, m := range append(slices.Clone(t.Messages), t.Queued...) {
		if transcript.IsRequest(m) {
			out = append(out, todos.Prompt{ID: m.ID, Text: m.Text, TS: m.TS})
		}
	}
	// By time, not text: RFC 3339 drops trailing zeros, so text order can lie.
	// A message without a time (Grok's) keeps its place among the others.
	at := func(p todos.Prompt) time.Time { t, _ := time.Parse(time.RFC3339Nano, p.TS); return t }
	sort.SliceStable(out, func(i, j int) bool { return at(out[i]).Before(at(out[j])) })
	return out
}

// captureLocked records the new requests in an agent chat's transcript.
func (e *Engine) captureLocked(key string, t transcript.Transcript) {
	a := e.agentLocked(key)
	if a == nil || e.requests == nil || t.Size == 0 {
		return
	}
	chat := a.ArchiveKey()
	if t.Size == e.requests.sizes[chat] {
		return
	}
	info := todos.Info{Key: chat, Block: a.BlockID, Agent: a.Agent, Cwd: a.Cwd, Title: e.chatTitleLocked(*a, key, t)}
	if _, err := e.requests.tracker.Capture(info, promptsOf(t), time.Now()); err != nil {
		e.agentErr = "Recording requests: " + err.Error()
		return // the size stays unrecorded, so the next change tries again
	}
	e.requests.sizes[chat] = t.Size
}

// chatTitleLocked names an agent chat as the sidebar does.
func (e *Engine) chatTitleLocked(a agents.Agent, key string, t transcript.Transcript) string {
	if n := e.titles[a.ArchiveKey()]; n != "" {
		return n
	}
	if a.FrontDesk {
		return "Front Desk"
	}
	title := e.titleForLocked(a.Agent, a.AgentSessionID, key, t, a.Project)
	if m, ok := e.membershipsLocked()[key]; ok {
		title = e.memberTitleLocked(m[0], m[1], title)
	}
	return title
}

// requestCountLocked is an agent chat's progress for its header, or nil
// before its first request.
func (e *Engine) requestCountLocked(a agents.Agent) *reqCounts {
	if e.requests == nil {
		return nil
	}
	n, ok := e.requests.tracker.Count(a.ArchiveKey())
	if !ok || n.Total == 0 {
		return nil
	}
	return &n
}

// freshRequests rereads an agent chat's transcript, so a message sent a
// moment ago is on record before anyone asks about it.
func (e *Engine) freshRequests(key string) (agents.Agent, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	a := e.agentLocked(key)
	if a == nil {
		return agents.Agent{}, false
	}
	path := e.paths[key]
	if path == "" {
		path = transcript.PathFor(a.Agent, a.Cwd, a.AgentSessionID, a.TranscriptPath)
	}
	e.read(key, path, a.Agent)
	return *a, true
}

// liveKeyLocked is the engine key of the running agent behind a tracker
// chat key, or "".
func (e *Engine) liveKeyLocked(chat string) string {
	for _, a := range e.agents {
		if a.ArchiveKey() == chat {
			return "agent:" + a.BlockID
		}
	}
	return ""
}
