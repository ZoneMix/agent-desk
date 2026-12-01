package server

import (
	"net/http"
	"strings"
	"time"

	"agentdesk/internal/projects"
	"agentdesk/internal/transcript"
	"agentdesk/internal/usage"
)

const usageRefresh = 5 * time.Second

type chatUsage struct {
	Key         string  `json:"key"`
	Title       string  `json:"title"`
	Agent       string  `json:"agent"`
	Tokens      int64   `json:"tokens"`
	ContextPct  *int    `json:"contextPct"`
	ContextSize int     `json:"contextSize"`
	CostUSD     float64 `json:"costUsd"`
	At          string  `json:"at"`
}

type projectUsage struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	Tokens int64   `json:"tokens"`
	Share  float64 `json:"share"` // the chat's share of the project's tokens, 0 to 1
}

// loadUsage rereads the status line reports.
func (e *Engine) loadUsage() {
	sessions, plan, err := usage.Load()
	e.mu.Lock()
	defer e.mu.Unlock()
	if err != nil {
		e.agentErr = "Reading usage: " + err.Error()
		return
	}
	e.usage, e.plan = sessions, plan
}

// contextPctLocked is an agent's context fill, when its status line reported one.
func (e *Engine) contextPctLocked(agentSessionID string) *int {
	if s, ok := e.usage[agentSessionID]; ok && s.ContextSize > 0 {
		pct := s.ContextPct
		return &pct
	}
	return nil
}

// usageFor gathers one chat's usage, its project's share, and the plan.
func (e *Engine) usageFor(key string) (map[string]any, bool) {
	e.mu.Lock()
	var cu chatUsage
	var path, agentKind, sessionID string
	found := false
	for _, a := range e.agents {
		if "agent:"+a.BlockID == key {
			found, path, agentKind, sessionID = true, e.paths[key], a.Agent, a.AgentSessionID
			cu = chatUsage{Key: key, Title: transcript.Title(e.scripts[key]), Agent: a.Agent}
		}
	}
	if !found && strings.HasPrefix(key, "desktop:") {
		found, path, agentKind = e.paths[key] != "", e.paths[key], "claude"
		cu = chatUsage{Key: key, Title: transcript.Title(e.scripts[key]), Agent: "claude"}
	}
	if s, ok := e.usage[sessionID]; ok && sessionID != "" {
		cu.ContextPct, cu.ContextSize, cu.CostUSD, cu.At = e.contextPctLocked(sessionID), s.ContextSize, s.CostUSD, s.At
	}
	members := e.membershipsLocked()
	var proj *projects.Project
	if m, ok := members[key]; ok {
		proj = e.projectLocked(m[0])
	}
	var projPaths []string
	if proj != nil {
		projPaths = e.projectPathsLocked(proj)
	}
	plan := e.plan
	e.mu.Unlock()
	if !found {
		return nil, false
	}
	if agentKind == "claude" {
		cu.Tokens, _ = e.tokens.Count(path) // an unreadable transcript just shows no total
	}
	out := map[string]any{"chat": cu, "project": nil, "plan": nil}
	if proj != nil {
		pu := projectUsage{ID: proj.ID, Name: proj.Name}
		for _, p := range projPaths {
			n, _ := e.tokens.Count(p) // as above
			pu.Tokens += n
		}
		if pu.Tokens > 0 {
			pu.Share = float64(cu.Tokens) / float64(pu.Tokens)
		}
		out["project"] = pu
	}
	if len(plan.Limits) > 0 {
		out["plan"] = plan
	}
	return out, true
}

// projectPathsLocked lists the transcripts of a project's Claude agents,
// running or not.
func (e *Engine) projectPathsLocked(p *projects.Project) []string {
	refs := []projects.Ref{p.Orchestrator}
	for _, t := range p.Threads {
		if t.Agent == "claude" {
			refs = append(refs, t.Ref)
		}
	}
	var out []string
	for _, r := range refs {
		if a := e.agentForRef(r); a != nil && e.paths["agent:"+a.BlockID] != "" {
			out = append(out, e.paths["agent:"+a.BlockID])
		} else if r.AgentSessionID != "" {
			out = append(out, transcript.PathFor("claude", p.Dir, r.AgentSessionID, ""))
		}
	}
	return out
}

func (s *Server) usage(r *http.Request, _ request) (any, error) {
	out, ok := s.engine.usageFor(r.URL.Query().Get("key"))
	if !ok {
		return nil, fail(http.StatusNotFound, "no such chat")
	}
	return out, nil
}
