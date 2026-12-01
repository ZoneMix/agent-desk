package projects

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// Every test here points HOME at a temp dir: Save and SaveBrief write under it.

func TestLoadSave(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if list, err := Load(); err != nil || list != nil {
		t.Fatalf("no file yet: got %v, %v", list, err)
	}
	created := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	want := []*Project{{
		ID: "a1b2c3d4", Name: "Demo", Dir: "/home/user/project", MaxThreads: DefaultMaxThreads,
		Orchestrator: Ref{BlockID: "block-1"}, CreatedAt: created,
		Threads: []*Thread{{ID: "0f0f0f0f", Title: "Parser", Agent: "claude", Prompt: "Write the parser",
			After: []string{"1e1e1e1e"}, Ref: Ref{AgentSessionID: "session-1"}, CreatedAt: created, Ran: true}},
	}}
	if err := Save(want); err != nil {
		t.Fatal(err)
	}
	got, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("round trip:\n got %+v\nwant %+v", got[0], want[0])
	}
	info, err := os.Stat(file())
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", info.Mode().Perm())
	}
	if err := os.WriteFile(file(), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(); err == nil {
		t.Error("a damaged projects.json loaded without an error")
	}
}

func TestValidate(t *testing.T) {
	ok := Thread{Agent: "claude", Model: "opus", Effort: "high", Title: "Parser", Prompt: "Write the parser"}
	cases := []struct {
		name    string
		edit    func(*Thread)
		wantErr bool
	}{
		{"valid", func(*Thread) {}, false},
		{"unknown agent", func(t *Thread) { t.Agent = "claude --dangerously-skip-permissions" }, true},
		{"unknown model", func(t *Thread) { t.Model = "opus; id" }, true},
		{"unknown effort", func(t *Thread) { t.Effort = "--max" }, true},
		{"blank title", func(t *Thread) { t.Title = "  " }, true},
	}
	for _, c := range cases {
		th := ok
		c.edit(&th)
		if err := Validate(&th); (err != nil) != c.wantErr {
			t.Errorf("%s: got %v, want error %v", c.name, err, c.wantErr)
		}
	}
}

func TestBrief(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cases := []struct{ name, text, want string }{
		{"trimmed", "  Ship the parser first.\n\n", "Ship the parser first."},
		{"capped at a character boundary", "a" + strings.Repeat("é", maxBrief), "a" + strings.Repeat("é", (maxBrief-1)/2)},
	}
	for _, c := range cases {
		path, err := SaveBrief("a1b2c3d4", c.text)
		if err != nil {
			t.Fatal(err)
		}
		if filepath.Dir(path) != BriefDir() {
			t.Errorf("%s: saved at %s, outside %s", c.name, path, BriefDir())
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if len(data) > maxBrief+1 || !utf8.Valid(data) {
			t.Errorf("%s: saved %d bytes, valid UTF-8 %v", c.name, len(data), utf8.Valid(data))
		}
		if got := Brief(&Project{BriefFile: path}); got != c.want {
			t.Errorf("%s: Brief returned %d bytes, want %d", c.name, len(got), len(c.want))
		}
	}
}

// Thread IDs come from projects.json, which a person can edit.
func TestThreadName(t *testing.T) {
	p := &Project{Name: "Demo App"}
	cases := []struct{ id, want string }{
		{"0f0f0f0f", "demo-app-fix-parser-0f0f"},
		{"ab", "demo-app-fix-parser-ab"},
	}
	for _, c := range cases {
		if got := ThreadName(p, &Thread{ID: c.id, Title: "Fix Parser"}); got != c.want {
			t.Errorf("id %q: got %q, want %q", c.id, got, c.want)
		}
	}
}
