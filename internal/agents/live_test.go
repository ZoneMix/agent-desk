package agents

import (
	"os"
	"testing"
)

// loggedKeys logs each key the driver presses in a real pane.
type loggedKeys struct {
	paneKeys
	t *testing.T
}

func (k loggedKeys) press(data string) error {
	k.t.Logf("key %q", data)
	return k.paneKeys.press(data)
}

// TestLiveSessionOnly drives a real pane, to check a switch against Claude
// Code or Grok itself. It is skipped unless AGENTDESK_LIVE_BLOCK names a
// throwaway pane at its prompt, with AGENTDESK_LIVE_SESSION (its Rex
// session), AGENTDESK_LIVE_AGENT (claude or grok), and AGENTDESK_LIVE_MODEL
// or AGENTDESK_LIVE_EFFORT. Never point it at a pane in use. Compare the
// settings files' checksums before and after.
func TestLiveSessionOnly(t *testing.T) {
	block := os.Getenv("AGENTDESK_LIVE_BLOCK")
	if block == "" {
		t.Skip("set AGENTDESK_LIVE_BLOCK to a throwaway pane to run")
	}
	a := Agent{Agent: os.Getenv("AGENTDESK_LIVE_AGENT"), BlockID: block, SessionID: os.Getenv("AGENTDESK_LIVE_SESSION"), State: "idle", InPane: true}
	model, effort := os.Getenv("AGENTDESK_LIVE_MODEL"), os.Getenv("AGENTDESK_LIVE_EFFORT")
	if a.Agent == "claude" {
		if err := newPicker(loggedKeys{paneKeys{a}, t}).choose(model, effort); err != nil {
			t.Fatal(err)
		}
		return
	}
	if model != "" {
		if err := SetModel(a, model); err != nil {
			t.Fatalf("model %s: %v", model, err)
		}
	}
	if effort != "" {
		if err := SetEffort(a, effort); err != nil {
			t.Fatalf("effort %s: %v", effort, err)
		}
	}
}
