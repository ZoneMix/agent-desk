package transcript

import (
	"regexp"
	"strings"
)

// Claude Code writes a slash command the person typed (a skill with its
// request, like "/deep-research compare the options") as tags that
// cleanUser strips. typedCommand gives it back as typed, so the request
// shows in the chat and Agent Desk can tell it arrived.
var (
	commandName = regexp.MustCompile(`(?s)<command-name>\s*(/[^<\s]+)\s*</command-name>`)
	commandArgs = regexp.MustCompile(`(?s)<command-args>(.*?)</command-args>`)
	// Settings Agent Desk itself sends from its model and effort chips: the
	// chat shows those in its header, not as messages.
	settingCommands = map[string]bool{"/model": true, "/effort": true}
)

// typedCommand is "/name args" for a command typed with a request, or "".
func typedCommand(text string) string {
	name := commandName.FindStringSubmatch(text)
	args := commandArgs.FindStringSubmatch(text)
	if name == nil || args == nil || settingCommands[name[1]] {
		return ""
	}
	request := strings.TrimSpace(args[1])
	if request == "" {
		return ""
	}
	return name[1] + " " + request
}
