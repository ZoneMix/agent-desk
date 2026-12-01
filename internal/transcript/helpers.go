package transcript

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"agentdesk/internal/cache"
)

// Claude Code keeps each subagent (a "helper" a session starts) beside the
// session's transcript: <session>/subagents/agent-<id>.jsonl, plus a
// .meta.json with its description.
const (
	helperTailBytes = 64 << 10
	helperStale     = 20 * time.Minute // no handback and no writes this long: treat as stopped
	handbackTool    = "SubagentHandback"
	// HelperAgent is the agent kind to Read a helper's transcript with.
	HelperAgent = "claude-helper"
)

type Helper struct {
	ID          string    `json:"id"`
	Description string    `json:"description"`
	Type        string    `json:"type"`
	State       string    `json:"state"` // running, done or stopped
	Background  bool      `json:"background"`
	Started     time.Time `json:"started"`
	Active      time.Time `json:"active"`
	Path        string    `json:"-"`
}

type helperCache struct {
	mod time.Time
	h   Helper
}

// Helpers reads a session's subagents, newest first, rereading only files
// that changed.
type Helpers struct {
	mu    sync.Mutex
	files *cache.Bounded[helperCache]
}

func NewHelpers() *Helpers { return &Helpers{files: cache.New[helperCache](helperFiles)} }

// HelperDir is where a session's subagent transcripts live.
func HelperDir(transcriptPath string) string {
	return filepath.Join(strings.TrimSuffix(transcriptPath, ".jsonl"), "subagents")
}

func (hs *Helpers) List(transcriptPath string) []Helper {
	if transcriptPath == "" {
		return nil
	}
	dir := HelperDir(transcriptPath)
	paths, err := filepath.Glob(filepath.Join(dir, "agent-*.jsonl"))
	if err != nil || len(paths) == 0 {
		return nil
	}
	hs.mu.Lock()
	defer hs.mu.Unlock()
	out := make([]Helper, 0, len(paths))
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			continue // removed while listing
		}
		c, ok := hs.files.Get(p)
		if !ok || !c.mod.Equal(info.ModTime()) {
			c = helperCache{mod: info.ModTime(), h: readHelper(p, info.ModTime())}
			hs.files.Put(p, c)
		}
		h := c.h
		if h.State == "running" && time.Since(h.Active) > helperStale {
			h.State = "stopped"
		}
		out = append(out, h)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Active.After(out[j].Active) })
	return out
}

func readHelper(path string, mod time.Time) Helper {
	id := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(path), "agent-"), ".jsonl")
	h := Helper{ID: id, Active: mod, Started: mod, Path: path, State: "running"}
	var meta struct {
		Description  string `json:"description"`
		AgentType    string `json:"agentType"`
		RequestShape string `json:"requestShape"`
	}
	if data, err := os.ReadFile(strings.TrimSuffix(path, ".jsonl") + ".meta.json"); err == nil && json.Unmarshal(data, &meta) == nil {
		h.Description, h.Type, h.Background = meta.Description, meta.AgentType, meta.RequestShape == "background"
	}
	if first := firstTimestamp(path); !first.IsZero() {
		h.Started = first
	}
	if finished(path) {
		h.State = "done"
	}
	return h
}

func firstTimestamp(path string) time.Time {
	f, err := os.Open(path)
	if err != nil {
		return time.Time{}
	}
	defer f.Close()
	buf := make([]byte, 8<<10)
	n, _ := f.Read(buf) // a failed read leaves n at 0: no start time, so the file's own is kept
	for _, line := range strings.Split(string(buf[:n]), "\n") {
		var rec struct {
			Timestamp string `json:"timestamp"`
		}
		if json.Unmarshal([]byte(line), &rec) == nil && rec.Timestamp != "" {
			if t, err := time.Parse(time.RFC3339Nano, rec.Timestamp); err == nil {
				return t
			}
		}
	}
	return time.Time{}
}

// finished reports whether the helper's last turn ended: its last assistant
// record either ended the turn or handed back to the parent.
func finished(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return false
	}
	start := max(0, info.Size()-helperTailBytes)
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return false
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return false
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		var rec struct {
			Type    string `json:"type"`
			Message *struct {
				StopReason string          `json:"stop_reason"`
				Content    json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal([]byte(lines[i]), &rec) != nil || rec.Type != "assistant" || rec.Message == nil {
			continue
		}
		if rec.Message.StopReason == "end_turn" {
			return true
		}
		var blocks []struct {
			Type, Name string
		}
		_ = json.Unmarshal(rec.Message.Content, &blocks) // text-only content has no tool blocks
		for _, b := range blocks {
			if b.Type == "tool_use" && b.Name == handbackTool {
				return true
			}
		}
		return false
	}
	return false
}
