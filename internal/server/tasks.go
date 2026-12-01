package server

import (
	"net/http"
	"time"

	"agentdesk/internal/transcript"
)

// Background tasks are the shells, monitors and workflows a Claude chat
// runs in the background (its background helpers are helpers). The state
// carries how many run now; the list is fetched on demand. Read only:
// Agent Desk never stops them.
const (
	tasksShown       = 20  // finished tasks listed after the running ones
	taskCommandChars = 600 // a long script is clipped in the list
)

type taskView struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Command     string `json:"command"`
	Description string `json:"description"`
	State       string `json:"state"`
	Started     string `json:"started"`
	Ended       string `json:"ended,omitempty"`
}

// reindexTasksLocked rereads each Claude agent's tasks (only what its
// transcript gained since the last read).
func (e *Engine) reindexTasksLocked() {
	next := map[string][]transcript.Task{}
	for _, a := range e.agents {
		if a.Agent != "claude" {
			continue
		}
		key := "agent:" + a.BlockID
		if list := e.readTasksLocked(key); len(list) > 0 {
			next[key] = list
		}
	}
	e.tasks = next
}

// readTasksLocked reads one chat's tasks. An unreadable transcript keeps
// the last list; it is read again on its next change.
func (e *Engine) readTasksLocked(key string) []transcript.Task {
	if e.taskReader == nil {
		e.taskReader = transcript.NewTasks()
	}
	list, err := e.taskReader.List(e.paths[key], time.Now())
	if err != nil {
		return e.tasks[key]
	}
	return list
}

// runningTasksLocked counts a chat's tasks that run now.
func (e *Engine) runningTasksLocked(key string) int { return transcript.Running(e.tasks[key]) }

func viewTask(t transcript.Task) taskView {
	v := taskView{ID: t.ID, Kind: t.Kind, Command: clipText(t.Command, taskCommandChars), Description: t.Description,
		State: t.State, Started: t.Started.UTC().Format(time.RFC3339)}
	if !t.Ended.IsZero() {
		v.Ended = t.Ended.UTC().Format(time.RFC3339)
	}
	return v
}

// tasksFor lists a chat's background tasks (GET /api/tasks?key=K): every
// running one, then the newest finished ones.
func (s *Server) tasksFor(r *http.Request, _ request) (any, error) {
	key := r.URL.Query().Get("key")
	e := s.engine
	e.mu.Lock()
	list := append([]transcript.Task(nil), e.tasks[key]...)
	e.mu.Unlock()
	out := []taskView{}
	finished := 0
	for _, t := range list {
		if t.State != transcript.TaskRunning {
			if finished >= tasksShown {
				continue
			}
			finished++
		}
		out = append(out, viewTask(t))
	}
	return map[string]any{"tasks": out}, nil
}
