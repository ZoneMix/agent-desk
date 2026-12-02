package server

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"agentdesk/internal/todos"
	"agentdesk/internal/transcript"
)

func cleanDir(dir string) string {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return ""
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		return filepath.Clean(real)
	}
	return filepath.Clean(dir)
}

func (s *Server) resolveAgentTodoChat(q todoRequest) (string, error) {
	if chat := strings.TrimSpace(q.Chat); chat != "" {
		if !validTodoChatKey(chat) {
			return "", fail(http.StatusBadRequest, "invalid chat key")
		}
		if isAgentKey(chat) {
			if a, ok := s.engine.freshRequests(chat); ok {
				return a.ArchiveKey(), nil
			}
		}
		return chat, nil
	}
	if q.Block != "" {
		if !blockID.MatchString(q.Block) {
			return "", fail(http.StatusBadRequest, "run adesk todo from an agent in a Rex pane (REX_BLOCK is not set)")
		}
		a, ok := s.engine.freshRequests("agent:" + q.Block)
		if !ok {
			return "", fail(http.StatusNotFound, "this pane is not an agent chat Agent Desk knows")
		}
		return a.ArchiveKey(), nil
	}
	if want := cleanDir(q.Cwd); want != "" {
		if m := s.engine.acpManager(); m != nil {
			var fallback string
			for _, snap := range m.List() {
				if cleanDir(snap.Cwd) == want {
					if !snap.Dormant {
						return snap.Key, nil
					}
					if fallback == "" {
						fallback = snap.Key
					}
				}
			}
			if fallback != "" {
				return fallback, nil
			}
		}
		return "", fail(http.StatusNotFound, "no live ACP chat in this folder")
	}
	return "", fail(http.StatusBadRequest, "run adesk todo from an agent in a Rex pane (REX_BLOCK is not set)")
}

