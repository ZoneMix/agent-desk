package store

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return st.Mode().Perm()
}

func queueOf(texts ...string) QueueState {
	st := emptyQueueState()
	for i, text := range texts {
		st.Chats["agent:block:a"] = append(st.Chats["agent:block:a"], QueueItem{ID: string(rune('a' + i)), Text: text, State: ItemWaiting})
	}
	return st
}

func texts(st QueueState) []string {
	var out []string
	for _, q := range st.Chats["agent:block:a"] {
		out = append(out, q.Text)
	}
	return out
}

// The queue survives a new store over the same folder (an engine restart),
// in a mode 600 file, and the file it replaces is kept as the backup.
func TestQueueSavesWithBackup(t *testing.T) {
	dir := t.TempDir()
	s := NewQueueStore(dir)
	if st, err := s.Load(); err != nil || len(st.Chats) != 0 {
		t.Fatalf("no file yet: %v, %v", st, err)
	}
	for _, st := range []QueueState{queueOf("one"), queueOf("one", "two")} {
		if err := s.Save(st); err != nil {
			t.Fatal(err)
		}
	}
	got, err := NewQueueStore(dir).Load()
	if err != nil || strings.Join(texts(got), ",") != "one,two" {
		t.Fatalf("after restart: %v, %v", texts(got), err)
	}
	for _, p := range []string{s.path(), s.backup()} {
		if m := mode(t, p); m != 0o600 {
			t.Errorf("%s: mode %o, want 600", filepath.Base(p), m)
		}
	}
	bak, err := parseQueueFile(s.backup())
	if err != nil || strings.Join(texts(bak), ",") != "one" {
		t.Fatalf("backup holds %v, %v; want the file before the last save", texts(bak), err)
	}
}

func parseQueueFile(path string) (QueueState, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return QueueState{}, err
	}
	return parseQueue(data)
}

// A damaged queue.json is moved aside, never written over, and the backup
// brings the queue back.
func TestQueueDamagedFileFallsBackToBackup(t *testing.T) {
	dir := t.TempDir()
	s := NewQueueStore(dir)
	for _, st := range []QueueState{queueOf("kept"), queueOf("kept", "newer")} {
		if err := s.Save(st); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(s.path(), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := NewQueueStore(dir).Load()
	if err == nil || !strings.Contains(err.Error(), "restored the queue") {
		t.Fatalf("want a report of the recovery, got %v", err)
	}
	if strings.Join(texts(got), ",") != "kept" {
		t.Fatalf("recovered %v, want the backup's queue", texts(got))
	}
	aside, _ := filepath.Glob(filepath.Join(dir, queueName+".corrupt-*"))
	if len(aside) != 1 {
		t.Fatalf("damaged file not kept aside: %v", aside)
	}
	if data, _ := os.ReadFile(aside[0]); string(data) != "{not json" {
		t.Fatalf("aside holds %q", data)
	}
}

// A queue.json that exists but cannot be read is never written over.
func TestQueueUnreadableFileBlocksSaves(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, queueName), 0o700); err != nil { // a folder: reading it fails
		t.Fatal(err)
	}
	s := NewQueueStore(dir)
	if _, err := s.Load(); err == nil {
		t.Fatal("want an error reading a folder")
	}
	if err := s.Save(queueOf("x")); err == nil {
		t.Fatal("saved over a file that could not be read")
	}
}

// Every event lands in queue.log (mode 600), which moves to queue.log.1
// once it passes its cap instead of growing without end.
func TestQueueLogIsCapped(t *testing.T) {
	dir := t.TempDir()
	s := NewQueueStore(dir)
	s.logCap = 400
	for i := 0; i < 10; i++ {
		if err := s.Log(QueueEvent{Event: "added", Key: "agent:block:a", ID: "x", Text: strings.Repeat("m", 60)}); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{s.logPath(), s.logPath() + ".1"} {
		st, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if st.Size() > s.logCap {
			t.Errorf("%s is %d bytes, over the cap", filepath.Base(p), st.Size())
		}
		if m := st.Mode().Perm(); m != 0o600 {
			t.Errorf("%s: mode %o, want 600", filepath.Base(p), m)
		}
	}
	f, err := os.Open(s.logPath())
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var ev QueueEvent
		if err := json.Unmarshal(sc.Bytes(), &ev); err != nil || ev.Text == "" || ev.At == "" {
			t.Fatalf("unreadable log line %q: %v", sc.Text(), err)
		}
	}
}

// Only the newest page ids are remembered once there are too many.
func TestImportedIDsAreTrimmed(t *testing.T) {
	m := map[string]string{}
	for i := 0; i < maxImportedIDs+3; i++ {
		m[fmt.Sprintf("id%d", i)] = fmt.Sprintf("2026-01-01T00:00:%06d", i)
	}
	out := trimImported(m)
	if len(out) != maxImportedIDs {
		t.Fatalf("kept %d ids, want %d", len(out), maxImportedIDs)
	}
	if _, kept := out["id0"]; kept {
		t.Error("kept the oldest id")
	}
	if len(m) != maxImportedIDs+3 {
		t.Fatal("trimImported changed its argument")
	}
}

// Drafts survive a reload in a mode 600 file; a damaged file is kept aside.
func TestDrafts(t *testing.T) {
	dir := t.TempDir()
	want := Drafts{"agent:block:a": {Text: "half typed", Chips: []Chip{{Name: "0123456789abcdef.png", Path: "/x/0123456789abcdef.png"}}}}
	if err := SaveDrafts(dir, want); err != nil {
		t.Fatal(err)
	}
	if m := mode(t, draftsFile(dir)); m != 0o600 {
		t.Errorf("drafts.json: mode %o, want 600", m)
	}
	got, err := LoadDrafts(dir)
	if err != nil || got["agent:block:a"].Text != "half typed" || len(got["agent:block:a"].Chips) != 1 {
		t.Fatalf("got %v, %v", got, err)
	}
	if err := os.WriteFile(draftsFile(dir), []byte("nope"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadDrafts(dir); err == nil || !strings.Contains(err.Error(), "kept it as") {
		t.Fatalf("damaged drafts: %v", err)
	}
}
