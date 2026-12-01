package server

import (
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"agentdesk/internal/todos"
)

// todoAgent is adesk's `todo` command: an agent reading and updating its own
// chat's requests. The chat is the pane the command runs in (REX_BLOCK), and
// must be a running agent; requests of other chats are out of reach.
func (s *Server) todoAgent(r *http.Request, q todoRequest) (any, error) {
	if !s.bearer(r) {
		return nil, fail(http.StatusForbidden, agentOnly)
	}
	if !blockID.MatchString(q.Block) {
		return nil, fail(http.StatusBadRequest, "run adesk todo from an agent in a Rex pane (REX_BLOCK is not set)")
	}
	a, ok := s.engine.freshRequests("agent:" + q.Block)
	if !ok {
		return nil, fail(http.StatusNotFound, "this pane is not an agent chat Agent Desk knows")
	}
	chat := a.ArchiveKey()
	tr := s.engine.requests.tracker
	now := time.Now()
	var it todos.Owned
	var err error
	switch q.Op {
	case "list":
		return s.chatRequests(chat), nil
	case "start", "done", "reopen", "note":
		status := map[string]string{"start": todos.Doing, "done": todos.Done, "reopen": todos.Open}[q.Op]
		if q.Op == "note" && (q.Note == nil || strings.TrimSpace(*q.Note) == "") {
			return nil, fail(http.StatusBadRequest, "say where it stands: adesk todo note ID \"...\"")
		}
		it, err = tr.Update(chat, q.ID, todos.Change{Status: status, Note: q.Note, By: todos.ByAgent}, now)
	case "add":
		text := ""
		if q.Text != nil {
			text = *q.Text
		}
		it, err = tr.Add(chat, q.Parent, text, todos.ByAgent, now)
	default:
		return nil, fail(http.StatusBadRequest, "unknown todo command: "+q.Op)
	}
	if err != nil {
		return nil, todoFail(err)
	}
	s.engine.publish()
	return map[string]any{"item": it}, nil
}

// transcriptFor checks that path is a Claude Code transcript for session:
// an absolute, clean path to <session>.jsonl in a folder of projects/.
func transcriptFor(path, session string) bool {
	return filepath.IsAbs(path) && filepath.Clean(path) == path && filepath.Base(path) == session+".jsonl" &&
		filepath.Base(filepath.Dir(filepath.Dir(path))) == "projects"
}

// todoHook answers Claude Code's hooks through agentdesk-hook: context at a
// session start (after a compaction too) and with each prompt, and the
// keep-working check when the agent stops. Output is the hook's JSON, or
// null for nothing to add.
func (s *Server) todoHook(r *http.Request, q todoRequest) (any, error) {
	if !s.bearer(r) {
		return nil, fail(http.StatusForbidden, agentOnly)
	}
	if !sessionID.MatchString(q.Session) || (q.Block != "" && !blockID.MatchString(q.Block)) {
		return nil, fail(http.StatusBadRequest, "bad session or block")
	}
	chat := "agent:" + q.Session
	if err := s.captureFromHook(chat, q); err != nil {
		return nil, err
	}
	defer s.engine.publish()
	tr := s.engine.requests.tracker
	var out any
	switch q.Event {
	case todos.EventSession:
		out = hookContext("SessionStart", tr.Reminder(chat, todos.EventSession, q.Source, nil))
	case todos.EventPrompt:
		out = hookContext("UserPromptSubmit", tr.Reminder(chat, todos.EventPrompt, "", tr.Newest(chat, q.Prompt)))
	case "stop":
		d, err := tr.Stop(chat, q.StopActive, time.Now())
		if err != nil {
			return nil, fail(http.StatusInternalServerError, err.Error())
		}
		if d.Block {
			out = map[string]string{"decision": "block", "reason": d.Reason}
		}
	default:
		return nil, fail(http.StatusBadRequest, "unknown hook event: "+q.Event)
	}
	return map[string]any{"output": out}, nil
}

func hookContext(event, text string) any {
	if text == "" {
		return nil
	}
	return map[string]any{"hookSpecificOutput": map[string]string{"hookEventName": event, "additionalContext": text}}
}

// captureFromHook records the chat's latest messages from the transcript the
// hook names (the engine may not have seen the session yet).
func (s *Server) captureFromHook(chat string, q todoRequest) error {
	if q.Transcript == "" {
		return nil
	}
	if !transcriptFor(q.Transcript, q.Session) {
		return fail(http.StatusBadRequest, "that is not this session's transcript")
	}
	t, err := s.engine.reader.Read(q.Transcript, "claude")
	if err != nil {
		return fail(http.StatusInternalServerError, "could not read the transcript: "+err.Error())
	}
	info := todos.Info{Key: chat, Block: q.Block, Agent: "claude", Cwd: q.Cwd}
	if prev, ok := s.engine.requests.tracker.Chat(chat); ok {
		info.Title = prev.Title
	}
	if _, err := s.engine.requests.tracker.Capture(info, promptsOf(t), time.Now()); err != nil {
		return fail(http.StatusInternalServerError, err.Error())
	}
	return nil
}
