package ui

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestDraftsAndQueuesSurviveRestart(t *testing.T) {
	home := fakeHome(t)
	file := filepath.Join(home, ".local", "state", "agentdesk", "tui.json")
	busy := agent("b1", "alpha", "working")
	m := start(t, 120, 40, busy)
	press(m, "enter")
	paste(m, "queued one")
	press(m, "enter") // queued while the agent works
	paste(m, "my draft")
	// Another TUI saved a draft for a chat this one never showed.
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(`{"collapsed":[],"drafts":{"agent:other":"theirs"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	press(m, "tab") // to the list, where ctrl+c quits
	if !slices.ContainsFunc(run(press(m, "ctrl+c")...), isQuit) {
		t.Fatal("ctrl+c in the list did not quit")
	}

	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var saved struct {
		Drafts map[string]string   `json:"drafts"`
		Queues map[string][]string `json:"queues"`
	}
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"agent:b1": "my draft", "agent:other": "theirs"}
	if !maps.Equal(saved.Drafts, want) || !slices.Equal(saved.Queues["agent:b1"], []string{"queued one"}) {
		t.Fatalf("tui.json = %s", data)
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("tui.json mode = %o, want 600", perm)
	}

	m = start(t, 120, 40, busy)
	press(m, "enter")
	if got := composer(m); got != "my draft" {
		t.Errorf("draft after restart = %q", got)
	}
	if s := screenText(m); !strings.Contains(s, "Queued 1 queued one") {
		t.Errorf("queue after restart not shown:\n%s", s)
	}
}

func TestCollapsedSectionKeepsOpenChat(t *testing.T) {
	fakeHome(t)
	m := start(t, 120, 40, agent("b1", "alpha", "idle"), agent("b2", "beta", "idle"))
	press(m, "enter", "tab", "left", "enter") // open alpha, back to the list, collapse its section
	side := sidebarText(m)
	if !strings.Contains(side, "▸ Recent") || !strings.Contains(side, "alpha") || strings.Contains(side, "beta") {
		t.Fatalf("collapsed Recent should list only the open alpha:\n%s", side)
	}
	press(m, "ctrl+k")
	typeText(m, "beta")
	press(m, "enter")
	side = sidebarText(m)
	if !strings.Contains(side, "beta") || strings.Contains(side, "alpha") {
		t.Fatalf("collapsed Recent should follow the open chat to beta:\n%s", side)
	}
}

func isQuit(msg tea.Msg) bool {
	_, ok := msg.(tea.QuitMsg)
	return ok
}

// A chat that finished while its helpers run waits on them: it stays under
// Working, and a chat with none running is Done as before.
func TestWaitingOnHelpersStaysWorking(t *testing.T) {
	if !waitingOn("done", 2) || !waitingOn("idle", 1) || waitingOn("done", 0) || waitingOn("working", 3) || waitingOn("blocked", 1) {
		t.Fatal("waitingOn is wrong")
	}
	items := []Item{{Target: Target{"agent", "a"}, State: "waiting"}, {Target: Target{"agent", "b"}, State: "done"}}
	groups, _ := groupsOf(items, nil, false)
	for _, g := range groups {
		for _, it := range g.Items {
			want := map[string]string{"a": "Working", "b": "Recent"}[it.Target.ID]
			if g.Label != want {
				t.Errorf("%s is under %s, want %s", it.Target.ID, g.Label, want)
			}
		}
	}
}
