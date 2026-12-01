// Package projects keeps Agent Desk's projects: a folder, an orchestrator
// agent that plans and delegates, and threads (worker agents) it starts.
package projects

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"agentdesk/internal/store"
)

const (
	DefaultMaxThreads = 4
	slugMax           = 32
)

var (
	Agents = map[string]bool{"claude": true, "grok": true}
	// ClaudeModels and GrokModels are the ids each CLI's model flag takes
	// (the same lists as the web UI's choices.js).
	ClaudeModels = map[string]bool{"opus": true, "sonnet": true, "haiku": true, "fable": true, "claude-opus-5-5": true, "claude-sonnet-5-5": true, "claude-haiku-5-5": true, "claude-fable-5-2": true, "claude-mythos-5-2": true}
	GrokModels   = map[string]bool{"grok-4.7": true, "grok-4.7-build-fast": true, "grok-4.6": true, "grok-4.5": true}
	Models       = union(ClaudeModels, GrokModels)
	Efforts      = map[string]bool{"low": true, "medium": true, "high": true, "xhigh": true, "max": true}
	nonSlug      = regexp.MustCompile(`[^a-z0-9]+`)
)

func union(sets ...map[string]bool) map[string]bool {
	out := map[string]bool{}
	for _, s := range sets {
		for k, v := range s {
			out[k] = v
		}
	}
	return out
}

// Ref ties a project member to its running agent.
type Ref struct {
	BlockID        string `json:"blockId,omitempty"`
	AgentSessionID string `json:"agentSessionId,omitempty"`
}

type Thread struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Agent     string    `json:"agent"`
	Model     string    `json:"model,omitempty"`
	Effort    string    `json:"effort,omitempty"`
	Parent    string    `json:"parent,omitempty"`
	After     []string  `json:"after,omitempty"`
	Prompt    string    `json:"prompt"`
	Ref       Ref       `json:"ref"`
	CreatedAt time.Time `json:"createdAt"`
	StartedAt time.Time `json:"startedAt,omitempty"`
	Delivered bool      `json:"delivered"`
	Ran       bool      `json:"ran"`              // the agent picked up its task
	Bypass    bool      `json:"bypass,omitempty"` // started or restarted in bypass permissions mode
	Resolved  bool      `json:"resolved"`
	Failed    string    `json:"failed,omitempty"`
	// Adopted is a chat that was moved into the project (dragged onto it),
	// not one the project launched. It keeps its own CLI and folder (Dir).
	Adopted bool   `json:"adopted,omitempty"`
	Dir     string `json:"dir,omitempty"`
}

// WorkDir is the folder a thread's agent runs in.
func (t *Thread) WorkDir(p *Project) string {
	if t.Dir != "" {
		return t.Dir
	}
	return p.Dir
}

// Remove takes a thread out of the project and drops it from the other
// threads' parent and wait lists, so none of them waits on it forever.
func (p *Project) Remove(id string) *Thread {
	var out *Thread
	kept := p.Threads[:0]
	for _, t := range p.Threads {
		if t.ID == id {
			out = t
			continue
		}
		if t.Parent == id {
			t.Parent = ""
		}
		after := t.After[:0]
		for _, a := range t.After {
			if a != id {
				after = append(after, a)
			}
		}
		t.After = after
		kept = append(kept, t)
	}
	p.Threads = kept
	return out
}

type Project struct {
	ID                 string `json:"id"`
	Name               string `json:"name"`
	Dir                string `json:"dir"`
	MaxThreads         int    `json:"maxThreads"`
	Orchestrator       Ref    `json:"orchestrator"`
	OrchestratorBypass bool   `json:"orchestratorBypass,omitempty"`
	BriefFile          string `json:"briefFile,omitempty"` // your brief for this project, given to its agents
	// SessionName is the name the project had before its first rename. Its
	// Rex session and agent names keep it, so running threads still find
	// their orchestrator.
	SessionName string `json:"sessionName,omitempty"`
	// The project's settings: the orchestrator's model and effort, and what
	// Claude threads start on when the orchestrator picks none. Empty means
	// Claude Code's own default (your settings.json).
	OrchestratorModel  string    `json:"orchestratorModel,omitempty"`
	OrchestratorEffort string    `json:"orchestratorEffort,omitempty"`
	ThreadModel        string    `json:"threadModel,omitempty"`
	ThreadEffort       string    `json:"threadEffort,omitempty"`
	Icon               string    `json:"icon,omitempty"` // shown beside its name (icon.go); empty is a folder
	Threads            []*Thread `json:"threads"`
	CreatedAt          time.Time `json:"createdAt"`
}

// Session is the name the project's Rex session runs under.
func (p *Project) Session() string {
	if p.SessionName != "" {
		return p.SessionName
	}
	return p.Name
}

// Slug is the project's short name, used for Rex sessions and agent names.
func (p *Project) Slug() string { return Slug(p.Session()) }

func Slug(s string) string {
	out := strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if len(out) > slugMax {
		out = strings.Trim(out[:slugMax], "-")
	}
	if out == "" {
		return "project"
	}
	return out
}

func (p *Project) Thread(id string) *Thread {
	for _, t := range p.Threads {
		if t.ID == id {
			return t
		}
	}
	return nil
}

func NewID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b) // crypto/rand does not fail on macOS
	return hex.EncodeToString(b)
}

func file() string { return filepath.Join(store.StateDir(), "projects.json") }

// Load reads every project; a missing file means none yet.
func Load() ([]*Project, error) {
	data, err := os.ReadFile(file())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var list []*Project
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, fmt.Errorf("could not read %s: %w", file(), err)
	}
	return list, nil
}

// Save writes every project atomically (mode 600).
func Save(list []*Project) error { return store.WriteJSON(file(), list) }

// Validate checks a new thread's choices against fixed lists, so text an
// orchestrator writes never becomes a command-line flag.
func Validate(t *Thread) error {
	switch {
	case !Agents[t.Agent]:
		return errors.New("agent must be claude or grok")
	case t.Model != "" && !Models[t.Model]:
		return fmt.Errorf("unknown model %q", t.Model)
	case t.Effort != "" && !Efforts[t.Effort]:
		return fmt.Errorf("unknown effort %q", t.Effort)
	case strings.TrimSpace(t.Title) == "":
		return errors.New("a thread needs a title")
	case strings.TrimSpace(t.Prompt) == "":
		return errors.New("a thread needs a task")
	}
	return nil
}
