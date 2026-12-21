package server

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"agentdesk/internal/agents"
	"agentdesk/internal/screen"
	"agentdesk/internal/transcript"
)

const (
	orchWatchInterval = 350 * time.Millisecond
	orchExitGrace     = 1200 * time.Millisecond
	orchKeyPause      = 80 * time.Millisecond
)

// orchLaunch tracks a freshly launched orchestrator Rex pane until its agent
// registers via agentdesk-hook, pauses on a folder trust check, or exits early.
type orchLaunch struct {
	blockID    string
	sessionID  string
	dir        string
	startedAt  time.Time
	needsTrust bool
	trustDir   string
	err        string
	done       bool
}

func (l *orchLaunch) active() bool {
	if l == nil || l.done {
		return false
	}
	return l.needsTrust || time.Since(l.startedAt) < startGrace
}

// hasSavedTranscript reports whether a saved session transcript exists on disk
// for agent in dir, so --resume is only passed when the CLI can actually resume.
func hasSavedTranscript(agent, dir, sessionID string) bool {
	if sessionID == "" || dir == "" {
		return false
	}
	path := transcript.PathFor(agent, dir, sessionID, "")
	if path == "" {
		return false
	}
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

// watchOrchLaunch monitors a newly launched orchestrator block until its agent
// registers, pauses on Claude Code's folder trust check, or exits.
func (e *Engine) watchOrchLaunch(projectID, sessionID, blockID, dir string) {
	if sessionID == "" || blockID == "" {
		return
	}
	tick := time.NewTicker(orchWatchInterval)
	defer tick.Stop()
	lastErrLine := ""
	started := time.Now()
	for {
		select {
		case <-e.stopCh:
			return
		case <-tick.C:
			if !e.stepOrchLaunch(projectID, sessionID, blockID, dir, started, &lastErrLine) {
				return
			}
		}
	}
}

func (e *Engine) stepOrchLaunch(projectID, sessionID, blockID, dir string, started time.Time, lastErrLine *string) bool {
	e.mu.Lock()
	p := e.projectLocked(projectID)
	l := e.orchLaunches[projectID]
	if p == nil || l == nil || l.blockID != blockID || l.done {
		e.mu.Unlock()
		return false
	}
	if e.agentForRef(p.Orchestrator) != nil {
		delete(e.orchLaunches, projectID)
		e.mu.Unlock()
		e.publish()
		return false
	}
	if !l.needsTrust && time.Since(l.startedAt) >= startGrace {
		l.done = true
		l.err = firstNonEmpty(*lastErrLine, "The orchestrator did not connect in time. Check Rex for details.")
		e.mu.Unlock()
		e.publish()
		return false
	}
	e.mu.Unlock()

	text, err := e.capturePendingBlock(sessionID, blockID)
	if err != nil {
		if time.Since(started) < orchExitGrace {
			return true
		}
		if e.pendingBlockGone(sessionID, blockID, err) {
			e.finishOrchLaunchError(projectID, blockID, firstNonEmpty(*lastErrLine, "The orchestrator exited before starting."))
			return false
		}
		return true
	}
	if errLine := extractLaunchError(text); errLine != "" {
		*lastErrLine = errLine
	}
	e.updateOrchTrustState(projectID, blockID, dir, screen.ParseTrustPrompt(text))
	return true
}

func (e *Engine) capturePendingBlock(sessionID, blockID string) (string, error) {
	if sessionID == "" || blockID == "" {
		return "", errors.New("missing block target")
	}
	return agents.CaptureBlock(sessionID, blockID)
}

func (e *Engine) pendingBlockGone(sessionID, blockID string, captureErr error) bool {
	if isRexGone(captureErr) {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return !e.termAlive(ctx, agents.Agent{SessionID: sessionID, BlockID: blockID})
}

// openBlockSession returns the ID of the Rex session labeled label that still
// has blockID open, or "" when there is none.
func (e *Engine) openBlockSession(label, blockID string) string {
	if blockID == "" {
		return ""
	}
	sessionID := agents.FindSessionID(label)
	if sessionID == "" {
		return ""
	}
	if _, err := e.capturePendingBlock(sessionID, blockID); err != nil && e.pendingBlockGone(sessionID, blockID, err) {
		return ""
	}
	return sessionID
}

func (e *Engine) finishOrchLaunchError(projectID, blockID, msg string) {
	e.mu.Lock()
	if l := e.orchLaunches[projectID]; l != nil && l.blockID == blockID && !l.done {
		l.done = true
		l.needsTrust = false
		l.err = msg
	}
	e.mu.Unlock()
	e.publish()
}

func (e *Engine) updateOrchTrustState(projectID, blockID, dir string, tp *screen.TrustPrompt) {
	changed := false
	e.mu.Lock()
	if l := e.orchLaunches[projectID]; l != nil && l.blockID == blockID && !l.done {
		if tp != nil {
			trustDir := firstNonEmpty(tp.Folder, dir)
			if !l.needsTrust || l.trustDir != trustDir {
				l.needsTrust = true
				l.trustDir = trustDir
				changed = true
			}
		} else if l.needsTrust {
			l.needsTrust = false
			l.startedAt = time.Now()
			changed = true
		}
	}
	e.mu.Unlock()
	if changed {
		e.publish()
	}
}

// TrustOrchestrator confirms Claude Code's folder trust prompt on a project's
// pending orchestrator pane after the user explicitly accepts in Agent Desk.
func (e *Engine) TrustOrchestrator(ctx context.Context, projectID string) error {
	e.mu.Lock()
	l := e.orchLaunches[projectID]
	if l == nil || l.done || l.sessionID == "" || l.blockID == "" {
		e.mu.Unlock()
		return errors.New("no orchestrator is waiting for folder trust")
	}
	sid, bid := l.sessionID, l.blockID
	e.mu.Unlock()

	text, err := e.capturePendingBlock(sid, bid)
	if err != nil {
		return errors.New("could not inspect the orchestrator pane: " + err.Error())
	}
	tp := screen.ParseTrustPrompt(text)
	if tp == nil {
		return errors.New("the folder trust prompt is no longer on screen")
	}
	target := agents.Agent{SessionID: sid, BlockID: bid}
	keys := tp.ConfirmKeys()
	for i, k := range keys {
		if err := e.typeTerm(ctx, target, k); err != nil {
			return err
		}
		if i+1 < len(keys) {
			time.Sleep(orchKeyPause)
		}
	}
	e.mu.Lock()
	if cur := e.orchLaunches[projectID]; cur != nil && cur.blockID == bid {
		cur.needsTrust = false
		cur.startedAt = time.Now()
	}
	e.mu.Unlock()
	e.publish()
	e.Poke()
	return nil
}

// CancelOrchestratorStart closes a pending orchestrator pane (such as one
// waiting at a folder trust prompt) and returns the project to stopped.
func (e *Engine) CancelOrchestratorStart(projectID string) error {
	e.mu.Lock()
	l := e.orchLaunches[projectID]
	if l == nil || l.done {
		delete(e.orchLaunches, projectID)
		e.mu.Unlock()
		e.publish()
		return nil
	}
	sid, bid := l.sessionID, l.blockID
	delete(e.orchLaunches, projectID)
	e.mu.Unlock()
	if sid != "" && bid != "" {
		_ = agents.CloseBlock(sid, bid)
	}
	e.publish()
	e.Poke()
	return nil
}

func extractLaunchError(text string) string {
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		lower := strings.ToLower(line)
		if strings.Contains(lower, "no conversation found") ||
			strings.HasPrefix(lower, "error:") ||
			strings.Contains(lower, "command not found") ||
			strings.Contains(lower, "unknown option") ||
			strings.Contains(lower, "invalid ") {
			return clipText(line, 200)
		}
	}
	return ""
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
