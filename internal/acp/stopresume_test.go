package acp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A chat stopped while its agent is still starting again stays stopped.
func TestStopWinsOverAResumeInProgress(t *testing.T) {
	m := newTestManager(t, false, nil, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	snap, err := m.Create(ctx, "fake", t.TempDir(), false, "")
	if err != nil {
		t.Fatal(err)
	}
	m.Shutdown()

	// The agent says it has started, then waits for the go-ahead.
	started, goAhead := filepath.Join(t.TempDir(), "started"), filepath.Join(t.TempDir(), "go")
	script := `touch "$1"; until [ -f "$2" ]; do sleep 0.02; done; shift 2; exec "$@"`
	agent := m.providers["fake"].Argv
	again := NewManagerWithProviders(map[string]Provider{"fake": {Name: "fake", Argv: func(bypass bool) []string {
		return append([]string{"/bin/sh", "-c", script, "sh", started, goAhead}, agent(bypass)...)
	}}}, nil, nil)
	t.Cleanup(again.Shutdown)

	resumed := make(chan error, 1)
	go func() {
		_, err := again.GetOrResume(ctx, snap.Key)
		resumed <- err
	}()
	for _, err := os.Stat(started); err != nil; _, err = os.Stat(started) {
		if ctx.Err() != nil {
			t.Fatal("the agent never started")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := again.Stop(snap.Key); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if err := os.WriteFile(goAhead, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := <-resumed; !errors.Is(err, ErrNotFound) {
		t.Errorf("the message that was starting it got %v, want ErrNotFound", err)
	}
	if list := again.List(); len(list) != 0 {
		t.Errorf("the stopped chat is listed again: %+v", list)
	}
	if _, err := again.GetOrResume(ctx, snap.Key); !errors.Is(err, ErrNotFound) {
		t.Errorf("the next message got %v, want ErrNotFound", err)
	}
}

// Closing an agent takes a moment. A message sent meanwhile does not start it again.
func TestStoppingChatIsNotStartedAgain(t *testing.T) {
	m := newTestManager(t, false, nil, nil)
	agent := m.providers["fake"].Argv
	m.providers["fake"] = Provider{Name: "fake", Argv: func(bypass bool) []string {
		return append([]string{"/bin/sh", "-c", `"$@"; sleep 0.5`, "sh"}, agent(bypass)...) // slow to leave
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	snap, err := m.Create(ctx, "fake", t.TempDir(), false, "")
	if err != nil {
		t.Fatal(err)
	}
	stopped := make(chan error, 1)
	go func() { stopped <- m.Stop(snap.Key) }()
	for live := true; live; _, live = m.Get(snap.Key) {
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := m.GetOrResume(ctx, snap.Key); !errors.Is(err, ErrNotFound) {
		t.Errorf("a message during the stop got %v, want ErrNotFound", err)
	}
	if err := <-stopped; err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if list := m.List(); len(list) != 0 {
		t.Errorf("the stopped chat is listed again: %+v", list)
	}
}
