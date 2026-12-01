package transcript

import (
	"bufio"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Background tasks a Claude session runs besides its helpers: shells (Bash
// with run_in_background, or a command moved to the background), watchers
// (Monitor) and workflows (Workflow). Background helpers (Agent) are listed
// as helpers instead (see helpers.go).
//
// Claude Code records a start as the tool's result: toolUseResult has
// backgroundTaskId for a shell, taskId for a monitor or a workflow. An end
// is a <task-notification> naming the task and its status, queued mid-turn
// (a queue-operation record or a queued_command attachment) or sent as a
// turn of its own (a user record), or a TaskStop (KillShell before it)
// result. A notification can come before the start it ends, when the
// command finishes at once. A monitor's events are notifications without a
// status; it ends with a status, or by expiring.
const (
	TaskShell    = "shell"
	TaskMonitor  = "monitor"
	TaskWorkflow = "workflow"

	TaskRunning = "running"
	TaskDone    = "done"
	TaskFailed  = "failed"
	TaskStopped = "stopped"

	tasksKept        = 200                // finished tasks kept per session, newest
	endsKept         = 1000               // ends waiting for their start (most never match: helpers end this way too)
	monitorGrace     = time.Minute        // a monitor past its own time limit by this much has expired
	monitorExpiredAs = "[Monitor expired" // the event a monitor sends as it times out
)

// The tools whose calls can start or stop a task.
var taskTools = map[string]bool{"Bash": true, "Monitor": true, "Workflow": true, "TaskStop": true, "KillShell": true}

// Only lines with one of these can start or end a task; the rest are skipped unparsed.
var taskMarkers = []string{
	`"name":"Bash"`, `"name":"Monitor"`, `"name":"Workflow"`, `"name":"TaskStop"`, `"name":"KillShell"`,
	`backgroundTaskId`, `"taskId"`, `"task_id"`, `"shell_id"`, `"shellId"`, `<task-notification>`,
}

var (
	notifyBlock  = regexp.MustCompile(`(?s)<task-notification>(.*?)</task-notification>`)
	notifyID     = regexp.MustCompile(`<task-id>\s*([^<\s]+)\s*</task-id>`)
	notifyStatus = regexp.MustCompile(`<status>\s*([a-z_]+)\s*</status>`)
	notifyEvent  = regexp.MustCompile(`(?s)<event>(.*?)</event>`)
)

// How a notification's or a result's status reads; any other status (or
// none) is not an end.
var endStates = map[string]string{
	"completed": TaskDone, "expired": TaskDone,
	"failed": TaskFailed, "error": TaskFailed,
	"killed": TaskStopped, "stopped": TaskStopped, "cancelled": TaskStopped, "timeout": TaskStopped,
}

type Task struct {
	ID          string        `json:"id"`
	Kind        string        `json:"kind"`
	Command     string        `json:"command"`
	Description string        `json:"description"`
	State       string        `json:"state"`
	Started     time.Time     `json:"started"`
	Ended       time.Time     `json:"ended"`
	limit       time.Duration // a monitor's own time limit; 0 for none
}

// Tasks reads each session's background tasks, the whole file once, then
// only what was appended.
type Tasks struct {
	mu    sync.Mutex
	files map[string]*taskLog
}

type taskCall struct {
	name, command, description, stopID string
	at                                 time.Time
	limit                              time.Duration
}

type taskEnd struct {
	state string
	at    time.Time
}

type taskLog struct {
	offset int64
	calls  map[string]taskCall // tool calls waiting for their result, by tool use ID
	tasks  map[string]Task
	ends   map[string]taskEnd // ends seen before their start
}

func NewTasks() *Tasks { return &Tasks{files: map[string]*taskLog{}} }

func newTaskLog() *taskLog {
	return &taskLog{calls: map[string]taskCall{}, tasks: map[string]Task{}, ends: map[string]taskEnd{}}
}

// List returns the session's tasks, running ones first, then newest first.
// A missing file has none.
func (ts *Tasks) List(path string, now time.Time) ([]Task, error) {
	if path == "" {
		return nil, nil
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		delete(ts.files, path)
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	l := ts.files[path]
	if l == nil || info.Size() < l.offset {
		l = newTaskLog() // new, or rewritten shorter: read it all again
		ts.files[path] = l
	}
	var scanErr error
	if info.Size() > l.offset {
		scanErr = l.scan(path)
	}
	return l.list(now), scanErr
}

func (l *taskLog) list(now time.Time) []Task {
	out := make([]Task, 0, len(l.tasks))
	for _, t := range l.tasks {
		if t.State == TaskRunning && t.limit > 0 && now.Sub(t.Started) > t.limit+monitorGrace {
			t.State, t.Ended = TaskDone, t.Started.Add(t.limit)
		}
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool {
		if ri, rj := out[i].State == TaskRunning, out[j].State == TaskRunning; ri != rj {
			return ri
		}
		return out[i].Started.After(out[j].Started)
	})
	return out
}

// scan reads complete lines after the offset; a torn last line is read again next time.
func (l *taskLog) scan(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Seek(l.offset, 0); err != nil {
		return err
	}
	r := bufio.NewReaderSize(f, 1<<20)
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			l.trim()
			return nil
		}
		l.offset += int64(len(line))
		if len(line) <= maxLine && mayHoldTask(line) {
			l.read(line)
		}
	}
}

func mayHoldTask(line string) bool {
	if strings.HasPrefix(line, `{"type":"api-request`) {
		return false // a copy of what was sent to the model, not a record of its own
	}
	for _, m := range taskMarkers {
		if strings.Contains(line, m) {
			return true
		}
	}
	return false
}

type taskRecord struct {
	Type       string          `json:"type"`
	Timestamp  string          `json:"timestamp"`
	Content    json.RawMessage `json:"content"` // a queue-operation's text
	Attachment *struct {
		Type   string `json:"type"`
		Prompt string `json:"prompt"`
	} `json:"attachment"`
	Message *struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	Result json.RawMessage `json:"toolUseResult"`
}

type taskBlock struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Text      string          `json:"text"`
	ToolUseID string          `json:"tool_use_id"`
	Input     json.RawMessage `json:"input"`
}

