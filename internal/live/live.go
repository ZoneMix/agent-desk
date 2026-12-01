// Package live turns outside changes into messages: Rex's event stream (a
// pane closed, an agent's status changed) and file changes (the registry
// the hook writes, and transcripts as agents write them). No polling.
package live

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"

	"agentdesk/internal/store"
)

const restartDelay = 2 * time.Second

// RexEvent means something changed in Rex.
type RexEvent struct{}

// RegistryChanged means an agent reported a new state.
type RegistryChanged struct{}

// FileChanged means a watched transcript grew.
type FileChanged struct{ Path string }

// Err reports a watcher problem worth showing.
type Err struct{ Err error }

// Hub delivers events on C.
type Hub struct {
	C        chan any
	watcher  *fsnotify.Watcher
	registry string
	mu       sync.Mutex
	files    map[string]bool
}

func registryDir() string { return filepath.Join(store.StateDir(), "agents") }

// Start begins watching the registry and following Rex's events.
func Start(ctx context.Context, rexBin string) (*Hub, error) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	h := &Hub{C: make(chan any, 64), watcher: w, registry: registryDir(), files: map[string]bool{}}
	if err := os.MkdirAll(h.registry, 0o700); err == nil {
		_ = w.Add(h.registry) // without it, Rex events and the fallback refresh still work
	}
	go h.pumpFiles(ctx)
	go h.followRex(ctx, rexBin)
	return h, nil
}

func (h *Hub) send(v any) {
	select {
	case h.C <- v:
	default: // the UI is behind; it refreshes on the next event anyway
	}
}

// Watch sets the transcript files to follow (their folders are watched, so
// files that do not exist yet are seen when they appear).
func (h *Hub) Watch(paths []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	want := map[string]bool{}
	for _, p := range paths {
		if p != "" {
			want[filepath.Dir(p)] = true
		}
	}
	for dir := range h.files {
		if !want[dir] {
			_ = h.watcher.Remove(dir) // already gone is fine
			delete(h.files, dir)
		}
	}
	for dir := range want {
		if !h.files[dir] && h.watcher.Add(dir) == nil {
			h.files[dir] = true
		}
	}
}

func (h *Hub) pumpFiles(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-h.watcher.Events:
			if !ok {
				return
			}
			if filepath.Dir(ev.Name) == h.registry {
				h.send(RegistryChanged{})
			} else if ev.Has(fsnotify.Write) || ev.Has(fsnotify.Create) {
				h.send(FileChanged{Path: ev.Name})
			}
		case err, ok := <-h.watcher.Errors:
			if !ok {
				return
			}
			h.send(Err{Err: err})
		}
	}
}

type rexEvent struct {
	Type    string `json:"type"`
	Payload struct {
		Event *struct {
			Type    string `json:"type"`
			Payload struct {
				Name string `json:"name"`
			} `json:"payload"`
		} `json:"event"`
	} `json:"payload"`
}

var blockEvents = map[string]bool{
	"program_status_changed": true, "program_status_removed": true, "child_exited": true, "process_changed": true,
}

// relevant keeps only events that can change the agent list. Client events
// are left out: every rex command is a client, so reacting to them loops.
func relevant(line []byte) bool {
	var ev rexEvent
	if json.Unmarshal(line, &ev) != nil {
		return false
	}
	switch ev.Type {
	case "session_created", "session_destroyed":
		return true
	case "session_event":
		e := ev.Payload.Event
		if e == nil {
			return false
		}
		switch e.Type {
		case "block_created", "block_closed", "window_closed":
			return true
		case "block_event":
			return blockEvents[e.Payload.Name]
		}
	}
	return false
}

// followRex runs `rex events --all --json`, restarting it if it exits.
func (h *Hub) followRex(ctx context.Context, rexBin string) {
	for ctx.Err() == nil {
		cmd := exec.CommandContext(ctx, rexBin, "events", "--all", "--json")
		out, err := cmd.StdoutPipe()
		if err == nil && cmd.Start() == nil {
			sc := bufio.NewScanner(out)
			sc.Buffer(make([]byte, 64<<10), 4<<20)
			for sc.Scan() {
				if relevant(sc.Bytes()) {
					h.send(RexEvent{})
				}
			}
			_ = cmd.Wait() // exit status does not matter; it restarts below
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(restartDelay):
		}
	}
}
