package memory

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestValidName(t *testing.T) {
	good := []string{"MEMORY.md", "user_role.md", "release-day.md", "a.md", "x2.md"}
	bad := []string{"", ".md", ".hidden.md", "../x.md", "a/b.md", `a\b.md`, "x.txt", "x.md.bak", "x.MD", "a b.md", "x\x00.md", "v1.2.md", "-x.md", strings.Repeat("a", 101) + ".md"}
	for _, n := range good {
		if !ValidName(n) {
			t.Errorf("%q refused", n)
		}
	}
	for _, n := range bad {
		if ValidName(n) {
			t.Errorf("%q allowed", n)
		}
	}
}

func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return st.Mode().Perm()
}

// A note becomes a memory in Claude Code's shape plus a line in MEMORY.md,
// in a folder made for it; the same note twice gets a second name.
func TestAddNote(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "projects", "-x", "memory")
	now := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	name, err := AddNote(dir, "Note that releases go out on Tuesdays", now)
	if err != nil || name != "releases-go-out-on-tuesdays.md" {
		t.Fatalf("got %q, %v", name, err)
	}
	text, _, err := Read(dir, name)
	if err != nil {
		t.Fatal(err)
	}
	want := "---\nname: releases-go-out-on-tuesdays\ndescription: \"Releases go out on Tuesdays\"\nmetadata:\n  node_type: memory\n  type: project\n  modified: 2026-03-04T05:06:07.000Z\n---\n\nNote that releases go out on Tuesdays\n"
	if text != want {
		t.Errorf("file:\n%s\nwant:\n%s", text, want)
	}
	if m := mode(t, filepath.Join(dir, name)); m != 0o600 {
		t.Errorf("mode %v", m)
	}
	again, err := AddNote(dir, "note that releases go out on tuesdays", now)
	if err != nil || again != "releases-go-out-on-tuesdays-2.md" {
		t.Fatalf("second: %q, %v", again, err)
	}
	long := "Remember that " + strings.Repeat("the \"deploy\" step [runs] last, ", 10)
	third, err := AddNote(dir, long, now)
	if err != nil {
		t.Fatal(err)
	}
	index, _, err := Read(dir, IndexName)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(index), "\n")
	if len(lines) != 3 || lines[0] != "- [Releases go out on Tuesdays](releases-go-out-on-tuesdays.md)" ||
		!strings.HasPrefix(lines[2], "- [The \"deploy\" step (runs) last") || !strings.Contains(lines[2], "]("+third+"): ") {
		t.Errorf("index:\n%s", index)
	}
	if strings.ContainsAny(index, "\u2014\u00b7") {
		t.Error("the index has an em-dash or middot")
	}
	list, err := List(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !list.Exists || list.Index == nil || len(list.Files) != 3 || list.Files[0].Type != "project" || list.Files[0].Description == "" {
		t.Errorf("listing %+v", list)
	}
	for _, bad := range []string{"", "   ", strings.Repeat("x", MaxNoteChars+1)} {
		if _, err := AddNote(dir, bad, now); err == nil {
			t.Errorf("note of %d characters saved", len(bad))
		}
	}
}

// Frontmatter in both shapes Claude Code has written.
func TestList(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "old.md"), "---\nname: Old style\ndescription: Top-level type\ntype: user\n---\nbody\n")
	write(t, filepath.Join(dir, "new.md"), "---\nname: new\ndescription: \"Quoted \\\"one\\\"\"\nmetadata:\n  type: feedback\n---\nbody\n")
	write(t, filepath.Join(dir, "plain.md"), "no frontmatter\n")
	write(t, filepath.Join(dir, "notes.md.bak"), "skipped\n")
	write(t, filepath.Join(dir, ".new.md.1.tmp"), "a temp file, not counted\n")
	if err := os.Mkdir(filepath.Join(dir, "folder.md"), 0o700); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(dir, "old.md"), old, old); err != nil {
		t.Fatal(err)
	}
	list, err := List(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]File{}
	for _, f := range list.Files {
		got[f.Name] = f
	}
	if list.Index != nil || len(list.Files) != 3 || list.Skipped != 2 || list.Files[len(list.Files)-1].Name != "old.md" {
		t.Fatalf("listing %+v", list)
	}
	if f := got["old.md"]; f.Title != "Old style" || f.Description != "Top-level type" || f.Type != "user" {
		t.Errorf("old: %+v", f)
	}
	if f := got["new.md"]; f.Description != `Quoted "one"` || f.Type != "feedback" {
		t.Errorf("new: %+v", f)
	}
	if missing, err := List(filepath.Join(dir, "none")); err != nil || missing.Exists || missing.Files == nil {
		t.Errorf("missing folder: %+v, %v", missing, err)
	}
}

// Every write stays in the folder: names are checked, links are refused
// (their targets untouched), sizes are capped, and edits are atomic.
func TestWriteAndDelete(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "memory")
	outside := filepath.Join(base, "outside.md")
	write(t, outside, "secret\n")
	write(t, filepath.Join(dir, IndexName), "- [A](a.md): first\n- [B](b.md): second\n")
	write(t, filepath.Join(dir, "a.md"), "a\n")
	write(t, filepath.Join(dir, "b.md"), "b\n")
	if err := os.Symlink(outside, filepath.Join(dir, "link.md")); err != nil {
		t.Fatal(err)
	}
	if err := Write(dir, "a.md", "edited\n"); err != nil {
		t.Fatal(err)
	}
	if text, _, _ := Read(dir, "a.md"); text != "edited\n" || mode(t, filepath.Join(dir, "a.md")) != 0o600 {
		t.Errorf("edit: %q", text)
	}
	checks := []struct {
		name string
		err  error
		want error
	}{
		{"write through a link", Write(dir, "link.md", "x"), ErrNotFile},
		{"read through a link", func() error { _, _, err := Read(dir, "link.md"); return err }(), ErrNotFile},
		{"delete a link", Delete(dir, "link.md"), ErrNotFile},
		{"write outside", Write(dir, "../outside.md", "x"), ErrBadName},
		{"write a new file", Write(dir, "new.md", "x"), ErrNotFound},
		{"too big", Write(dir, "a.md", strings.Repeat("x", MaxFileBytes+1)), ErrTooBig},
		{"delete the index", Delete(dir, IndexName), ErrIndex},
		{"delete a missing file", Delete(dir, "gone.md"), ErrNotFound},
	}
	for _, c := range checks {
		if !errors.Is(c.err, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, c.err, c.want)
		}
	}
	if data, _ := os.ReadFile(outside); string(data) != "secret\n" {
		t.Errorf("the link's target changed: %q", data)
	}
	if err := Delete(dir, "a.md"); err != nil {
		t.Fatal(err)
	}
	if index, _, _ := Read(dir, IndexName); index != "- [B](b.md): second\n" {
		t.Errorf("index after delete: %q", index)
	}
	if _, err := os.Stat(filepath.Join(dir, "a.md")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a.md still there: %v", err)
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Errorf("left a temp file: %s", e.Name())
		}
	}
}
