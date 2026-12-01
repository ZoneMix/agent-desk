package server

import (
	"net/http"
	"strings"

	"agentdesk/internal/contextuse"
)

// What fills a Claude chat's context, for the usage pop-over.
var overheads = contextuse.NewCache()

type contextView struct {
	Model      string             `json:"model"`
	Window     int                `json:"window"`
	Used       int                `json:"used"`
	Messages   int                `json:"messages"`
	Buffer     int                `json:"buffer"`
	Free       int                `json:"free"`
	Categories []contextuse.Item  `json:"categories"`
	Deferred   []contextuse.Item  `json:"deferred"`
	MCP        []contextuse.Entry `json:"mcp"`
	Memory     []contextuse.Entry `json:"memory"`
	Skills     []contextuse.Entry `json:"skills"`
	Estimated  bool               `json:"estimated"` // no status line yet, so the total is the fixed part alone
}

// contextTarget finds the folder, model and live token count of a Claude chat.
func (e *Engine) contextTarget(key string) (dir, model string, used, window int, ok bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, a := range e.agents {
		if "agent:"+a.BlockID != key || a.Agent != "claude" {
			continue
		}
		dir, model = a.Cwd, e.modelFor(key, e.scripts[key])
		if s, found := e.usage[a.AgentSessionID]; found && a.AgentSessionID != "" {
			used, window = s.ContextUsed, s.ContextSize
		}
		return dir, model, used, window, dir != ""
	}
	return "", "", 0, 0, false
}

// breakdown fits the chat's live total around the folder's fixed part.
func breakdown(o contextuse.Overhead, used, window int) contextView {
	v := contextView{Model: o.Model, Window: o.Window, Buffer: o.Buffer, Categories: o.Categories, Deferred: o.Deferred, MCP: o.MCP, Memory: o.Memory, Skills: o.Skills}
	if window > 0 {
		v.Window = window
	}
	fixed := o.Fixed()
	if used <= 0 {
		used, v.Estimated = fixed, true
	}
	v.Used = used
	v.Messages = max(0, used-fixed)
	v.Free = max(0, v.Window-used-v.Buffer)
	return v
}

func (s *Server) contextUse(r *http.Request, _ request) (any, error) {
	key := r.URL.Query().Get("key")
	dir, model, used, window, ok := s.engine.contextTarget(key)
	if !ok {
		if strings.HasPrefix(key, "agent:") {
			return nil, fail(http.StatusNotFound, "only running Claude chats report their context")
		}
		return nil, fail(http.StatusNotFound, "no such chat")
	}
	o, err := overheads.Get(dir, model)
	if err != nil {
		return nil, fail(http.StatusBadGateway, "could not read the context breakdown: "+err.Error())
	}
	return breakdown(o, used, window), nil
}

// modelOf is the model a chat is currently using.
func (e *Engine) modelOf(key string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.modelFor(key, e.scripts[key])
}
