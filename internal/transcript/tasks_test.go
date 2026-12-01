package transcript

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Made-up records in the shapes Claude Code writes.
func bashCall(id, command, desc string, at string) string {
	return `{"type":"assistant","timestamp":"` + at + `","message":{"content":[{"type":"tool_use","id":"` + id + `","name":"Bash","input":{"command":"` + command + `","description":"` + desc + `","run_in_background":true}}]}}`
}

func bgResult(toolID, taskID, at string) string {
	return `{"type":"user","timestamp":"` + at + `","message":{"content":[{"tool_use_id":"` + toolID + `","type":"tool_result","content":"Command running in background with ID: ` + taskID + `."}]},"toolUseResult":{"stdout":"","stderr":"","interrupted":false,"backgroundTaskId":"` + taskID + `"}}`
}

func notice(taskID, status, summary string) string {
	s := ""
	if status != "" {
		s = `<status>` + status + `</status>\n`
	}
	return `<task-notification>\n<task-id>` + taskID + `</task-id>\n` + s + `<summary>` + summary + `</summary>\n</task-notification>`
}

func queued(text, at string) string {
	return `{"type":"queue-operation","operation":"enqueue","timestamp":"` + at + `","content":"` + text + `"}`
}

func listTasks(t *testing.T, ts *Tasks, path string, now time.Time) map[string]Task {
	t.Helper()
	list, err := ts.List(path, now)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]Task{}
	for _, x := range list {
		out[x.ID] = x
	}
	return out
}

func TestTasksShellStartsAndEnds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	writeFile(t, path, strings.Join([]string{
		bashCall("tu1", "npm run dev", "Start the dev server", "2026-01-02T10:00:00Z"),
		bgResult("tu1", "b1", "2026-01-02T10:00:01Z"),
		bashCall("tu2", "go test ./...", "Run the tests", "2026-01-02T10:01:00Z"),
		bgResult("tu2", "b2", "2026-01-02T10:01:01Z"),
		// A foreground command, not a task.
		`{"type":"assistant","timestamp":"2026-01-02T10:02:00Z","message":{"content":[{"type":"tool_use","id":"tu3","name":"Bash","input":{"command":"ls"}}]}}`,
		`{"type":"user","timestamp":"2026-01-02T10:02:01Z","message":{"content":[{"tool_use_id":"tu3","type":"tool_result","content":"a b"}]},"toolUseResult":{"stdout":"a b","stderr":""}}`,
	}, "\n")+"\n")
	ts := NewTasks()
	now := time.Date(2026, 1, 2, 10, 5, 0, 0, time.UTC)
	got := listTasks(t, ts, path, now)
	if len(got) != 2 || got["b1"].State != TaskRunning || got["b2"].State != TaskRunning {
		t.Fatalf("two running shells, got %+v", got)
	}
	if b1 := got["b1"]; b1.Kind != TaskShell || b1.Command != "npm run dev" || b1.Description != "Start the dev server" || !b1.Started.Equal(time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("b1 = %+v", b1)
	}
	// The tests finish (a notification queued mid-turn); the server is stopped with TaskStop.
	appendFile(t, path, strings.Join([]string{
		queued(notice("b2", "completed", `Background command \"Run the tests\" completed (exit code 0)`), "2026-01-02T10:03:00Z"),
		`{"type":"assistant","timestamp":"2026-01-02T10:04:00Z","message":{"content":[{"type":"tool_use","id":"tu4","name":"TaskStop","input":{"task_id":"b1"}}]}}`,
		`{"type":"user","timestamp":"2026-01-02T10:04:01Z","message":{"content":[{"tool_use_id":"tu4","type":"tool_result","content":"stopped"}]},"toolUseResult":{"message":"Successfully stopped task: b1","task_id":"b1","task_type":"local_bash"}}`,
	}, "\n")+"\n")
	got = listTasks(t, ts, path, now)
	if got["b2"].State != TaskDone || !got["b2"].Ended.Equal(time.Date(2026, 1, 2, 10, 3, 0, 0, time.UTC)) {
		t.Fatalf("b2 should be done at 10:03, got %+v", got["b2"])
	}
	if got["b1"].State != TaskStopped {
		t.Fatalf("b1 should be stopped, got %+v", got["b1"])
	}
	if n := Running(mapValues(got)); n != 0 {
		t.Fatalf("running = %d, want 0", n)
	}
}

