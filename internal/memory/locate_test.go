package memory

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Reference keys come from Claude Code's own function, run in node.
func TestKey(t *testing.T) {
	long := "/home/user/" + strings.Repeat("deeply/nested/", 16) + "project"
	cases := []struct{ root, want string }{
		{"/Users/someone/.config/rex", "-Users-someone--config-rex"},
		{"/home/user/café 😀/x", "-home-user-caf-----x"},
		{long, "-home-user" + strings.Repeat("-deeply-nested", 13) + "-deeply--eodqja"},
	}
	for _, c := range cases {
		if got := Key(c.root); got != c.want {
			t.Errorf("Key(%q)\n got %q\nwant %q", c.root, got, c.want)
		}
	}
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Root finds the folder Claude Code keys memory by, in layouts git makes.
func TestRoot(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	plain := filepath.Join(base, "plain", "sub")
	repo := filepath.Join(base, "repo")
	wt := filepath.Join(base, "wt")
	sub := filepath.Join(base, "submod")
	stray := filepath.Join(base, "stray")
	for _, d := range []string{plain, filepath.Join(repo, ".git", "worktrees", "wt"), filepath.Join(repo, "apps", "web"), wt, sub, stray} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// A linked worktree: its .git file points at repo/.git/worktrees/wt,
	// which points back at it and names the common dir.
	write(t, filepath.Join(wt, ".git"), "gitdir: "+filepath.Join(repo, ".git", "worktrees", "wt")+"\n")
	write(t, filepath.Join(repo, ".git", "worktrees", "wt", "commondir"), "../..\n")
	write(t, filepath.Join(repo, ".git", "worktrees", "wt", "gitdir"), filepath.Join(wt, ".git")+"\n")
	// A submodule: a git dir with no commondir.
	write(t, filepath.Join(sub, ".git"), "gitdir: ../repo/.git/modules/submod\n")
	// A .git file whose worktree entry does not point back here.
	write(t, filepath.Join(stray, ".git"), "gitdir: "+filepath.Join(repo, ".git", "worktrees", "wt")+"\n")
	cases := []struct{ dir, want string }{
		{plain, plain},
		{repo, repo},
		{filepath.Join(repo, "apps", "web"), repo},
		{wt, repo},
		{sub, sub},
		{stray, stray},
	}
	for _, c := range cases {
		if got := Root(c.dir); got != c.want {
			t.Errorf("Root(%s) = %s, want %s", c.dir, got, c.want)
		}
	}
}

func TestLocate(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(disableEnv, "")
	proj := filepath.Join(home, "work", "app")
	if err := os.MkdirAll(filepath.Join(proj, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	loc, err := Locate(filepath.Join(proj))
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, ".claude", "projects", Key(proj), "memory"); loc.Dir != want || !loc.Enabled {
		t.Errorf("default: got %+v, want %s, enabled", loc, want)
	}
	write(t, filepath.Join(home, ".claude", "settings.json"), `{"autoMemoryDirectory": "~/notes/memory", "env": {"OTHER": "1"}}`)
	write(t, filepath.Join(proj, ".claude", "settings.local.json"), `{"autoMemoryEnabled": false}`)
	if loc, err = Locate(proj); err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, "notes", "memory"); loc.Dir != want || loc.Enabled {
		t.Errorf("from settings: got %+v, want %s, disabled", loc, want)
	}
	write(t, filepath.Join(home, ".claude", "settings.json"), `{"autoMemoryDirectory": "relative/dir", "env": {"`+disableEnv+`": "1"}}`)
	if loc, err = Locate(filepath.Join(home, "elsewhere")); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(loc.Dir, filepath.Join(home, ".claude", "projects")) || loc.Enabled {
		t.Errorf("a relative directory is ignored and the env turns memory off: got %+v", loc)
	}
	write(t, filepath.Join(home, ".claude", "settings.json"), `{not json`)
	if _, err := Locate(proj); err == nil {
		t.Error("a broken settings.json gave no error")
	}
}
