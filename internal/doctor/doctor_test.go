package doctor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentdesk/internal/keyword"
)

// newDoctor uses a temp state dir and a source tree that does not exist, so
// an investigation that starts fails at once, before any check or agent runs.
func newDoctor(t *testing.T) *Doctor {
	t.Helper()
	state := t.TempDir()
	d := New(state, filepath.Join(state, "no-source"), "build-1")
	t.Cleanup(func() { waitIdle(t, d) })
	return d
}

func waitIdle(t *testing.T, d *Doctor) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		d.mu.Lock()
		busy := d.busy
		d.mu.Unlock()
		if !busy {
			return
		}
	}
	t.Fatal("the investigation did not finish")
}

func TestSignature(t *testing.T) {
	base := Report{Source: "page", Message: "fetch /api/chat/4f3a9b2c1d failed after 3 tries", Stack: "at render (app.js:10:5)\nat main"}
	cases := []struct {
		name string
		edit func(*Report)
		same bool
	}{
		{"numbers and IDs differ", func(r *Report) { r.Message = "Fetch /api/chat/9e8d7c6b5a failed after 12 tries" }, true},
		{"line numbers in the frame differ", func(r *Report) { r.Stack = "at render (app.js:88:1)\nat other" }, true},
		{"another source", func(r *Report) { r.Source = "engine" }, false},
		{"another first frame", func(r *Report) { r.Stack = "at send (app.js:10:5)" }, false},
	}
	for _, c := range cases {
		r := base
		c.edit(&r)
		if same := signature(r) == signature(base); same != c.same {
			t.Errorf("%s: same signature %v, want %v", c.name, same, c.same)
		}
	}
}

func TestProtectedChange(t *testing.T) {
	const pane = "+++ work/internal/server/web/pane.js\n"
	cases := []struct {
		name, file, patch string
		manual            bool
	}{
		{"security file", "internal/server/server.go", "", true},
		{"Mac app", "mac/AgentDesk.swift", "", true},
		{"pane.js prompt answering", "internal/server/web/pane.js", pane + "+  onKey(event)\n", true},
		{"pane.js elsewhere", "internal/server/web/pane.js", pane + "+  const gap = 4\n", false},
		{"ordinary file", "internal/transcript/parse.go", "", false},
	}
	for _, c := range cases {
		if got := protectedChange([]string{c.file}, c.patch, nil) != ""; got != c.manual {
			t.Errorf("%s: manual %v, want %v", c.name, got, c.manual)
		}
	}
}

// A renamed security file would silently lose its protection.
func TestProtectedFilesExist(t *testing.T) {
	for file := range protected {
		if _, err := os.Stat(filepath.Join("..", "..", file)); err != nil {
			t.Errorf("protected file %s: %v", file, err)
		}
	}
}

func TestRecord(t *testing.T) {
	d := newDoctor(t)
	if sig, looking := d.Record(Report{Source: "page", Build: "build-0", Message: "boom"}); sig != "" || looking {
		t.Errorf("a report from an older page build was recorded: %q, %v", sig, looking)
	}
	r := Report{Source: "engine", Message: "agent list failed: exit status 1"}
	if sig, looking := d.Record(r); sig == "" || looking {
		t.Fatalf("first report: %q, %v; want a signature and no investigation", sig, looking)
	}
	if err := d.SetEnabled(false); err != nil {
		t.Fatal(err)
	}
	if _, looking := d.Record(r); looking {
		t.Error("an investigation started while the doctor was paused")
	}
	if err := d.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	sig, looking := d.Record(r)
	if !looking {
		t.Fatal("a repeated error did not start an investigation")
	}
	waitIdle(t, d)
	if e := d.entries[sig]; e.Status != "skipped" || e.Count != 3 {
		t.Errorf("entry after the investigation: %+v", *e)
	}
	if _, looking := d.Record(r); looking {
		t.Error("the same error was investigated again within a day")
	}
}

// A fix whose apply script cannot start must not block later investigations.
func TestApplyFailureReleasesDoctor(t *testing.T) {
	d := newDoctor(t)
	const id = "20260101-000000"
	Fix{ID: id, Status: "ready"}.save(d.fixDir(id))
	if err := d.Apply(id); err == nil {
		t.Fatal("Apply succeeded without a source tree")
	}
	if f, _ := loadFix(d.fixDir(id)); f.Status != "ready" {
		t.Errorf("status after the failed apply: %q, want ready", f.Status)
	}
	r := Report{Source: "engine", Message: "boom"}
	d.Record(r)
	if _, looking := d.Record(r); !looking {
		t.Error("a failed apply left the doctor unable to investigate")
	}
}

// The investigator's brief is a prompt: a trigger word in an error message
// is quoted, so it never starts a workflow.
func TestBriefQuotesTrigger(t *testing.T) {
	d := newDoctor(t)
	b := d.brief(Entry{Source: "page", Message: "effort ultracode failed", Count: 2})
	if keyword.Bare(b) || !strings.Contains(b, "`ultracode`") {
		t.Errorf("brief:\n%s", b)
	}
}

// Only one apply or rollback may run at a time.
func TestConcurrentApplyRejected(t *testing.T) {
	d := newDoctor(t)
	const id = "20260101-000001"
	Fix{ID: id, Status: "ready"}.save(d.fixDir(id))
	d.setApplying(true)
	if err := d.Apply(id); err == nil || !strings.Contains(err.Error(), "already") {
		t.Fatalf("concurrent Apply: %v, want already-applying error", err)
	}
	if f, _ := loadFix(d.fixDir(id)); f.Status != "ready" {
		t.Errorf("status after rejected concurrent apply: %q, want ready", f.Status)
	}
}