func mapValues(m map[string]Task) []Task {
	out := make([]Task, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

func TestTasksEndsInEveryShape(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	lines := []string{
		// Finished at once: the notification is written before the call itself.
		queued(notice("b1", "completed", "done"), "2026-01-02T10:00:00Z"),
		bashCall("tu1", "true", "Quick", "2026-01-02T10:00:00Z"),
		bgResult("tu1", "b1", "2026-01-02T10:00:01Z"),
		// Ends as a queued_command attachment.
		bashCall("tu2", "make", "Build", "2026-01-02T10:01:00Z"),
		bgResult("tu2", "b2", "2026-01-02T10:01:01Z"),
		`{"type":"attachment","timestamp":"2026-01-02T10:02:00Z","attachment":{"type":"queued_command","prompt":"` + notice("b2", "failed", "failed with exit code 1") + `","commandMode":"task-notification"}}`,
		// Ends as a user turn of its own, killed at its time limit.
		bashCall("tu3", "sleep 9999", "Wait", "2026-01-02T10:03:00Z"),
		bgResult("tu3", "b3", "2026-01-02T10:03:01Z"),
		`{"type":"user","timestamp":"2026-01-02T10:04:00Z","message":{"role":"user","content":"` + notice("b3", "killed", "was stopped") + `"}}`,
		// Two left over from a session that ended, in one notification.
		bashCall("tu4", "serve a", "A", "2026-01-02T10:05:00Z"),
		bgResult("tu4", "b4", "2026-01-02T10:05:01Z"),
		bashCall("tu5", "serve b", "B", "2026-01-02T10:05:00Z"),
		bgResult("tu5", "b5", "2026-01-02T10:05:01Z"),
		queued(`<task-notification>\n<task-id>b4</task-id>\n<task-id>b5</task-id>\n<task-id>__orphan_summary__:shell</task-id>\n<status>stopped</status>\n<summary>2 background shell command tasks didn't finish</summary>\n</task-notification>`, "2026-01-02T10:06:00Z"),
		// A copy sent to the model is not a record; it ends nothing.
		bashCall("tu6", "tail -f log", "Follow", "2026-01-02T10:07:00Z"),
		bgResult("tu6", "b6", "2026-01-02T10:07:01Z"),
		`{"type":"api-request-blob","message":{"role":"system","content":"` + notice("b6", "completed", "x") + `"}}`,
		`{"type":"attachment","timestamp":"2026-01-02T10:08:00Z","attachment":{"type":"prompt_snapshot","systemPrompt":"` + notice("b6", "completed", "x") + `"}}`,
		`a torn line {"type":`,
	}
	writeFile(t, path, strings.Join(lines, "\n")+"\n")
	got := listTasks(t, NewTasks(), path, time.Date(2026, 1, 2, 11, 0, 0, 0, time.UTC))
	want := map[string]string{"b1": TaskDone, "b2": TaskFailed, "b3": TaskStopped, "b4": TaskStopped, "b5": TaskStopped, "b6": TaskRunning}
	for id, state := range want {
		if got[id].State != state {
			t.Errorf("%s: state %q, want %q", id, got[id].State, state)
		}
	}
	if len(got) != len(want) {
		t.Errorf("got %d tasks, want %d: %+v", len(got), len(want), got)
	}
}

func TestTasksMonitorsAndWorkflows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	lines := []string{
		`{"type":"assistant","timestamp":"2026-01-02T10:00:00Z","message":{"content":[{"type":"tool_use","id":"m1","name":"Monitor","input":{"description":"Watch the build","command":"tail -f build.log","timeout_ms":600000}}]}}`,
		`{"type":"user","timestamp":"2026-01-02T10:00:01Z","message":{"content":[{"tool_use_id":"m1","type":"tool_result","content":"armed"}]},"toolUseResult":{"taskId":"w1","timeoutMs":600000,"persistent":false}}`,
		// An event keeps it running.
		queued(`<task-notification>\n<task-id>w1</task-id>\n<summary>Monitor event: \"Watch the build\"</summary>\n<event>step 3 of 9</event>\n</task-notification>`, "2026-01-02T10:01:00Z"),
		`{"type":"assistant","timestamp":"2026-01-02T10:00:00Z","message":{"content":[{"type":"tool_use","id":"m2","name":"Monitor","input":{"description":"Wait for files","command":"ls","timeout_ms":300000}}]}}`,
		`{"type":"user","timestamp":"2026-01-02T10:00:01Z","message":{"content":[{"tool_use_id":"m2","type":"tool_result","content":"armed"}]},"toolUseResult":{"taskId":"w2","timeoutMs":300000,"persistent":false}}`,
		queued(`<task-notification>\n<task-id>w2</task-id>\n<summary>Monitor event: \"Wait for files\"</summary>\n<event>[Monitor expired after 5m with no events delivered.]</event>\n</task-notification>`, "2026-01-02T10:05:00Z"),
		`{"type":"assistant","timestamp":"2026-01-02T10:00:00Z","message":{"content":[{"type":"tool_use","id":"m3","name":"Monitor","input":{"description":"Forever","command":"watch","persistent":true}}]}}`,
		`{"type":"user","timestamp":"2026-01-02T10:00:01Z","message":{"content":[{"tool_use_id":"m3","type":"tool_result","content":"armed"}]},"toolUseResult":{"taskId":"w3","persistent":true}}`,
		`{"type":"assistant","timestamp":"2026-01-02T10:00:00Z","message":{"content":[{"type":"tool_use","id":"f1","name":"Workflow","input":{"script":"export const meta = {}"}}]}}`,
		`{"type":"user","timestamp":"2026-01-02T10:00:01Z","message":{"content":[{"tool_use_id":"f1","type":"tool_result","content":"launched"}]},"toolUseResult":{"status":"async_launched","taskId":"wf1","taskType":"local_workflow","workflowName":"review","summary":"Review the diff"}}`,
		// A helper in the background is a helper, not a task; a todo list's taskId is not one either.
		`{"type":"assistant","timestamp":"2026-01-02T10:00:00Z","message":{"content":[{"type":"tool_use","id":"a1","name":"Agent","input":{"description":"Research","run_in_background":true}}]}}`,
		`{"type":"user","timestamp":"2026-01-02T10:00:01Z","message":{"content":[{"tool_use_id":"a1","type":"tool_result","content":"launched"}]},"toolUseResult":{"isAsync":true,"status":"async_launched","agentId":"ag1"}}`,
		`{"type":"assistant","timestamp":"2026-01-02T10:00:00Z","message":{"content":[{"type":"tool_use","id":"t1","name":"TaskUpdate","input":{"taskId":"3"}}]}}`,
		`{"type":"user","timestamp":"2026-01-02T10:00:01Z","message":{"content":[{"tool_use_id":"t1","type":"tool_result","content":"ok"}]},"toolUseResult":{"taskId":"3","success":true}}`,
	}
	writeFile(t, path, strings.Join(lines, "\n")+"\n")
	ts := NewTasks()
	got := listTasks(t, ts, path, time.Date(2026, 1, 2, 10, 6, 0, 0, time.UTC))
	if len(got) != 4 {
		t.Fatalf("want w1, w2, w3, wf1; got %+v", got)
	}
	if w1 := got["w1"]; w1.State != TaskRunning || w1.Kind != TaskMonitor || w1.Description != "Watch the build" || w1.Command != "tail -f build.log" {
		t.Fatalf("w1 = %+v", w1)
	}
	if got["w2"].State != TaskDone {
		t.Fatalf("an expired monitor is done: %+v", got["w2"])
	}
	if wf := got["wf1"]; wf.Kind != TaskWorkflow || wf.Description != "Review the diff" || wf.Command != "review" || wf.State != TaskRunning {
		t.Fatalf("wf1 = %+v", wf)
	}
	// Long past its time limit with no word, a monitor has expired; a persistent one keeps going.
	later := listTasks(t, ts, path, time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC))
	if later["w1"].State != TaskDone || later["w3"].State != TaskRunning {
		t.Fatalf("w1 expired and w3 running, got %+v and %+v", later["w1"], later["w3"])
	}
}

