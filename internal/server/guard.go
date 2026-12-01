package server

import (
	"net/http"
	"strings"
	"unicode"

	"agentdesk/internal/agents"
)

// Text that starts with / runs a slash command in the agent it is typed
// into, and ! a shell command (Claude Code's bash mode, Grok's shell). The
// bearer token is shared by every agent, so over it such text goes only to
// the caller's own chat; the person at the app (cookie) may send anything.

const (
	commandRefused = "text starting with / or ! runs a command in that agent; agents may send it only to their own chat"
	refusedPreview = 60
)

// startsCommand reports whether text, as the agentdesk CLI will type it,
// starts with / or !. The CLI drops control characters first (so
// "\x01/compact" arrives as "/compact"), and spaces and invisible format
// characters before the command don't stop the agent reading it.
func startsCommand(text string) bool {
	typed := strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\t' && r != '\n' || r == 0x7f {
			return -1
		}
		return r
	}, text)
	typed = strings.TrimLeftFunc(typed, func(r rune) bool { return unicode.IsSpace(r) || unicode.Is(unicode.Cf, r) })
	return strings.HasPrefix(typed, "/") || strings.HasPrefix(typed, "!")
}

// refuseCommand stops a bearer-token caller typing a command into another
// agent's chat, and logs the refusal. target is nil for a chat that does
// not exist yet (a new thread), which is never the caller's own.
func (s *Server) refuseCommand(r *http.Request, target *agents.Agent, key, text string) error {
	if !s.bearer(r) || !startsCommand(text) {
		return nil
	}
	if target != nil && callerIsAgent(r, *target) {
		return nil
	}
	logAction(r, "refused command text", key, clipText(strings.TrimSpace(text), refusedPreview))
	return fail(http.StatusForbidden, commandRefused)
}