// todoAgent is adesk's `todo` command and MCP server route: an agent reading
// and updating its own chat's requests, identified by chat key, Rex block, or
// live ACP session folder.
func (s *Server) todoAgent(r *http.Request, q todoRequest) (any, error) {
	if !s.bearer(r) {
		return nil, fail(http.StatusForbidden, agentOnly)
	}
	chat, err := s.resolveAgentTodoChat(q)
	if err != nil {
		return nil, err
	}
	tr := s.engine.requests.tracker
	now := time.Now()
	var it todos.Owned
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

func hookAgent(raw string) (string, bool) {
	if raw == "" {
		return "claude", true
	}
	switch raw {
	case "claude", transcript.AgyAgent, "grok":
		return raw, true
	default:
		return "", false
	}
}

// transcriptFor checks that path is a valid transcript for agent and session
// under that agent's standard transcript directory.
func transcriptFor(agent, path, session string) bool {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || session == "" {
		return false
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return false
	}
	switch agent {
	case transcript.AgyAgent:
		base := filepath.Base(path)
		logsDir := filepath.Join(home, ".gemini", "antigravity-cli", "brain", session, ".system_generated", "logs")
		return (base == "transcript_full.jsonl" || base == "transcript.jsonl") && filepath.Dir(path) == logsDir
	case "grok":
		sessionsDir := filepath.Join(home, ".grok", "sessions")
		return filepath.Base(path) == "chat_history.jsonl" &&
			filepath.Base(filepath.Dir(path)) == session &&
			filepath.Dir(filepath.Dir(filepath.Dir(path))) == sessionsDir
	default:
		projectsDir := filepath.Join(home, ".claude", "projects")
		return filepath.Base(path) == session+".jsonl" && filepath.Dir(filepath.Dir(path)) == projectsDir
	}
}

// todoHook answers Claude Code, Antigravity (agy), and Grok hooks through
// agentdesk-hook: context at session start and with each prompt, and the
// keep-working check when the agent stops.
func (s *Server) todoHook(r *http.Request, q todoRequest) (any, error) {
	if !s.bearer(r) {
		return nil, fail(http.StatusForbidden, agentOnly)
	}
	agent, ok := hookAgent(q.Agent)
	if !ok {
		return nil, fail(http.StatusBadRequest, "unsupported hook agent: "+q.Agent)
	}
	if !sessionID.MatchString(q.Session) || (q.Block != "" && !blockID.MatchString(q.Block)) {
		return nil, fail(http.StatusBadRequest, "bad session or block")
	}
	chat := "agent:" + q.Session
	if err := s.captureFromHook(chat, agent, q); err != nil {
		return nil, err
	}
	defer s.engine.publish()
	var out any
	var err error
	switch q.Event {
	case todos.EventSession:
		out = hookContext(agent, "SessionStart", s.engine.requests.tracker.Reminder(chat, todos.EventSession, q.Source, nil))
	case todos.EventPrompt:
		out, err = s.hookPrompt(chat, agent, q)
	case "stop":
		out, err = s.hookStop(chat, agent, q)
	default:
		return nil, fail(http.StatusBadRequest, "unknown hook event: "+q.Event)
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"output": out}, nil
}

func (s *Server) hookPrompt(chat, agent string, q todoRequest) (any, error) {
	tr := s.engine.requests.tracker
	text := hookPromptText(q.Prompt)
	// agy fires PreInvocation on every model step and on background/subagent
	// wakeups where lastUserInput repeats the previous prompt; skip when the
	// prompt is already the chat's newest request or a mid-turn empty step.
	if agent == transcript.AgyAgent && ((text != "" && tr.Newest(chat, text) != nil) || (q.InvocationNum > 1 && text == "")) {
		return hookEmpty(agent), nil
	}
	now := time.Now()
	var newest []int
	if text != "" {
		ids, err := tr.CapturePrompt(s.hookInfo(chat, agent, q), todos.Prompt{Text: text, TS: now.UTC().Format(time.RFC3339Nano)}, now)
		if err != nil {
			return nil, fail(http.StatusInternalServerError, err.Error())
		}
		newest = ids
	}
	if len(newest) == 0 && text != "" {
		newest = tr.Newest(chat, text)
	}
	return hookContext(agent, "UserPromptSubmit", tr.Reminder(chat, todos.EventPrompt, "", newest)), nil
}

func (s *Server) hookStop(chat, agent string, q todoRequest) (any, error) {
	if agent == transcript.AgyAgent {
		if q.FullyIdle != nil && !*q.FullyIdle {
			return hookEmpty(agent), nil
		}
		if q.TerminationReason != "" && q.TerminationReason != "NO_TOOL_CALL" {
			return hookEmpty(agent), nil
		}
	}
	d, err := s.engine.requests.tracker.Stop(chat, q.StopActive, time.Now())
	if err != nil {
		return nil, fail(http.StatusInternalServerError, err.Error())
	}
	if !d.Block {
		return hookEmpty(agent), nil
	}
	if agent == transcript.AgyAgent {
		return map[string]string{"decision": "continue", "reason": d.Reason}, nil
	}
	return map[string]string{"decision": "block", "reason": d.Reason}, nil
}

func hookEmpty(agent string) any {
	if agent == transcript.AgyAgent {
		return map[string]any{}
	}
	return nil
}

func hookContext(agent, event, text string) any {
	if text == "" {
		return hookEmpty(agent)
	}
	if agent == transcript.AgyAgent {
		return map[string]any{
			"injectSteps": []map[string]any{
				{"systemMessage": map[string]string{"systemMessage": text}},
			},
		}
	}
	return map[string]any{"hookSpecificOutput": map[string]string{"hookEventName": event, "additionalContext": text}}
}

func hookPromptText(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || strings.HasPrefix(s, "<") || strings.HasPrefix(s, "!") {
		return ""
	}
	if strings.HasPrefix(s, "/") {
		fields := strings.Fields(s)
		if len(fields) < 2 || fields[0] == "/model" || fields[0] == "/effort" {
			return ""
		}
	}
	return s
}

func (s *Server) hookInfo(chat, agent string, q todoRequest) todos.Info {
	info := todos.Info{Key: chat, Block: q.Block, Agent: agent, Cwd: q.Cwd}
	if prev, ok := s.engine.requests.tracker.Chat(chat); ok {
		info.Title = prev.Title
	}
	return info
}

// captureFromHook records the chat's latest messages from the transcript the
// hook names (the engine may not have seen the session yet).
func (s *Server) captureFromHook(chat, agent string, q todoRequest) error {
	path := q.Transcript
	if path != "" {
		if !transcriptFor(agent, path, q.Session) {
			return fail(http.StatusBadRequest, "that is not this session's transcript")
		}
	} else {
		path = transcript.PathFor(agent, q.Cwd, q.Session, "")
	}
	if path == "" {
		return nil
	}
	t, err := s.engine.reader.Read(path, agent)
	if err != nil {
		return fail(http.StatusInternalServerError, "could not read the transcript: "+err.Error())
	}
	if t.Missing {
		return nil
	}
	if _, err := s.engine.requests.tracker.Capture(s.hookInfo(chat, agent, q), promptsOf(t), time.Now()); err != nil {
		return fail(http.StatusInternalServerError, err.Error())
	}
	return nil
}
