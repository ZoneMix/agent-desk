// Agent Desk: every Claude Code and Grok agent running in Rex, in one tab
// that uses your Rex font, size, and theme.
package main

import (
	"context"
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"

	"agentdesk/internal/agents"
	"agentdesk/internal/live"
	"agentdesk/internal/ui"
)

func main() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hub, err := live.Start(ctx, agents.RexBin())
	if err != nil {
		fmt.Fprintln(os.Stderr, "agentdesk: could not watch for changes:", err)
		os.Exit(1)
	}
	if _, err := tea.NewProgram(ui.New(hub)).Run(); err != nil {
		fmt.Fprintln(os.Stderr, "agentdesk:", err)
		os.Exit(1)
	}
}
