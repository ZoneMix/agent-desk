package doctor

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// An investigation does not outlive the engine: after a restart an entry
// left "investigating" can be looked at again, and its fix shows as failed.
func TestRestartResetsInvestigating(t *testing.T) {
	state := t.TempDir()
	dir := filepath.Join(state, "doctor")
	const id = "20260101-000000"
	Fix{ID: id, Sig: "s1", Status: "investigating"}.save(filepath.Join(dir, "fixes", id))
	journal, err := json.Marshal(map[string]*Entry{"s1": {Sig: "s1", Status: "investigating", Count: 2, Looked: time.Now()}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "errors.json"), journal, 0o600); err != nil {
		t.Fatal(err)
	}
	d := New(state, filepath.Join(state, "no-source"), "build-1")
	if e := d.entries["s1"]; e.Status != "new" || e.Reason != interruptedReason {
		t.Errorf("entry after a restart: %+v", *e)
	}
	if f, _ := loadFix(d.fixDir(id)); f.Status != "failed" {
		t.Errorf("fix after a restart: %q", f.Status)
	}
	if again := New(state, filepath.Join(state, "no-source"), "build-1"); again.entries["s1"].Status != "new" {
		t.Error("the reset was not saved")
	}
}

// The page sends detail as {endpoint, status}; it reaches the journal and
// the investigator's brief.
func TestDetailReachesTheBrief(t *testing.T) {
	d := newDoctor(t)
	sig, _ := d.Record(Report{Source: "page", Message: "fetch failed", Detail: Detail{Endpoint: "/api/send", Status: 409}})
	e := d.entries[sig]
	if e.Detail.Endpoint != "/api/send" || e.Detail.Status != 409 {
		t.Fatalf("entry detail %+v", e.Detail)
	}
	if b := d.brief(*e); !strings.Contains(b, `"endpoint": "/api/send"`) || !strings.Contains(b, `"status": 409`) {
		t.Errorf("brief lacks the detail:\n%s", b)
	}
}

// A file a fix creates is reviewed by hand: in a package with security code
// it could change that code without touching a listed file.
func TestProtectedNewFiles(t *testing.T) {
	base := t.TempDir()
	if err := os.MkdirAll(filepath.Join(base, "internal", "server"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "internal", "server", "views.go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	files := []string{"internal/server/views.go", "internal/server/zz_init.go", "internal/server/zz_test.go", "internal/screen/testdata/x.txt"}
	added := addedFiles(files, base)
	if len(added) != 1 || added[0] != "internal/server/zz_init.go" {
		t.Fatalf("added = %q", added)
	}
	if why := protectedChange(files, "", added); !strings.Contains(why, "zz_init.go") {
		t.Errorf("a new file was not protected: %q", why)
	}
	if why := protectedChange(files[:1], "", nil); why != "" {
		t.Errorf("an ordinary edit was protected: %q", why)
	}
	for _, f := range []string{"internal/server/guard.go", "internal/server/peer.go", "internal/agents/picker.go", "internal/agents/grokconfig.go", "internal/screen/picker.go"} {
		if !protected[f] {
			t.Errorf("%s is security surface but not protected", f)
		}
	}
}

// The apply script runs the same checks as the engine, web tests included.
func TestApplyScriptRunsEveryCheck(t *testing.T) {
	script, err := os.ReadFile(filepath.Join("..", "..", "scripts", "doctor-apply.sh"))
	if err != nil {
		t.Fatal(err)
	}
	web := false
	for _, step := range checkSteps {
		cmd := strings.Join(step, " ")
		web = web || cmd == "node --test internal/server/webtest/"
		if !strings.Contains(string(script), cmd) {
			t.Errorf("doctor-apply.sh does not run %s", cmd)
		}
	}
	if !web {
		t.Error("the checks leave out the web tests")
	}
}
