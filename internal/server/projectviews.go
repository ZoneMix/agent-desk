package server

import (
	"time"

	"agentdesk/internal/projects"
)

const summaryChars = 400

func clipText(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

func (e *Engine) threadViewLocked(p *projects.Project, t *projects.Thread) ThreadView {
	v := ThreadView{
		ID: t.ID, Title: t.Title, Agent: t.Agent, Model: t.Model, Effort: t.Effort, Parent: t.Parent,
		After: append([]string{}, t.After...), State: e.threadStateLocked(p, t), Prompt: clipText(t.Prompt, summaryChars),
		CreatedAt: t.CreatedAt.Format(time.RFC3339), Failed: t.Failed, Bypass: t.Bypass,
	}
	if v.After == nil {
		v.After = []string{}
	}
	if a := e.agentForRef(t.Ref); a != nil {
		v.Key = "agent:" + a.BlockID
		v.Helpers, v.Tasks = e.runningHelpersLocked(v.Key), e.runningTasksLocked(v.Key)
		sc := e.scripts[v.Key]
		v.Summary = clipText(lastSummary(sc), summaryChars)
		v.LastActivity = sc.LastTS
		if v.Model == "" {
			v.Model = sc.Meta.Model
		}
		if v.Effort == "" {
			v.Effort = sc.Meta.Effort
		}
	}
	if v.Key == "" && t.Ref.AgentSessionID != "" && !t.StartedAt.IsZero() {
		v.Key, v.Closed = closedKeyPrefix+p.ID+"/"+t.ID, true
	}
	if v.LastActivity == "" {
		v.LastActivity = v.CreatedAt
	}
	v.DepsDone, v.DepsTotal = e.depsDoneLocked(p, t)
	for _, other := range p.Threads {
		for _, dep := range other.After {
			if dep == t.ID && !other.Resolved {
				v.Unblocks++
			}
		}
	}
	return v
}

func (e *Engine) projectViewsLocked() []ProjectView {
	out := make([]ProjectView, 0, len(e.projects))
	for _, p := range e.projects {
		v := ProjectView{ID: p.ID, Name: p.Name, Dir: p.Dir, OrchState: "stopped", Icon: p.Icon, Threads: []ThreadView{}}
		if a := e.agentForRef(p.Orchestrator); a != nil {
			delete(e.orchLaunches, p.ID)
			v.Orchestrator = "agent:" + a.BlockID
			v.OrchState = effectiveState(*a, e.scripts[v.Orchestrator])
			v.Helpers, v.Tasks = e.runningHelpersLocked(v.Orchestrator), e.runningTasksLocked(v.Orchestrator)
		} else if l := e.orchLaunches[p.ID]; l != nil {
			if l.active() {
				if l.needsTrust {
					v.OrchState = "needs_trust"
					v.OrchTrustDir = l.trustDir
				} else {
					v.OrchState = "starting"
				}
			} else if l.err != "" {
				v.OrchError = l.err
			}
		}
		for _, t := range p.Threads {
			tv := e.threadViewLocked(p, t)
			v.Helpers, v.Tasks = v.Helpers+tv.Helpers, v.Tasks+tv.Tasks
			v.Threads = append(v.Threads, tv)
		}
		out = append(out, v)
	}
	return out
}

// memberships maps an agent's chat key to its project role, so the sidebar
// can group project agents under their project.
func (e *Engine) membershipsLocked() map[string][3]string {
	m := map[string][3]string{}
	for _, p := range e.projects {
		if a := e.agentForRef(p.Orchestrator); a != nil {
			m["agent:"+a.BlockID] = [3]string{p.ID, "", "orchestrator"}
		}
		for _, t := range p.Threads {
			if a := e.agentForRef(t.Ref); a != nil {
				m["agent:"+a.BlockID] = [3]string{p.ID, t.ID, "thread"}
			}
		}
	}
	return m
}

// recordEventsLocked notes threads that just finished, stopped, or started
// needing the user, for `adesk thread wait`.
func (e *Engine) recordEventsLocked() bool {
	added := false
	for _, p := range e.projects {
		for _, t := range p.Threads {
			state := e.threadStateLocked(p, t)
			key := p.ID + "/" + t.ID
			prev, seen := e.lastStates[key]
			e.lastStates[key] = state
			if !seen || prev == state {
				continue
			}
			switch state {
			case "done", "blocked", "stopped", "failed", "idle":
				if state == "idle" && prev != "working" {
					continue
				}
				e.seq++
				summary := ""
				if a := e.agentForRef(t.Ref); a != nil {
					summary = clipText(lastSummary(e.scripts["agent:"+a.BlockID]), summaryChars)
				}
				e.events = append(e.events, ThreadEvent{Seq: e.seq, Project: p.ID, Thread: t.ID, Title: t.Title, State: state, Summary: summary})
				added = true
			}
		}
	}
	if len(e.events) > maxEvents {
		e.events = e.events[len(e.events)-maxEvents:]
	}
	return added
}

// Wait returns a project's thread events after since, waiting up to
// timeout for one.
func (e *Engine) Wait(projectID string, since int, timeout time.Duration) ([]ThreadEvent, int) {
	deadline := time.Now().Add(timeout)
	for {
		e.mu.Lock()
		var out []ThreadEvent
		for _, ev := range e.events {
			if ev.Seq > since && ev.Project == projectID {
				out = append(out, ev)
			}
		}
		seq, ch := e.seq, e.eventCh
		e.mu.Unlock()
		if len(out) > 0 || time.Now().After(deadline) {
			return out, seq
		}
		select {
		case <-ch:
		case <-time.After(time.Until(deadline)):
		}
	}
}
