package server

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"

	"agentdesk/internal/agents"
	"agentdesk/internal/projects"
)

// Bypass permissions mode lets an agent run anything without asking. Agent
// Desk only turns it on when you ask from the UI, with this word confirmed;
// orchestrators and the adesk command cannot.
const (
	bypassConfirm = "bypass"
	bypassMode    = "bypassPermissions"
)

var bypassFlags = []string{"--permission-mode", bypassMode}

// agyBypassFlag starts Antigravity (agy) without asking before each tool.
const agyBypassFlag = "--dangerously-skip-permissions"

// agyModel is the default model agy starts on: Gemini 4 Neon at XHigh effort.
// The id carries the effort.
const agyModel = "gemini-4-neon-xhigh"

// newAgents are the agents a new session can start.
var newAgents = map[string]bool{"claude": true, "grok": true, "agy": true}

// restartPlan is how to start an agent again in bypass mode, resuming its
// conversation, and how to record the new pane if it belongs to a project.
type restartPlan struct {
	session string
	window  string
	argv    []string
	record  func(block string)
}

// bypass switches a running agent to bypass mode: in place when its session
// allows it (Claude started with the allow flag), otherwise by restarting it.
func (s *Server) bypass(r *http.Request, q request) (any, error) {
	if s.bearer(r) {
		return nil, fail(http.StatusForbidden, "bypass mode is switched on only from the Agent Desk app")
	}
	if isACPKey(q.Key) {
		return nil, fail(http.StatusBadRequest, acpBypassStartOnly)
	}
	if q.Confirm != bypassConfirm {
		return nil, fail(http.StatusBadRequest, "confirm bypass mode first")
	}
	a, err := s.agent(q.Key)
	if err != nil {
		return nil, err
	}
	if !a.Sendable() {
		return nil, fail(http.StatusConflict, "wait until the agent is at its prompt")
	}
	logAction(r, "bypass", q.Key, "")
	if a.Agent == "claude" {
		if mode, err := agents.SetMode(a, bypassMode); err == nil && mode == bypassMode {
			s.engine.SetMode(q.Key, mode)
			return map[string]any{"ok": true, "restarted": false}, nil
		}
	}
	plan, err := s.engine.bypassPlan(a)
	if err != nil {
		return nil, fail(http.StatusConflict, err.Error())
	}
	if err := agents.Stop(a); err != nil {
		return nil, fail(http.StatusConflict, "could not stop it to restart: "+err.Error())
	}
	block, err := agents.Launch(plan.session, plan.window, a.Cwd, plan.argv)
	if err != nil {
		return nil, fail(http.StatusConflict, "stopped it, but the restart failed ("+err.Error()+"). Its conversation is saved; open it again with: agentdesk open "+a.Cwd+" "+a.Agent+" --resume "+a.AgentSessionID)
	}
	plan.record(block)
	if a.Agent == "agy" {
		s.engine.SetMode("agent:"+block, bypassMode)
	}
	if err := s.engine.queue.rekey(q.Key, "agent:"+block); err != nil {
		s.engine.queue.recordProblem("Moving the queue to the restarted agent: " + err.Error())
	}
	s.engine.Poke()
	return map[string]any{"ok": true, "restarted": true, "key": "agent:" + block}, nil
}

func (e *Engine) bypassPlan(a agents.Agent) (restartPlan, error) {
	if a.AgentSessionID == "" {
		return restartPlan{}, errors.New("this agent has no saved session to resume")
	}
	session := a.Session
	if session == "" {
		session = filepath.Base(a.Cwd)
	}
	plan := restartPlan{session: session, window: a.Agent, record: func(string) {}}
	resume := []string{"--resume", a.AgentSessionID}
	if _, err := os.Stat(a.TranscriptPath); a.TranscriptPath == "" || err != nil {
		resume = nil // no conversation saved yet (nothing was sent), so start fresh
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if m, ok := e.membershipsLocked()["agent:"+a.BlockID]; ok {
		p := e.projectLocked(m[0])
		fresh := len(resume) == 0
		if m[2] == "orchestrator" {
			plan.window = "orchestrator"
			plan.argv = withBypass(append(orchestratorArgv(p), resume...))
			plan.record = func(block string) { e.recordOrchestrator(p.ID, block, fresh) }
			return plan, nil
		}
		t := p.Thread(m[1])
		plan.window = threadWindow(t)
		plan.argv = withBypass(append(threadArgv(p, t), resume...))
		plan.record = func(block string) { e.recordThread(p.ID, t.ID, block, fresh) }
		return plan, nil
	}
	plan.argv = withBypass(append([]string{a.Agent}, resume...))
	return plan, nil
}

func (e *Engine) recordOrchestrator(projectID, block string, fresh bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if p := e.projectLocked(projectID); p != nil {
		p.Orchestrator.BlockID, p.OrchestratorBypass = block, true
		if fresh {
			p.Orchestrator.AgentSessionID = ""
		}
		delete(e.orchLaunches, projectID)
		e.saveProjectsLocked()
	}
}

func (e *Engine) recordThread(projectID, threadID, block string, fresh bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if p := e.projectLocked(projectID); p != nil {
		if t := p.Thread(threadID); t != nil {
			t.Ref.BlockID, t.Bypass = block, true
			if fresh {
				t.Ref.AgentSessionID = ""
			}
			e.saveProjectsLocked()
		}
	}
}

// newArgv is the command for a new session started from the UI.
func newArgv(agent string, bypass bool) []string {
	argv := []string{agent}
	if agent == "agy" {
		argv = append(argv, "--model", agyModel)
		if bypass {
			argv = append(argv, agyBypassFlag)
		}
		return argv
	}
	if bypass {
		argv = append(argv, bypassFlags...)
	}
	return argv
}

func threadWindow(t *projects.Thread) string {
	w := projects.Slug(t.Title)
	if len(w) > windowChars {
		w = w[:windowChars]
	}
	return w
}

// withBypass adds the bypass flags unless argv already has them.
func withBypass(argv []string) []string {
	if len(argv) > 0 && argv[0] == "agy" {
		if slices.Contains(argv, agyBypassFlag) {
			return argv
		}
		return append(argv, agyBypassFlag)
	}
	for _, arg := range argv {
		if arg == bypassMode {
			return argv
		}
	}
	return append(argv, bypassFlags...)
}
