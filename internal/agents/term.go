package agents

import (
	"encoding/json"
	"fmt"
)

// Size returns the agent's terminal size in columns and rows.
func Size(a Agent) (int, int, error) {
	args, err := json.Marshal(map[string]string{"block_id": a.BlockID})
	if err != nil {
		return 0, 0, err
	}
	out, err := run(RexBin(), []string{"api", "call", "-s", a.SessionID, "com.superlogical.terminal.size", "-"}, string(args))
	if err != nil {
		return 0, 0, err
	}
	var s struct {
		Columns int `json:"columns"`
		Rows    int `json:"rows"`
	}
	if err := json.Unmarshal(out, &s); err != nil {
		return 0, 0, fmt.Errorf("unreadable terminal size: %w", err)
	}
	return s.Columns, s.Rows, nil
}

// PanePID is the process ID of the program the agent's pane runs (the
// agent itself), as Rex reports it.
func PanePID(a Agent) (int, error) {
	args, err := json.Marshal(map[string]string{"block_id": a.BlockID})
	if err != nil {
		return 0, err
	}
	out, err := run(RexBin(), []string{"api", "call", "-s", a.SessionID, "com.superlogical.terminal.process", "-"}, string(args))
	if err != nil {
		return 0, err
	}
	var p struct {
		Child *struct {
			PID int `json:"pid"`
		} `json:"child"`
	}
	if err := json.Unmarshal(out, &p); err != nil {
		return 0, fmt.Errorf("unreadable process info: %w", err)
	}
	if p.Child == nil || p.Child.PID <= 0 {
		return 0, fmt.Errorf("%s runs no program", a.BlockID)
	}
	return p.Child.PID, nil
}

// Type writes text into the agent's terminal as if typed, escape sequences
// included (e.g. "\x1b[A" for up). Only the person at Agent Desk calls this.
func Type(a Agent, data string) error {
	args, err := json.Marshal(map[string]any{"block_id": a.BlockID, "args": map[string]string{"data": data}})
	if err != nil {
		return err
	}
	_, err = run(RexBin(), []string{"api", "call", "-s", a.SessionID, "com.superlogical.terminal.write", "-"}, string(args))
	return err
}

// CloseBlock closes one pane, such as a terminal Agent Desk opened.
func CloseBlock(session, block string) error {
	args, err := json.Marshal(map[string]string{"block_id": block})
	if err != nil {
		return err
	}
	_, err = run(RexBin(), []string{"api", "call", "-s", session, "block.close", "-"}, string(args))
	return err
}

// FormatVT returns the screen as escape sequences; with palette set it also
// carries the 256-colour palette (OSC 4) of the user's Rex theme.
func FormatVT(a Agent, palette bool) (string, error) {
	args, err := json.Marshal(map[string]any{"block_id": a.BlockID, "args": map[string]any{"format": "vt", "extra_palette": palette, "extra_cursor": true, "extra_modes": true}})
	if err != nil {
		return "", err
	}
	out, err := run(RexBin(), []string{"api", "call", "-s", a.SessionID, "com.superlogical.terminal.format", "-"}, string(args))
	if err != nil {
		return "", err
	}
	var r struct {
		Content string `json:"content"`
	}
	if err := json.Unmarshal(out, &r); err != nil {
		return "", fmt.Errorf("unreadable terminal content: %w", err)
	}
	return r.Content, nil
}

// Resize asks Rex to size the terminal (it applies when no other client owns it).
func Resize(a Agent, cols, rows int) error {
	args, err := json.Marshal(map[string]any{"block_id": a.BlockID, "args": map[string]int{"columns": cols, "rows": rows}})
	if err != nil {
		return err
	}
	_, err = run(RexBin(), []string{"api", "call", "-s", a.SessionID, "com.superlogical.terminal.resize", "-"}, string(args))
	return err
}
