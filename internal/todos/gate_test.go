package todos

import (
	"strings"
	"testing"
)

func stop(t *testing.T, tr *Tracker, key string, active bool) Decision {
	t.Helper()
	d, err := tr.Stop(key, active, t0)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// The check blocks once for a list, never twice for the same list, and asks
// again only when the list changes. A Doing item always counts as unexplained
// even with a note; `adesk todo note` moves it back to Open and explains it.
func TestStopBlocksOnceNoLoop(t *testing.T) {
	tr, _ := newTracker(t)
	capture(t, tr, chat, Prompt{ID: "u1", Text: "Fix the login redirect", TS: at(1)})
	d := stop(t, tr, chat.Key, false)
	if !d.Block || !strings.Contains(d.Reason, "#1 [open] Fix the login redirect") || !strings.Contains(d.Reason, "adesk todo done") {
		t.Fatalf("first stop: %+v", d)
	}
	if stop(t, tr, chat.Key, true).Block {
		t.Fatal("blocked twice for the same list with active=true")
	}
	if stop(t, tr, chat.Key, false).Block {
		t.Fatal("blocked twice for the same list")
	}
	capture(t, tr, chat, Prompt{ID: "u2", Text: "And the footer", TS: at(2)})
	if d := stop(t, tr, chat.Key, false); !d.Block || !strings.Contains(d.Reason, "#2 [open]") {
		t.Fatalf("a new request asks again: %+v", d)
	}
	// Starting an item with --note keeps it Doing and unexplained.
	startNote := "working on it"
	for _, id := range []int{1, 2} {
		if _, err := tr.Update(chat.Key, id, Change{Status: Doing, Note: &startNote, By: ByAgent}, t0); err != nil {
			t.Fatal(err)
		}
	}
	capture(t, tr, chat, Prompt{ID: "u3", Text: "Also the header", TS: at(3)})
	if d := stop(t, tr, chat.Key, false); !d.Block || !strings.Contains(d.Reason, "#1 [in progress]") || !strings.Contains(d.Reason, "#2 [in progress]") {
		t.Fatalf("doing items with a start note must still block: %+v", d)
	}
	// Explaining with `adesk todo note` moves Doing back to Open with a note.
	waitNote := "waiting on the person for the copy"
	for _, id := range []int{1, 2, 3} {
		if _, err := tr.Update(chat.Key, id, Change{Note: &waitNote, By: ByAgent}, t0); err != nil {
			t.Fatal(err)
		}
		if got := find(tr, id); got.Status != Open || got.Note != waitNote {
			t.Fatalf("note on item %d: got %+v, want open with note", id, got)
		}
	}
	if stop(t, tr, chat.Key, false).Block {
		t.Fatal("requests the agent explained must not block")
	}
	if c, _ := tr.Chat(chat.Key); c.Gate != (Gate{}) {
		t.Fatalf("a clear list resets the check: %+v", c.Gate)
	}
}

// Another Stop hook firing first (active=true) or closing 1 of 3 items must
// still enforce remaining unseen unfinished requests without looping.
func TestStopMultiHookAndPartialProgress(t *testing.T) {
	tr, _ := newTracker(t)
	capture(t, tr, chat,
		Prompt{ID: "u1", Text: "First task", TS: at(1)},
		Prompt{ID: "u2", Text: "Second task", TS: at(2)},
		Prompt{ID: "u3", Text: "Third task", TS: at(3)},
	)
	// Another stop hook blocked earlier, so our hook sees active=true first.
	d := stop(t, tr, chat.Key, true)
	if !d.Block || !strings.Contains(d.Reason, "#1 [open]") || !strings.Contains(d.Reason, "#3 [open]") {
		t.Fatalf("unseen list with active=true must block: %+v", d)
	}
	if stop(t, tr, chat.Key, true).Block {
		t.Fatal("same list must not loop")
	}
	// Agent finishes #1, tries to stop with active=true while #2 and #3 remain.
	if _, err := tr.Update(chat.Key, 1, Change{Status: Done, By: ByAgent}, t0); err != nil {
		t.Fatal(err)
	}
	d = stop(t, tr, chat.Key, true)
	if !d.Block || strings.Contains(d.Reason, "#1 ") || !strings.Contains(d.Reason, "#2 [open]") || !strings.Contains(d.Reason, "#3 [open]") {
		t.Fatalf("partial progress must block for remaining items: %+v", d)
	}
	if stop(t, tr, chat.Key, true).Block {
		t.Fatal("remaining list must not loop on repeat")
	}
}

// A note alone explains a request, as the reminder tells the agent; the
// person reopening it clears that.
func TestNoteExplains(t *testing.T) {
	tr, _ := newTracker(t)
	capture(t, tr, chat, Prompt{ID: "u1", Text: "Fix the login redirect", TS: at(1)})
	note := "waiting on the person: which redirect target?"
	if _, err := tr.Update(chat.Key, 1, Change{Note: &note, By: ByAgent}, t0); err != nil {
		t.Fatal(err)
	}
	if it := find(tr, 1); it.Status != Open || it.Note != note {
		t.Fatalf("a note keeps the status: %+v", it)
	}
	if stop(t, tr, chat.Key, false).Block {
		t.Fatal("a request with a note must not block")
	}
	if _, err := tr.Update(chat.Key, 1, Change{Status: Done, By: ByPerson}, t0); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.Update(chat.Key, 1, Change{Status: Open, By: ByPerson}, t0); err != nil {
		t.Fatal(err)
	}
	if find(tr, 1).Note != "" || !stop(t, tr, chat.Key, false).Block {
		t.Fatal("reopened by the person, it needs the agent again")
	}
}

// An agent that never answers is asked at most maxBlocks times in a row.
func TestStopGivesUpOnASilentAgent(t *testing.T) {
	tr, _ := newTracker(t)
	blocks := 0
	for i := range 6 {
		capture(t, tr, chat, Prompt{ID: "u" + string(rune('a'+i)), Text: "ask " + string(rune('a'+i)), TS: at(i)})
		if stop(t, tr, chat.Key, false).Block {
			blocks++
		}
	}
	if blocks != maxBlocks {
		t.Fatalf("blocked %d times, want %d", blocks, maxBlocks)
	}
	if _, err := tr.Update(chat.Key, 1, Change{Status: Done, By: ByAgent}, t0); err != nil {
		t.Fatal(err)
	}
	if !stop(t, tr, chat.Key, false).Block {
		t.Fatal("once the agent answers, the check asks again")
	}
}

// Keep working turns off per chat and for every chat.
func TestStopSwitches(t *testing.T) {
	tr, dir := newTracker(t)
	capture(t, tr, chat, Prompt{ID: "u1", Text: "Fix it", TS: at(1)})
	if err := tr.SetGate(chat.Key, false); err != nil {
		t.Fatal(err)
	}
	if stop(t, tr, chat.Key, false).Block {
		t.Fatal("off for this chat")
	}
	if err := tr.SetGate(chat.Key, true); err != nil {
		t.Fatal(err)
	}
	if err := tr.SetGate("", false); err != nil {
		t.Fatal(err)
	}
	if stop(t, Load(dir, t0), chat.Key, false).Block {
		t.Fatal("off for every chat, and the setting is kept")
	}
	if err := tr.SetGate("agent:none", true); err != ErrNoChat {
		t.Fatalf("unknown chat: %v", err)
	}
}

func TestReminderText(t *testing.T) {
	tr, _ := newTracker(t)
	capture(t, tr, chat, Prompt{ID: "u1", Text: "Fix the login redirect", TS: at(1)})
	compact := tr.Reminder(chat.Key, EventSession, "compact", nil)
	for _, want := range []string{"just compacted", "#1 [open] Fix the login redirect", "adesk todo done ID"} {
		if !strings.Contains(compact, want) {
			t.Errorf("compact reminder lacks %q:\n%s", want, compact)
		}
	}
	capture(t, tr, chat, Prompt{ID: "u2", Text: "- add a flag\n- write docs", TS: at(2)})
	newest := tr.Newest(chat.Key, "- add a flag\n-   write docs")
	if len(newest) != 3 {
		t.Fatalf("newest %v", newest)
	}
	prompt := tr.Reminder(chat.Key, EventPrompt, "", newest)
	for _, want := range []string{"request #2 (its parts: #3, #4)", "#1 [open]", "adesk todo done ID", "adesk todo note ID", "adesk todo start ID"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt reminder lacks %q:\n%s", want, prompt)
		}
	}
	if strings.Contains(prompt, "#3 [open]") {
		t.Fatalf("prompt reminder should not repeat current parts in open list:\n%s", prompt)
	}
	if tr.Newest(chat.Key, "something else") != nil {
		t.Fatal("a prompt the transcript lacks has no numbers yet")
	}
	fresh := tr.Reminder("agent:unknown", EventPrompt, "", nil)
	if !strings.Contains(fresh, "adesk todo list") || strings.Contains(fresh, "still open") {
		t.Fatalf("first prompt reminder:\n%s", fresh)
	}
	long := strings.Repeat("word ", 400)
	for i := range 30 {
		capture(t, tr, chat, Prompt{ID: "big" + string(rune('a'+i)), Text: long + string(rune('a'+i)), TS: at(10 + i)})
	}
	if r := tr.Reminder(chat.Key, EventSession, "startup", nil); len([]rune(r)) > contextCap || !strings.Contains(r, "more (adesk todo list") {
		t.Fatalf("a long list is cut: %d chars", len([]rune(r)))
	}
}
