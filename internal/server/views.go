package server

import (
	"time"

	"agentdesk/internal/acp"
	"agentdesk/internal/agents"
	"agentdesk/internal/desktop"
	"agentdesk/internal/screen"
	"agentdesk/internal/store"
	"agentdesk/internal/transcript"
)

const previewChars = 90

// ChatView is one sidebar entry: a Rex agent or a Claude Desktop session.
type ChatView struct {
	Key          string            `json:"key"`
	Kind         string            `json:"kind"`
	Agent        string            `json:"agent"`
	Title        string            `json:"title"`
	Project      string            `json:"project"`
	Cwd          string            `json:"cwd"`
	Session      string            `json:"session,omitempty"`
	State        string            `json:"state"`
	InPane       bool              `json:"inPane"`
	FrontDesk    bool              `json:"frontDesk"`
	LastActivity string            `json:"lastActivity"`
	Model        string            `json:"model"`
	Effort       string            `json:"effort"`
	Mode         string            `json:"mode"`
	Preview      string            `json:"preview"`
	Archived     bool              `json:"archived"`
	Size         int64             `json:"size"`
	Prompt       *PromptView       `json:"prompt,omitempty"`
	ProjectID    string            `json:"projectId,omitempty"`
	ThreadID     string            `json:"threadId,omitempty"`
	Role         string            `json:"role,omitempty"`
	ContextPct   *int              `json:"contextPct,omitempty"`
	Suggestion   string            `json:"suggestion,omitempty"` // Claude's suggested next prompt
	Helpers      int               `json:"helpers,omitempty"`    // subagents running now
	Queue        []store.QueueItem `json:"queue,omitempty"`      // messages waiting for the agent, oldest first
	Tasks        int               `json:"tasks,omitempty"`      // background shells, monitors and workflows running now
	Requests       *reqCounts         `json:"requests,omitempty"`   // the person's requests and their progress
	Transport      string             `json:"transport,omitempty"`
	Dormant        bool               `json:"dormant,omitempty"`
	WorktreeBranch string             `json:"worktreeBranch,omitempty"`
	ConfigOptions  []acp.ConfigOption `json:"configOptions,omitempty"`
}

type PromptView struct {
	Question string       `json:"question"`
	Options  []OptionView `json:"options"`
}

type OptionView struct {
	N        int    `json:"n"`
	Label    string `json:"label"`
	Selected bool   `json:"selected"`
}

type DiffView struct {
	Op   string `json:"op"`
	Text string `json:"text"`
}

type ToolView struct {
	Name    string     `json:"name"`
	Summary string     `json:"summary"`
	Diff    []DiffView `json:"diff,omitempty"`
	Input   string     `json:"input,omitempty"`
	Output  string     `json:"output,omitempty"`
	Failed  bool       `json:"failed,omitempty"`
	Images  []string   `json:"images,omitempty"` // served at /api/toolimages/<name>
	Added   int        `json:"added,omitempty"`
	Removed int        `json:"removed,omitempty"`
}

type QuestionView struct {
	Question string   `json:"question"`
	Options  []string `json:"options"`
}

type MessageView struct {
	Kind      string         `json:"kind"`
	Text      string         `json:"text,omitempty"`
	Images    int            `json:"images,omitempty"`
	From      string         `json:"from,omitempty"`
	Tools     []ToolView     `json:"tools,omitempty"`
	Questions []QuestionView `json:"questions,omitempty"`
	TS        string         `json:"ts,omitempty"`
}

func preview(t transcript.Transcript) string { return clipText(lastSummary(t), previewChars) }

// effectiveState fixes a stale "blocked": after the person answers a prompt
// no hook fires until the turn ends, but the transcript moves on.
func effectiveState(a agents.Agent, t transcript.Transcript) string {
	if a.State != "blocked" || t.LastTS == "" {
		return a.State
	}
	last, err1 := time.Parse(time.RFC3339Nano, t.LastTS)
	at, err2 := time.Parse(time.RFC3339Nano, a.UpdatedAt)
	if err1 == nil && err2 == nil && last.After(at) {
		return "working"
	}
	return a.State
}

func agentView(a agents.Agent, t transcript.Transcript, archived bool, p *screen.Prompt) ChatView {
	title := transcript.Title(t)
	if title == "" {
		title = a.Project
	}
	act, _ := agents.Activity(t.LastTS, a.UpdatedAt)
	v := ChatView{
		Key: "agent:" + a.BlockID, Kind: "agent", Agent: a.Agent, Title: title, Project: a.Project, Cwd: a.Cwd,
		Session: a.Session, State: effectiveState(a, t), InPane: a.InPane, FrontDesk: a.FrontDesk,
		LastActivity: act, Model: t.Meta.Model, Effort: t.Meta.Effort, Mode: t.Meta.Mode,
		Preview: preview(t), Archived: archived, Size: t.Size, Prompt: promptView(p),
	}
	if a.FrontDesk {
		v.Title = "Front Desk"
	}
	return v
}

func desktopView(s desktop.Session, t transcript.Transcript, archived bool) ChatView {
	title := transcript.Title(t)
	if title == "" {
		title = s.Project
	}
	return ChatView{
		Key: "desktop:" + s.ID, Kind: "desktop", Agent: "claude", Title: title, Project: s.Project, Cwd: s.Cwd,
		State: "desktop", LastActivity: s.Modified.UTC().Format(time.RFC3339), Model: t.Meta.Model,
		Effort: t.Meta.Effort, Preview: preview(t), Archived: archived, Size: t.Size,
	}
}

func promptView(p *screen.Prompt) *PromptView {
	if p == nil {
		return nil
	}
	v := &PromptView{Question: p.Question}
	for _, o := range p.Options {
		v.Options = append(v.Options, OptionView{N: o.N, Label: o.Label, Selected: o.Selected})
	}
	return v
}

func messagesView(msgs []transcript.Message) []MessageView {
	out := make([]MessageView, 0, len(msgs))
	for _, m := range msgs {
		v := MessageView{Kind: m.Kind, Text: m.Text, Images: m.Images, From: m.From, TS: m.TS}
		for _, t := range m.Tools {
			tv := ToolView{Name: t.Name, Summary: t.Summary, Input: t.Input, Output: t.Output, Failed: t.Failed, Images: t.Images, Added: t.Added, Removed: t.Removed}
			for _, d := range t.Diff {
				tv.Diff = append(tv.Diff, DiffView{Op: string(d.Op), Text: d.Text})
			}
			v.Tools = append(v.Tools, tv)
		}
		for _, q := range m.Questions {
			v.Questions = append(v.Questions, QuestionView{Question: q.Question, Options: q.Options})
		}
		out = append(out, v)
	}
	return out
}