type taskInput struct {
	Command     string `json:"command"`
	Description string `json:"description"`
	TimeoutMs   int64  `json:"timeout_ms"`
	Persistent  bool   `json:"persistent"`
	TaskID      string `json:"task_id"`
	ShellID     string `json:"shell_id"`
}

type taskResult struct {
	BackgroundTaskID string `json:"backgroundTaskId"`
	TaskID           string `json:"taskId"`
	StoppedID        string `json:"task_id"`
	ShellID          string `json:"shell_id"`
	OutputShellID    string `json:"shellId"` // BashOutput, before TaskOutput
	Status           string `json:"status"`
	WorkflowName     string `json:"workflowName"`
	Summary          string `json:"summary"`
	TimeoutMs        int64  `json:"timeoutMs"`
	Persistent       bool   `json:"persistent"`
}

func (l *taskLog) read(line string) {
	var rec taskRecord
	if json.Unmarshal([]byte(line), &rec) != nil {
		return // a torn or foreign line
	}
	at := parseTime(rec.Timestamp)
	switch rec.Type {
	case "assistant":
		if rec.Message != nil {
			l.readCalls(rec.Message.Content, at)
		}
	case "user":
		if rec.Message != nil {
			l.readResult(rec.Message.Content, rec.Result, at)
			l.readNotices(textOf(rec.Message.Content), at)
		}
	case "queue-operation":
		var text string
		if json.Unmarshal(rec.Content, &text) == nil {
			l.readNotices(text, at)
		}
	case "attachment":
		if rec.Attachment != nil && rec.Attachment.Type == "queued_command" {
			l.readNotices(rec.Attachment.Prompt, at)
		}
	}
}

func parseTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

// textOf is a message's text: the string, or its text blocks joined.
func textOf(content json.RawMessage) string {
	var s string
	if json.Unmarshal(content, &s) == nil {
		return s
	}
	var blocks []taskBlock
	if json.Unmarshal(content, &blocks) != nil {
		return ""
	}
	var b strings.Builder
	for _, bl := range blocks {
		if bl.Type == "text" {
			b.WriteString(bl.Text)
		}
	}
	return b.String()
}

func (l *taskLog) readCalls(content json.RawMessage, at time.Time) {
	var blocks []taskBlock
	if json.Unmarshal(content, &blocks) != nil {
		return // text-only content has no tool calls
	}
	for _, b := range blocks {
		if b.Type != "tool_use" || !taskTools[b.Name] || b.ID == "" {
			continue
		}
		var in taskInput
		_ = json.Unmarshal(b.Input, &in) // a call without the usual input still counts; its fields stay empty
		c := taskCall{name: b.Name, command: in.Command, description: in.Description, stopID: in.TaskID, at: at}
		if in.ShellID != "" {
			c.stopID = in.ShellID
		}
		if b.Name == "Monitor" && !in.Persistent && in.TimeoutMs > 0 {
			c.limit = time.Duration(in.TimeoutMs) * time.Millisecond
		}
		l.calls[b.ID] = c
	}
}