func TestTasksListOrderAndMissingFile(t *testing.T) {
	dir := t.TempDir()
	ts := NewTasks()
	if got, err := ts.List(filepath.Join(dir, "none.jsonl"), time.Now()); err != nil || got != nil {
		t.Fatalf("a missing file has no tasks: %v %v", got, err)
	}
	path := filepath.Join(dir, "s.jsonl")
	writeFile(t, path, strings.Join([]string{
		bashCall("tu1", "a", "Old and running", "2026-01-02T09:00:00Z"),
		bgResult("tu1", "b1", "2026-01-02T09:00:01Z"),
		bashCall("tu2", "b", "Newer, finished", "2026-01-02T10:00:00Z"),
		bgResult("tu2", "b2", "2026-01-02T10:00:01Z"),
		queued(notice("b2", "completed", "done"), "2026-01-02T10:01:00Z"),
		bashCall("tu3", "c", "Newest, running", "2026-01-02T11:00:00Z"),
	}, "\n")+"\n")
	// The last result is half written: it is read once it is whole.
	appendFile(t, path, `{"type":"user","timestamp":"2026-01-02T11:00:01Z","message":{"content":[{"tool_use_id":"tu3","type":"tool_result","content":"x"}]},"toolUseResult":{"backgroundTaskId":"b3"`)
	list, err := ts.List(path, time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC))
	if err != nil || len(list) != 2 {
		t.Fatalf("two tasks before the torn line is whole: %+v %v", list, err)
	}
	appendFile(t, path, "}}\n")
	list, err = ts.List(path, time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, x := range list {
		ids = append(ids, x.ID)
	}
	if strings.Join(ids, ",") != "b3,b1,b2" {
		t.Fatalf("running first, newest first: got %v", ids)
	}
}
