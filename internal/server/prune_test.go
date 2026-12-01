package server

import (
	"testing"
	"time"

	"agentdesk/internal/agents"
	"agentdesk/internal/screen"
)

// A chat that has gone leaves nothing behind in the engine's per-chat maps.
func TestReindexDropsGoneChats(t *testing.T) {
	env := newTestEnv(t)
	env.agent("block:a1")
	gone := env.agent("block:a2")
	e := env.eng
	e.mu.Lock()
	defer e.mu.Unlock()
	e.reindexLocked()
	e.modes[gone] = modeOverride{mode: "plan"}
	e.choices[gone] = choiceOverride{model: "claude-haiku-5-5"}
	e.suggests[gone] = suggestState{text: "next"}
	e.closing["block:a2"] = true
	e.agents = e.agents[:1]
	e.reindexLocked()
	_, path := e.paths[gone]
	_, script := e.scripts[gone]
	_, mode := e.modes[gone]
	_, choice := e.choices[gone]
	_, suggest := e.suggests[gone]
	if path || script || mode || choice || suggest || e.closing["block:a2"] {
		t.Errorf("kept a closed chat: path %v, transcript %v, mode %v, choice %v, suggestion %v, closing %v", path, script, mode, choice, suggest, e.closing["block:a2"])
	}
	if _, ok := e.paths["agent:block:a1"]; !ok {
		t.Error("dropped the chat that is still running")
	}
}

// Palettes of closed panes and sign-in links nobody opened are forgotten.
func TestStaleEntriesForgotten(t *testing.T) {
	env := newTestEnv(t)
	palettes.Lock()
	palettes.m["block:closed"] = cachedPalette{p: screen.Palette{}, at: time.Now().Add(-2 * paletteTTL)}
	palettes.Unlock()
	paletteFor(agents.Agent{BlockID: "block:a1", SessionID: "rex-session"})
	palettes.Lock()
	_, kept := palettes.m["block:closed"]
	palettes.Unlock()
	if kept {
		t.Error("kept the palette of a closed pane")
	}
	env.srv.mu.Lock()
	env.srv.nonces["expired"] = time.Now().Add(-time.Second)
	env.srv.mu.Unlock()
	env.srv.issueNonce()
	env.srv.mu.Lock()
	defer env.srv.mu.Unlock()
	if _, ok := env.srv.nonces["expired"]; ok || len(env.srv.nonces) != 1 {
		t.Errorf("nonces after issuing one: %v", env.srv.nonces)
	}
}
