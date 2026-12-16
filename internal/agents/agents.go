// Package agents lists the Claude Code and Grok agents running in Rex panes
// and performs the few writes Agent Desk allows, all through the agentdesk
// CLI (which refuses to type into a pane unless its agent is at its prompt).
package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const commandTimeout = 20 * time.Second

// Agent is one agent as `agentdesk list` reports it.
type Agent struct {
	Agent          string `json:"agent"`
	Project        string `json:"project"`
	Cwd            string `json:"cwd"`
	State          string `json:"state"`
	UpdatedAt      string `json:"updated_at"`
	Session        string `json:"session"`
	BlockID        string `json:"block_id"`
	SessionID      string `json:"session_id"`
	AgentSessionID string `json:"agent_session_id"`
	TranscriptPath string `json:"transcript_path"`
	InPane         bool   `json:"in_pane"`
	FrontDesk      bool   `json:"front_desk"`
}

// Sendable reports whether a message can be typed into the agent now.
func (a Agent) Sendable() bool {
	return a.InPane && (a.State == "idle" || a.State == "done")
}

func home() string {
	h, _ := os.UserHomeDir() // it fails only when $HOME is unset, and then there is no better guess
	return h
}

// RexBin is the rex CLI that matches the running Rex server.
func RexBin() string {
	dir := os.Getenv("REX_BIN_DIR")
	if dir == "" {
		dir = filepath.Join(home(), "Library/Application Support/com.superlogical.rex/RexServer/Versions/Current/Rex Server.app/Contents/MacOS")
	}
	return filepath.Join(dir, "rex")
}

func agentdeskBin() string { return filepath.Join(home(), ".local/bin/agentdesk") }

// envWithoutBlock drops REX_BLOCK so `agentdesk list` leaves out no pane.
func envWithoutBlock() []string {
	out := make([]string, 0, len(os.Environ()))
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "REX_BLOCK=") {
			out = append(out, kv)
		}
	}
	return out
}

func run(bin string, args []string, stdin string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = envWithoutBlock()
	cmd.Stdin = strings.NewReader(stdin)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = strings.TrimSpace(out.String())
		}
		if msg == "" {
			msg = err.Error()
		}
		return nil, errors.New(strings.TrimPrefix(msg, "Error: "))
	}
	return out.Bytes(), nil
}

// List returns every running agent.
func List() ([]Agent, error) {
	out, err := run(agentdeskBin(), []string{"list"}, "")
	if err != nil {
		return nil, err
	}
	var data struct {
		Agents json.RawMessage `json:"agents"`
	}
	if err := json.Unmarshal(out, &data); err != nil {
		return nil, fmt.Errorf("unreadable agent list: %w", err)
	}
	// An empty Lua table arrives as {}, not [].
	if len(data.Agents) == 0 || data.Agents[0] != '[' {
		return []Agent{}, nil
	}
	var list []Agent
	if err := json.Unmarshal(data.Agents, &list); err != nil {
		return nil, fmt.Errorf("unreadable agent list: %w", err)
	}
	return list, nil
}

// Send types text into the agent's prompt and presses Enter.
func Send(a Agent, text string) error {
	if picking(a) {
		return errPicking
	}
	return send(a, text)
}

func send(a Agent, text string) error {
	_, err := run(agentdeskBin(), []string{"send", a.BlockID, "-"}, text)
	return err
}

// Key presses one allowed key: shift+tab, escape, enter, up, down, or 1-9.
func Key(a Agent, key string) error {
	if picking(a) {
		return errPicking
	}
	_, err := run(agentdeskBin(), []string{"key", a.BlockID, key}, "")
	return err
}

// Stop closes the agent's pane.
func Stop(a Agent) error {
	_, err := run(agentdeskBin(), []string{"stop", a.BlockID}, "")
	return err
}

// Focus shows the agent's pane in Rex; shown is false when the app could not
// be switched (Remote Control off).
func Focus(a Agent) (shown bool, err error) {
	out, err := run(agentdeskBin(), []string{"focus", a.BlockID}, "")
	if err != nil {
		return false, err
	}
	var r struct {
		Shown bool `json:"shown"`
	}
	_ = json.Unmarshal(out, &r) // a missing field means not shown
	return r.Shown, nil
}

// Open starts agent ("claude", "grok" or "agy") in dir; resume, when set, continues
// that Claude session as a fork.
func Open(dir, agent, resume string) error {
	args := []string{"open", dir, agent}
	if resume != "" {
		args = append(args, "--resume", resume)
	}
	_, err := run(agentdeskBin(), args, "")
	return err
}

