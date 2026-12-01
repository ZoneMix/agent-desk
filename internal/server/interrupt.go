package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"agentdesk/internal/agents"
)

// Pressing Esc stops a Claude Code turn without any lifecycle hook, so the
// registry keeps saying "working" and sends are refused. The transcript does
// record the interrupt; when that record is newer than the registry's last
// update and nothing came after it, the agent is at its prompt again.

func registryFile(blockID string) string {
	return filepath.Join(StateDir(), "agents", strings.TrimPrefix(blockID, "block:")+".json")
}

func parseTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

// interruptedLocked lists working agents whose last transcript record is an
// interrupt newer than their registry state.
func (e *Engine) interruptedLocked() []agents.Agent {
	var out []agents.Agent
	for _, a := range e.agents {
		if a.Agent != "claude" || a.State != "working" {
			continue
		}
		t := e.scripts["agent:"+a.BlockID]
		at := parseTime(t.Meta.InterruptedAt)
		if at.IsZero() || t.LastTS != t.Meta.InterruptedAt || !at.After(parseTime(a.UpdatedAt)) {
			continue
		}
		out = append(out, a)
	}
	return out
}

// markIdle records in the registry that an interrupted agent is at its prompt.
func markIdle(a agents.Agent) error {
	path := registryFile(a.BlockID)
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	entry := map[string]any{}
	if err := json.Unmarshal(data, &entry); err != nil {
		return err
	}
	if entry["state"] != "working" {
		return nil // something newer already changed it
	}
	entry["state"] = "idle"
	entry["updated_at"] = time.Now().UTC().Format(time.RFC3339)
	out, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, out, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (e *Engine) settleInterrupted() {
	e.mu.Lock()
	list := e.interruptedLocked()
	e.mu.Unlock()
	for _, a := range list {
		if err := markIdle(a); err != nil {
			e.mu.Lock()
			e.agentErr = "Marking an interrupted agent idle: " + err.Error()
			e.mu.Unlock()
		}
	}
	if len(list) > 0 {
		e.Poke() // reload the registry so the new state shows and sends work
	}
}
