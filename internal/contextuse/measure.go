package contextuse

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const (
	measureTimeout = 90 * time.Second
	// The fixed part changes only when settings, MCP servers, memory files
	// or skills do, so a reading stays good for a while.
	keepFor = 10 * time.Minute
)

// env lets claude find its tools from an engine started with a short PATH,
// and keeps it from registering as an agent or reaching the engine.
func env() []string {
	home, _ := os.UserHomeDir() // empty only when $HOME is unset; PATH then falls back to the system dirs
	out := []string{"PATH=" + home + "/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:" + os.Getenv("PATH")}
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "REX_") || strings.HasPrefix(kv, "AGENTDESK_") || strings.HasPrefix(kv, "PATH=") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// Measure asks claude what a fresh session in dir starts with. It runs no
// model turn and saves no session.
func Measure(dir, model string) (Overhead, error) {
	ctx, cancel := context.WithTimeout(context.Background(), measureTimeout)
	defer cancel()
	args := []string{"-p", "/context", "--no-session-persistence", "--output-format", "json"}
	if model != "" {
		args = append(args, "--model", model)
	}
	cmd := exec.CommandContext(ctx, "claude", args...)
	cmd.Dir = dir
	cmd.Env = env()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return Overhead{}, fmt.Errorf("claude /context: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return FromJSON(out)
}

// Cache keeps one reading per folder and model, and runs at most one
// measurement for each at a time.
type Cache struct {
	mu      sync.Mutex
	entries map[string]cached
	running map[string]chan struct{}
	measure func(dir, model string) (Overhead, error)
}

type cached struct {
	o   Overhead
	err error
	at  time.Time
}

func NewCache() *Cache {
	return &Cache{entries: map[string]cached{}, running: map[string]chan struct{}{}, measure: Measure}
}

// Get returns a recent reading, measuring when there is none.
func (c *Cache) Get(dir, model string) (Overhead, error) {
	key := dir + "\x00" + model
	for {
		c.mu.Lock()
		if e, ok := c.entries[key]; ok && time.Since(e.at) < keepFor {
			c.mu.Unlock()
			return e.o, e.err
		}
		if wait, ok := c.running[key]; ok {
			c.mu.Unlock()
			<-wait
			continue // the other caller's reading is in the cache now
		}
		done := make(chan struct{})
		c.running[key] = done
		c.mu.Unlock()

		o, err := c.measure(dir, model)
		c.mu.Lock()
		for k, old := range c.entries {
			if time.Since(old.at) >= keepFor {
				delete(c.entries, k) // past keepFor it is measured again anyway
			}
		}
		c.entries[key] = cached{o: o, err: err, at: time.Now()}
		delete(c.running, key)
		c.mu.Unlock()
		close(done)
		return o, err
	}
}

// Cached returns a recent reading without measuring.
func (c *Cache) Cached(dir, model string) (Overhead, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[dir+"\x00"+model]
	if !ok || e.err != nil || time.Since(e.at) >= keepFor {
		return Overhead{}, false
	}
	return e.o, true
}