// NewSession asks in Rex's command palette for a folder and an agent.
func NewSession(projects []string) error {
	list, err := json.Marshal(projects)
	if err != nil {
		return err
	}
	args, err := json.Marshal(map[string]string{"projects": string(list)})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, RexBin(), "do", "agentdesk_new", "--args", string(args))
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%s", strings.TrimSpace(strings.TrimPrefix(string(out), "Error: ")))
	}
	return nil
}

// ClaudeSettings is passed to every Claude session Agent Desk starts: it
// writes summaries of its thinking into the transcript, so they can be
// shown. It applies to that session only.
const ClaudeSettings = `{"showThinkingSummaries":true}`

// withSessionSettings adds ClaudeSettings to a claude command that has no
// --settings of its own.
func withSessionSettings(argv []string) []string {
	if len(argv) == 0 || argv[0] != "claude" || slices.Contains(argv, "--settings") {
		return argv
	}
	return append([]string{"claude", "--settings", ClaudeSettings}, argv[1:]...)
}

// findSessionID returns the Rex session_id of an existing session labeled
// session (case-insensitive), or "" when none exists or rex list fails.
// Resolving by session_id avoids ambiguity when duplicate labels exist.
func findSessionID(session string) string {
	out, err := run(RexBin(), []string{"list", "--json"}, "")
	if err != nil {
		return ""
	}
	var list struct {
		Sessions []struct {
			SessionID string `json:"session_id"`
			Label     string `json:"label"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(out, &list); err != nil {
		return ""
	}
	for _, s := range list.Sessions {
		if strings.EqualFold(s.Label, session) && s.SessionID != "" {
			return s.SessionID
		}
	}
	return ""
}

// LaunchBlock starts argv in dir in a new tab of the Rex session labeled
// session (created when missing) and returns both session ID and block ID.
// argv is built by the caller from validated values only.
func LaunchBlock(session, window, dir string, argv []string) (string, string, error) {
	argv = withSessionSettings(argv)
	sid := findSessionID(session)
	var args []string
	if sid != "" {
		args = append([]string{"run", "-s", sid, "--json", "--focus=false", "--label", window, "--cwd", dir, "--"}, argv...)
	} else {
		args = append([]string{"new", "--json", "--cwd", dir, "--window", window, session, "--"}, argv...)
	}
	out, err := run(RexBin(), args, "")
	if err != nil {
		return "", "", err
	}
	var res struct {
		SessionID      string   `json:"session_id"`
		BlockIDs       []string `json:"block_ids"`
		InitialWindows []struct {
			BlockIDs []string `json:"block_ids"`
		} `json:"initial_windows"`
	}
	if err := json.Unmarshal(out, &res); err != nil {
		return "", "", fmt.Errorf("unreadable result from rex: %w", err)
	}
	if res.SessionID != "" {
		sid = res.SessionID
	}
	if len(res.BlockIDs) > 0 {
		return sid, res.BlockIDs[0], nil
	}
	if len(res.InitialWindows) > 0 && len(res.InitialWindows[0].BlockIDs) > 0 {
		return sid, res.InitialWindows[0].BlockIDs[0], nil
	}
	return "", "", errors.New("rex did not report the new pane")
}

// Launch starts argv in dir in a new tab of the Rex session labeled
// session (created when missing) and returns the new pane's block ID.
func Launch(session, window, dir string, argv []string) (string, error) {
	_, block, err := LaunchBlock(session, window, dir, argv)
	return block, err
}

// CaptureBlock returns plain unwrapped screen text for any Rex block, even
// before an agent registers in agentdesk's hook registry.
func CaptureBlock(sessionID, blockID string) (string, error) {
	out, err := run(RexBin(), []string{"capture", "-s", sessionID, "-b", blockID, "--trim", "--unwrap"}, "")
	return string(out), err
}

// CaptureHTML returns the agent's screen as Rex's styled HTML, which keeps
// the dim text that plain capture loses.
func CaptureHTML(a Agent) (string, error) {
	out, err := run(RexBin(), []string{"capture", "-s", a.SessionID, "-b", a.BlockID, "--format", "html"}, "")
	return string(out), err
}

// Capture returns the text on the agent's screen.
func Capture(a Agent) (string, error) {
	out, err := run(RexBin(), []string{"capture", "-s", a.SessionID, "-b", a.BlockID, "--trim", "--unwrap"}, "")
	return string(out), err
}