// readResult reads a tool result: a task starting, or one stopped.
func (l *taskLog) readResult(content, result json.RawMessage, at time.Time) {
	var blocks []taskBlock
	if json.Unmarshal(content, &blocks) != nil {
		return
	}
	id := ""
	for _, b := range blocks {
		if b.Type == "tool_result" {
			id = b.ToolUseID
			break
		}
	}
	call, known := l.calls[id]
	if id == "" {
		return
	}
	delete(l.calls, id)
	var res taskResult
	if len(result) == 0 || result[0] != '{' || json.Unmarshal(result, &res) != nil {
		return // an error text, or no structured result
	}
	switch {
	case res.BackgroundTaskID != "":
		l.start(Task{ID: res.BackgroundTaskID, Kind: TaskShell, Command: call.command, Description: call.description, Started: startOf(call, at)})
	case known && call.name == "Monitor" && res.TaskID != "":
		limit := call.limit
		if res.Persistent {
			limit = 0
		} else if res.TimeoutMs > 0 {
			limit = time.Duration(res.TimeoutMs) * time.Millisecond
		}
		l.start(Task{ID: res.TaskID, Kind: TaskMonitor, Command: call.command, Description: call.description, Started: startOf(call, at), limit: limit})
	case known && call.name == "Workflow" && res.TaskID != "":
		l.start(Task{ID: res.TaskID, Kind: TaskWorkflow, Command: res.WorkflowName, Description: firstOf(res.Summary, res.WorkflowName), Started: startOf(call, at)})
	case known && (call.name == "TaskStop" || call.name == "KillShell"):
		l.end(firstOf(res.StoppedID, res.ShellID, call.stopID), TaskStopped, at)
	case res.OutputShellID != "" && endStates[res.Status] != "":
		l.end(res.OutputShellID, endStates[res.Status], at)
	}
}

func startOf(c taskCall, at time.Time) time.Time {
	if !c.at.IsZero() {
		return c.at
	}
	return at
}

func firstOf(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}

// readNotices reads the task notifications in text.
func (l *taskLog) readNotices(text string, at time.Time) {
	if !strings.Contains(text, "<task-notification>") {
		return
	}
	for _, m := range notifyBlock.FindAllStringSubmatch(text, -1) {
		body := m[1]
		state := ""
		if s := notifyStatus.FindStringSubmatch(body); s != nil {
			state = endStates[s[1]]
		} else if e := notifyEvent.FindStringSubmatch(body); e != nil && strings.HasPrefix(strings.TrimSpace(e[1]), monitorExpiredAs) {
			state = TaskDone
		}
		if state == "" {
			continue // a monitor's event, or news that ends nothing
		}
		for _, id := range notifyID.FindAllStringSubmatch(body, -1) {
			l.end(id[1], state, at)
		}
	}
}

func (l *taskLog) start(t Task) {
	if _, seen := l.tasks[t.ID]; seen {
		return
	}
	t.State = TaskRunning
	if e, ok := l.ends[t.ID]; ok {
		t.State, t.Ended = e.state, e.at
		delete(l.ends, t.ID)
	}
	l.tasks[t.ID] = t
}

// end marks a task finished; the first end counts. An end before its
// start waits for it.
func (l *taskLog) end(id, state string, at time.Time) {
	if id == "" {
		return
	}
	t, ok := l.tasks[id]
	if !ok {
		if _, waiting := l.ends[id]; !waiting {
			if len(l.ends) >= endsKept {
				l.ends = map[string]taskEnd{} // a long session's unmatched ends: start over rather than grow
			}
			l.ends[id] = taskEnd{state: state, at: at}
		}
		return
	}
	if t.State != TaskRunning {
		return
	}
	t.State, t.Ended = state, at
	l.tasks[id] = t
}

// trim keeps every running task and the newest finished ones.
func (l *taskLog) trim() {
	if len(l.tasks) <= tasksKept {
		return
	}
	var done []Task
	for _, t := range l.tasks {
		if t.State != TaskRunning {
			done = append(done, t)
		}
	}
	sort.Slice(done, func(i, j int) bool { return done[i].Started.After(done[j].Started) })
	for _, t := range done[min(len(done), tasksKept):] {
		delete(l.tasks, t.ID)
	}
}

// Running counts the tasks still running.
func Running(tasks []Task) int {
	n := 0
	for _, t := range tasks {
		if t.State == TaskRunning {
			n++
		}
	}
	return n
}
