package todos

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var (
	t0   = time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	chat = Info{Key: "agent:sess-1", Block: "block:aaaa", Agent: "claude", Cwd: "/work/app", Title: "App"}
)

func at(min int) string { return t0.Add(time.Duration(min) * time.Minute).Format(time.RFC3339) }

func newTracker(t *testing.T) (*Tracker, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "todos")
	tr := Load(dir, t0)
	if err := tr.LoadError(); err != nil {
		t.Fatal(err)
	}
	return tr, dir
}

func capture(t *testing.T, tr *Tracker, info Info, ps ...Prompt) int {
	t.Helper()
	n, err := tr.Capture(info, ps, t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func texts(items []Owned) string {
	var out []string
	for _, it := range items {
		out = append(out, it.Text+"="+it.Status)
	}
	return strings.Join(out, " | ")
}

// Every message becomes a request once, even when the transcript is read
// again, and survives a restart; a list splits into parts.
func TestCaptureOnceAndKeep(t *testing.T) {
	tr, dir := newTracker(t)
	p1 := Prompt{ID: "u1", Text: "Fix the login redirect", TS: at(1)}
	p2 := Prompt{ID: "u2", Text: "Two more:\n- add a retry flag\n- update the docs", TS: at(2)}
	if n := capture(t, tr, chat, p1, p2); n != 2 {
		t.Fatalf("added %d, want 2", n)
	}
	if n := capture(t, tr, chat, p1, p2); n != 0 {
		t.Fatalf("a second read added %d", n)
	}
	again := Load(dir, t0.Add(48*time.Hour))
	items := again.Items(chat.Key)
	if got := texts(items); got != "update the docs=open | add a retry flag=open | Two more:\n- add a retry flag\n- update the docs=open | Fix the login redirect=open" {
		t.Fatalf("after a restart: %s", got)
	}
	if items[0].Parent != items[2].ID || items[2].Parent != 0 {
		t.Fatalf("parts should hang off their message: %+v", items)
	}
	if n, _ := again.Count(chat.Key); n != (Counts{Open: 3, Total: 3}) {
		t.Fatalf("counts %+v", n)
	}
	info, err := os.Stat(again.chatPath(chat.Key))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("chat file: %v %v", info, err)
	}
	if n := capture(t, again, chat, p1, p2, Prompt{ID: "u3", Text: "And dark mode", TS: at(3)}); n != 1 {
		t.Fatalf("after a restart a new prompt added %d", n)
	}
	if again.Items(chat.Key)[0].ID <= items[0].ID {
		t.Fatal("numbers must keep growing after a restart")
	}
}

// The same words recorded twice in a moment (as a queued message and a
// prompt, say) are one request; the same words later are a new one.
func TestEchoIsOneRequest(t *testing.T) {
	tr, _ := newTracker(t)
	capture(t, tr, chat, Prompt{ID: "q1", Text: "Also  check the footer", TS: at(1)}, Prompt{ID: "u1", Text: "Also check the footer", TS: at(2)})
	capture(t, tr, chat, Prompt{ID: "u2", Text: "Also check the footer", TS: at(30)})
	if n := len(tr.Items(chat.Key)); n != 2 {
		t.Fatalf("%d requests, want 2", n)
	}
}

// Messages from before tracking began are kept on record, never reminded.
func TestEarlierMessagesAreRecordOnly(t *testing.T) {
	tr, _ := newTracker(t)
	capture(t, tr, chat, Prompt{ID: "old", Text: "Old ask", TS: t0.Add(-time.Hour).Format(time.RFC3339)}, Prompt{ID: "new", Text: "New ask", TS: at(5)})
	items := tr.Items(chat.Key)
	if len(items) != 2 || !items[1].Earlier || items[0].Earlier {
		t.Fatalf("items %+v", items)
	}
	if n, _ := tr.Count(chat.Key); n.Total != 1 {
		t.Fatalf("an earlier message must not count: %+v", n)
	}
	// Grok has no times: a chat already running when tracking began goes on record.
	grok := Info{Key: "agent:g", Block: "block:g", Agent: "grok", Cwd: "/work/app"}
	if _, err := tr.Capture(grok, []Prompt{{ID: "p0", Text: "Old grok ask"}}, t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.Capture(grok, []Prompt{{ID: "p0", Text: "Old grok ask"}, {ID: "p1", Text: "New grok ask"}}, t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got := tr.Items("agent:g"); !got[1].Earlier || got[0].Earlier {
		t.Fatalf("grok items %+v", got)
	}
}

// The agent starts, finishes and notes; only the person drops or rewords.
// A message's status passes to its parts, and the parts settle the message.
func TestStatusChanges(t *testing.T) {
	tr, _ := newTracker(t)
	capture(t, tr, chat, Prompt{ID: "u1", Text: "- fix a\n- fix b", TS: at(1)})
	msg, a, b := 1, 2, 3
	note := "fixed in the parser"
	if _, err := tr.Update(chat.Key, a, Change{Status: Done, Note: &note, By: ByAgent}, t0); err != nil {
		t.Fatal(err)
	}
	if it := find(tr, msg); it.Status != Doing {
		t.Fatalf("one part done: message %s, want doing", it.Status)
	}
	if _, err := tr.Update(chat.Key, b, Change{Status: Dropped, By: ByAgent}, t0); err != ErrPersonOnly {
		t.Fatalf("agent drop: %v", err)
	}
	words := "fix b properly"
	if _, err := tr.Update(chat.Key, b, Change{Text: &words, By: ByAgent}, t0); err != ErrPersonOnly {
		t.Fatalf("agent reword: %v", err)
	}
	if _, err := tr.Update(chat.Key, b, Change{Text: &words, Status: Dropped, By: ByPerson}, t0); err != nil {
		t.Fatal(err)
	}
	if it := find(tr, msg); it.Status != Done {
		t.Fatalf("one done, one dropped: message %s, want done", it.Status)
	}
	if find(tr, a).Note != note || find(tr, b).Text != words {
		t.Fatalf("note and text: %+v %+v", find(tr, a), find(tr, b))
	}
	if _, err := tr.Update(chat.Key, msg, Change{Status: Open, By: ByPerson}, t0); err != nil {
		t.Fatal(err)
	}
	if find(tr, a).Status != Open || find(tr, b).Status != Open {
		t.Fatal("reopening a message reopens its parts")
	}
	if _, err := tr.Update(chat.Key, 99, Change{Status: Done, By: ByAgent}, t0); err != ErrNoItem {
		t.Fatalf("unknown id: %v", err)
	}
	if _, err := tr.Update("agent:other", a, Change{Status: Done, By: ByAgent}, t0); err != ErrNoItem {
		t.Fatalf("another chat's request: %v", err)
	}
	if _, err := tr.Update(chat.Key, a, Change{Status: "later", By: ByAgent}, t0); err != ErrBadStatus {
		t.Fatalf("bad status: %v", err)
	}
	sub, err := tr.Add(chat.Key, a, "write the test", ByAgent, t0)
	if err != nil || sub.Parent != a || sub.From != FromAgent {
		t.Fatalf("add: %+v %v", sub, err)
	}
}

func find(tr *Tracker, id int) Owned {
	for _, it := range tr.Items(chat.Key) {
		if it.ID == id {
			return it
		}
	}
	return Owned{}
}

// A new session in the same pane and folder (after /clear, say) carries on
// with the open requests of the one before.
func TestNewSessionCarriesOpenRequests(t *testing.T) {
	tr, _ := newTracker(t)
	capture(t, tr, chat, Prompt{ID: "u1", Text: "Fix the login redirect", TS: at(1)}, Prompt{ID: "u2", Text: "Done one", TS: at(2)})
	if _, err := tr.Update(chat.Key, 2, Change{Status: Done, By: ByAgent}, t0); err != nil {
		t.Fatal(err)
	}
	next := chat
	next.Key = "agent:sess-2"
	capture(t, tr, next, Prompt{ID: "v1", Text: "Now the footer", TS: at(9)})
	items := tr.Items(next.Key)
	if got := texts(items); got != "Now the footer=open | Fix the login redirect=open" || !items[1].Carried || items[1].Chat != chat.Key {
		t.Fatalf("carried: %s %+v", got, items)
	}
	if _, err := tr.Update(next.Key, 1, Change{Status: Done, By: ByAgent}, t0); err != nil {
		t.Fatalf("the agent can finish a carried request: %v", err)
	}
	other := chat
	other.Key, other.Cwd = "agent:sess-3", "/work/other"
	capture(t, tr, other, Prompt{ID: "w1", Text: "Elsewhere", TS: at(10)})
	if c, _ := tr.Chat(other.Key); c.Prev != "" {
		t.Fatal("another folder starts fresh")
	}
}

// A file that cannot be read is moved aside and reported, never overwritten.
func TestUnreadableFileIsKept(t *testing.T) {
	tr, dir := newTracker(t)
	capture(t, tr, chat, Prompt{ID: "u1", Text: "Keep me", TS: at(1)})
	path := tr.chatPath(chat.Key)
	if err := os.WriteFile(path, []byte("{torn"), 0o600); err != nil {
		t.Fatal(err)
	}
	again := Load(dir, t0)
	if again.LoadError() == nil {
		t.Fatal("a torn file must be reported")
	}
	if moved, _ := filepath.Glob(path + ".*" + unreadable); len(moved) != 1 {
		t.Fatalf("moved aside: %v", moved)
	}
}

// Reopening or finishing a pre-tracking request counts both it and its
// cascaded parts, whether updated by the person or the agent.
func TestEarlierUpdatesCountPartsAndAgentChanges(t *testing.T) {
	tr, _ := newTracker(t)
	oldTS := t0.Add(-time.Hour).Format(time.RFC3339)
	capture(t, tr, chat, Prompt{ID: "old-list", Text: "Two old items:\n- first old\n- second old", TS: oldTS})
	if n, _ := tr.Count(chat.Key); n.Total != 0 {
		t.Fatalf("pre-tracking items start uncounted: %+v", n)
	}
	// Person sets parent to Done: parts cascade and must also count.
	if _, err := tr.Update(chat.Key, 1, Change{Status: Done, By: ByPerson}, t0); err != nil {
		t.Fatal(err)
	}
	if n, _ := tr.Count(chat.Key); n.Total != 2 || n.Done != 2 {
		t.Fatalf("after person finishes earlier parent: %+v, want 2 of 2 done", n)
	}
	// Agent marks another pre-tracking item done: it must count too.
	capture(t, tr, chat, Prompt{ID: "old-one", Text: "Old single ask", TS: oldTS})
	id := tr.Items(chat.Key)[0].ID
	if _, err := tr.Update(chat.Key, id, Change{Status: Done, By: ByAgent}, t0); err != nil {
		t.Fatal(err)
	}
	if n, _ := tr.Count(chat.Key); n.Total != 3 || n.Done != 3 {
		t.Fatalf("after agent finishes earlier item: %+v, want 3 of 3 done", n)
	}
	// Non-cascading parent update (Open -> Doing) must also clear Earlier on its parts.
	capture(t, tr, chat, Prompt{ID: "old-doing", Text: "Two more old:\n- part A\n- part B", TS: oldTS})
	parentID := 0
	for _, it := range tr.Items(chat.Key) {
		if it.Parent == 0 && it.Earlier {
			parentID = it.ID
			break
		}
	}
	if parentID == 0 {
		t.Fatal("expected earlier parent item")
	}
	if _, err := tr.Update(chat.Key, parentID, Change{Status: Doing, By: ByPerson}, t0); err != nil {
		t.Fatal(err)
	}
	if n, _ := tr.Count(chat.Key); n.Total != 5 || n.Done != 3 {
		t.Fatalf("after non-cascading Doing on earlier parent: %+v, want 3 of 5 done", n)
	}
	for _, it := range tr.Items(chat.Key) {
		if it.Parent == parentID && it.Earlier {
			t.Fatalf("child part %d stayed Earlier=true after parent moved to Doing", it.ID)
		}
	}
}

func TestCapturePromptAutoStartsAndDeduplicates(t *testing.T) {
	tr, _ := newTracker(t)
	now := t0.Add(time.Hour)
	longText := strings.Repeat("word ", 1000) + "end"
	ids, err := tr.CapturePrompt(chat, Prompt{Text: longText, TS: now.Format(time.RFC3339Nano)}, now)
	if err != nil || len(ids) != 1 || ids[0] != 1 {
		t.Fatalf("CapturePrompt long: ids=%v err=%v", ids, err)
	}
	if it := find(tr, 1); it.Status != Doing {
		t.Fatalf("live prompt should start as Doing, got %s", it.Status)
	}
	// Later transcript read with real UUID and >4000-char text must not duplicate.
	added, err := tr.Capture(chat, []Prompt{{ID: "u-long", Text: longText, TS: now.Add(time.Second).Format(time.RFC3339Nano)}}, now.Add(2*time.Second))
	if err != nil || added != 0 {
		t.Fatalf("transcript echo added %d, err=%v", added, err)
	}
	if len(tr.Items(chat.Key)) != 1 || tr.Items(chat.Key)[0].Msg != "u-long" {
		t.Fatalf("expected upgraded Msg without duplicate: %+v", tr.Items(chat.Key))
	}
	// Grok has empty TS in transcript: must upgrade hook Msg and never duplicate even hours later.
	grok := Info{Key: "agent:grok-1", Block: "block:grok", Agent: "grok", Cwd: "/work/app"}
	gIDs, err := tr.CapturePrompt(grok, Prompt{Text: "- step one\n- step two"}, now)
	if err != nil || len(gIDs) != 3 {
		t.Fatalf("grok CapturePrompt list: %v %v", gIDs, err)
	}
	for _, it := range tr.Items(grok.Key) {
		if it.Status != Doing {
			t.Fatalf("grok list item %d should be Doing, got %s", it.ID, it.Status)
		}
	}
	if n, err := tr.Capture(grok, []Prompt{{ID: "p0", Text: "- step one\n- step two"}}, now.Add(2*time.Second)); err != nil || n != 0 {
		t.Fatalf("grok transcript echo: added=%d err=%v", n, err)
	}
	if n, err := tr.Capture(grok, []Prompt{{ID: "p0", Text: "- step one\n- step two"}}, now.Add(2*time.Hour)); err != nil || n != 0 {
		t.Fatalf("grok later reread duplicated: added=%d err=%v", n, err)
	}
}

func TestSettledFixpointDropReopenAndPreservesBlock(t *testing.T) {
	tr, _ := newTracker(t)
	capture(t, tr, chat, Prompt{ID: "u1", Text: "- part a\n- part b", TS: at(1)})
	// Grandchild under #2: finishing #4 settles #2 and #1 (once #3 is dropped).
	sub, err := tr.Add(chat.Key, 2, "grandchild step", ByAgent, t0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tr.Update(chat.Key, 3, Change{Status: Dropped, By: ByPerson}, t0); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.Update(chat.Key, sub.ID, Change{Status: Done, By: ByAgent}, t0); err != nil {
		t.Fatal(err)
	}
	if find(tr, 2).Status != Done || find(tr, 1).Status != Done {
		t.Fatalf("grandchildren must settle parent and grandparent: #2=%s #1=%s", find(tr, 2).Status, find(tr, 1).Status)
	}
	// Moving all live children back to Open settles parent from Doing back to Open.
	if _, err := tr.Update(chat.Key, sub.ID, Change{Status: Doing, By: ByAgent}, t0); err != nil {
		t.Fatal(err)
	}
	if find(tr, 1).Status != Doing {
		t.Fatalf("expected parent Doing, got %s", find(tr, 1).Status)
	}
	note := "waiting on answer"
	if _, err := tr.Update(chat.Key, sub.ID, Change{Note: &note, By: ByAgent}, t0); err != nil {
		t.Fatal(err)
	}
	if find(tr, sub.ID).Status != Open || find(tr, 2).Status != Open || find(tr, 1).Status != Open {
		t.Fatalf("all live children open should settle ancestors to Open: sub=%s #2=%s #1=%s", find(tr, sub.ID).Status, find(tr, 2).Status, find(tr, 1).Status)
	}
	// Reopening parent by person clears descendant notes so Stop blocks again.
	if _, err := tr.Update(chat.Key, 1, Change{Status: Open, By: ByPerson}, t0); err != nil {
		t.Fatal(err)
	}
	if find(tr, sub.ID).Note != "" {
		t.Fatalf("reopening parent must clear child/descendant notes, got %q", find(tr, sub.ID).Note)
	}
	// Dropping all children drops the parent.
	if _, err := tr.Update(chat.Key, sub.ID, Change{Status: Dropped, By: ByPerson}, t0); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.Update(chat.Key, 3, Change{Status: Dropped, By: ByPerson}, t0); err != nil {
		t.Fatal(err)
	}
	if find(tr, 2).Status != Dropped || find(tr, 1).Status != Dropped {
		t.Fatalf("all dropped children must drop parent: #2=%s #1=%s", find(tr, 2).Status, find(tr, 1).Status)
	}
	// Capture with empty Block must not clobber existing c.Block.
	noBlock := chat
	noBlock.Block = ""
	capture(t, tr, noBlock, Prompt{ID: "u2", Text: "Another ask", TS: at(2)})
	if c, _ := tr.Chat(chat.Key); c.Block != chat.Block {
		t.Fatalf("Capture clobbered Block: got %q, want %q", c.Block, chat.Block)
	}
}

func TestAddOnCarriedResetsCurrentChatBlocks(t *testing.T) {
	tr, _ := newTracker(t)
	capture(t, tr, chat, Prompt{ID: "u1", Text: "Carried ask", TS: at(1)})
	next := chat
	next.Key = "agent:sess-2"
	capture(t, tr, next, Prompt{ID: "v1", Text: "New ask", TS: at(2)})
	if d, err := tr.Stop(next.Key, false, t0); err != nil || !d.Block {
		t.Fatalf("stop: %+v %v", d, err)
	}
	if c, _ := tr.Chat(next.Key); c.Gate.Blocks != 1 {
		t.Fatalf("expected Blocks=1, got %d", c.Gate.Blocks)
	}
	if _, err := tr.Add(next.Key, 1, "sub-step on carried", ByAgent, t0); err != nil {
		t.Fatal(err)
	}
	if c, _ := tr.Chat(next.Key); c.Gate.Blocks != 0 {
		t.Fatalf("Add on carried parent must reset current chat Blocks, got %d", c.Gate.Blocks)
	}
}

func TestUnderResolvesSymlinks(t *testing.T) {
	tr, _ := newTracker(t)
	base := t.TempDir()
	realDir := filepath.Join(base, "real", "proj")
	if err := os.MkdirAll(realDir, 0o700); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(base, "link")
	if err := os.Symlink(filepath.Join(base, "real"), linkDir); err != nil {
		t.Fatal(err)
	}
	info := chat
	info.Cwd = filepath.Join(linkDir, "proj")
	capture(t, tr, info, Prompt{ID: "u1", Text: "Symlink ask", TS: at(1)})
	if got := tr.Under(realDir); len(got) != 1 || got[0].Key != chat.Key {
		t.Fatalf("Under(realDir) = %+v", got)
	}
	if got := tr.Under(filepath.Join(linkDir, "proj")); len(got) != 1 || got[0].Key != chat.Key {
		t.Fatalf("Under(linkDir/proj) = %+v", got)
	}
}
