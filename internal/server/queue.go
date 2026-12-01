package server

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"agentdesk/internal/agents"
	"agentdesk/internal/store"
)

// The engine keeps each chat's queue of messages waiting for its agent, on
// disk (store.QueueStore) and in the live state every page shows, and sends
// them itself (queuedrain.go), so they go out even with no page open and a
// relaunch of the app can never lose one. Every change is logged before it
// is saved. The page only shows the queue and asks for changes.

const (
	maxQueue   = 20       // messages waiting per chat
	maxDraft   = 80 << 10 // bytes of draft text per chat
	maxChips   = 20       // image chips per box
	maxChatKey = 200      // characters in a chat key
	maxNote    = 4 << 10  // bytes in one image chip's note
	maxPath    = 1024     // bytes in one image chip's path
	idBytes    = 6        // random bytes in a queued item's id
	timeLayout = time.RFC3339Nano
)

const (
	msgGone     = "that message is no longer in the queue"
	msgOnItsWay = "that message is already on its way to the agent"
)

var msgFull = fmt.Sprintf("Up to %d messages can wait in the queue.", maxQueue)

// flight is a message typed into an agent that it has not picked up yet.
type flight struct {
	id         string // the queued item, or "" for a message typed in directly
	text       string
	at         time.Time
	wasWorking bool
	seen       int    // times the transcript had the text when the send began
	reported   string // the agent's last report (registry updated_at) when it was sent
	wait       time.Duration
}

// settle holds the next message after a pickup until the agent reports
// again (its registry entry changes): the transcript can show a message
// before the state shows the agent working, and a stale idle must not
// send the next one into the same prompt.
type settle struct {
	reported string
	until    time.Time
}

// line is a chat's sending state, kept in memory only.
type line struct {
	busy    bool // a send is running
	flight  *flight
	settle  *settle
	retryAt time.Time
}

// holds reports whether l keeps the next message back.
func (l line) holds() bool { return l.busy || l.flight != nil || l.settle != nil }

type outbox struct {
	mu      sync.Mutex
	store   *store.QueueStore
	dir     string
	state   store.QueueState
	drafts  store.Drafts
	noSave  error // drafts.json could not be read: never write over it
	lines   map[string]line
	problem string // the last failure the engine should report
	now     func() time.Time
	send    func(agents.Agent, string) error
	screen  func(agents.Agent) (string, error)
	spawn   func(func()) // runs a send off the caller's goroutine (tests run it in place)
}

func newOutbox(dir string) *outbox {
	o := &outbox{
		store: store.NewQueueStore(dir), dir: dir, lines: map[string]line{},
		now: time.Now, send: agents.Send, screen: agents.Capture, spawn: func(f func()) { go f() },
	}
	st, err := o.store.Load()
	o.state = st
	if err != nil {
		o.note("Loading the message queue: " + err.Error())
	}
	d, err := store.LoadDrafts(dir)
	if d == nil {
		d, o.noSave = store.Drafts{}, err
	}
	o.drafts = d
	if err != nil {
		o.note("Loading message drafts: " + err.Error())
	}
	return o
}

// note keeps a problem for the engine to report, and logs it (caller holds o.mu).
func (o *outbox) note(msg string) {
	o.problem = msg
	log.Print(msg)
}

// recordProblem records a problem safely from outside o.mu.
func (o *outbox) recordProblem(msg string) {
	o.mu.Lock()
	o.note(msg)
	o.mu.Unlock()
}

// takeProblem returns the problem kept since the last call, if any.
func (o *outbox) takeProblem() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	p := o.problem
	o.problem = ""
	return p
}

func newItemID() string {
	buf := make([]byte, idBytes)
	_, _ = rand.Read(buf) // crypto/rand does not fail on macOS
	return "q" + hex.EncodeToString(buf)
}

func (o *outbox) stamp() string { return o.now().UTC().Format(timeLayout) }

// items is a copy of chat key's queue.
func (o *outbox) items(key string) []store.QueueItem {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]store.QueueItem{}, o.state.Chats[key]...) // never null to a client
}

// keys lists chats with a queue or a message on its way.
func (o *outbox) keysLocked() []string {
	var out []string
	for k := range o.state.Chats {
		out = append(out, k)
	}
	for k, l := range o.lines {
		if _, queued := o.state.Chats[k]; !queued && l.holds() {
			out = append(out, k)
		}
	}
	return out
}

func (o *outbox) keys() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.keysLocked()
}

// withChat returns a copy of the state with next as key's queue.
func withChat(st store.QueueState, key string, next []store.QueueItem) store.QueueState {
	out := store.QueueState{Version: st.Version, Chats: store.Queues{}, Imported: map[string]string{}}
	for k, v := range st.Chats {
		out.Chats[k] = v
	}
	for k, v := range st.Imported {
		out.Imported[k] = v
	}
	if len(next) == 0 {
		delete(out.Chats, key)
	} else {
		out.Chats[key] = next
	}
	return out
}

// commitLocked logs events, then saves next as key's queue. strict is for
// a change someone asked for: any failure leaves the queue as it was and is
// returned, so the page keeps the text. The engine's own steps (strict
// false) stand in memory even when the disk refuses; the failure is kept
// for the engine to report.
func (o *outbox) commitLocked(key string, st store.QueueState, events []store.QueueEvent, strict bool) error {
	for _, ev := range events {
		ev.Key = key
		if err := o.store.Log(ev); err != nil {
			if strict {
				return fmt.Errorf("writing the queue log: %w", err)
			}
			o.note("Writing the queue log: " + err.Error())
		}
	}
	if err := o.store.Save(st); err != nil {
		if strict {
			return err
		}
		o.note("Saving the message queue: " + err.Error())
	}
	o.state = st
	return nil
}

func indexOf(items []store.QueueItem, id string) int {
	for i, q := range items {
		if q.ID == id {
			return i
		}
	}
	return -1
}

func without(items []store.QueueItem, id string) []store.QueueItem {
	out := make([]store.QueueItem, 0, len(items))
	for _, q := range items {
		if q.ID != id {
			out = append(out, q)
		}
	}
	return out
}

func replacedAt(items []store.QueueItem, i int, q store.QueueItem) []store.QueueItem {
	out := append([]store.QueueItem(nil), items...)
	out[i] = q
	return out
}

// onItsWayLocked reports whether q is being sent or waits for its pickup.
func (o *outbox) onItsWayLocked(key string, q store.QueueItem) bool {
	l := o.lines[key]
	return q.State != store.ItemWaiting && (l.busy || (l.flight != nil && l.flight.id == q.ID))
}

// waitingItem finds id in key's queue, ready to change: still waiting.
func (o *outbox) waitingItem(key, id string) ([]store.QueueItem, int, error) {
	items := o.state.Chats[key]
	i := indexOf(items, id)
	if i < 0 {
		return nil, -1, fail(http.StatusNotFound, msgGone)
	}
	if items[i].State != store.ItemWaiting {
		return nil, -1, fail(http.StatusConflict, msgOnItsWay)
	}
	return items, i, nil
}

// add puts text at the end of key's queue.
func (o *outbox) add(key, text string) (store.QueueItem, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	items := o.state.Chats[key]
	if len(items) >= maxQueue {
		return store.QueueItem{}, fail(http.StatusConflict, msgFull)
	}
	q := store.QueueItem{ID: newItemID(), Text: text, Added: o.stamp(), State: store.ItemWaiting}
	next := append(append([]store.QueueItem(nil), items...), q)
	err := o.commitLocked(key, withChat(o.state, key, next), []store.QueueEvent{{Event: "added", ID: q.ID, Text: text}}, true)
	return q, err
}

// remove takes a message out of the queue, unless it is on its way. One
// left mid-send by an earlier run can go: nothing is sending it.
func (o *outbox) remove(key, id string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	items := o.state.Chats[key]
	i := indexOf(items, id)
	if i < 0 {
		return fail(http.StatusNotFound, msgGone)
	}
	if o.onItsWayLocked(key, items[i]) {
		return fail(http.StatusConflict, msgOnItsWay)
	}
	return o.commitLocked(key, withChat(o.state, key, without(items, id)), []store.QueueEvent{{Event: "removed", ID: id}}, true)
}

// edit changes a waiting message's text.
func (o *outbox) edit(key, id, text string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	items, i, err := o.waitingItem(key, id)
	if err != nil {
		return err
	}
	q := items[i]
	q.Text, q.Error = text, ""
	return o.commitLocked(key, withChat(o.state, key, replacedAt(items, i, q)), []store.QueueEvent{{Event: "edited", ID: id, Text: text}}, true)
}

// first moves a waiting message to the front, behind any on their way, and
// lets it go at once (no wait left over from a refused send).
func (o *outbox) first(key, id string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	items, i, err := o.waitingItem(key, id)
	if err != nil {
		return err
	}
	q := items[i]
	rest := without(items, id)
	at := 0
	for at < len(rest) && rest[at].State != store.ItemWaiting {
		at++
	}
	next := append(append(append([]store.QueueItem(nil), rest[:at]...), q), rest[at:]...)
	if err := o.commitLocked(key, withChat(o.state, key, next), []store.QueueEvent{{Event: "moved", ID: id, Note: "to the front"}}, true); err != nil {
		return err
	}
	l := o.lines[key]
	l.retryAt = time.Time{}
	o.lines[key] = l
	return nil
}

// pull takes a waiting message back to edit (id, or the newest when id is
// empty): it leaves the queue and joins the chat's draft in the same step,
// after anything already there, so it is never in neither.
func (o *outbox) pull(key, id string) (string, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	items := o.state.Chats[key]
	if len(items) == 0 {
		return "", fail(http.StatusNotFound, "nothing is waiting in the queue")
	}
	if id == "" {
		id = items[len(items)-1].ID
	}
	items, i, err := o.waitingItem(key, id)
	if err != nil {
		return "", err
	}
	q := items[i]
	if err := o.commitLocked(key, withChat(o.state, key, without(items, id)), []store.QueueEvent{{Event: "pulled", ID: q.ID, Text: q.Text}}, true); err != nil {
		return "", err
	}
	d := o.drafts[key]
	d.Text = joinDraft(d.Text, q.Text)
	if err := o.saveDraftLocked(key, d); err != nil {
		o.note("Saving the draft taken back from the queue: " + err.Error())
	}
	return q.Text, nil
}

// joinDraft puts text after what a draft already holds, a blank line between.
func joinDraft(draft, text string) string {
	if strings.TrimSpace(draft) == "" {
		return text
	}
	return strings.TrimRight(draft, " \t\r\n") + "\n\n" + text
}

// combine merges every waiting message into one, in order, separated by
// blank lines, where the first of them stood. Messages on their way stay.
func (o *outbox) combine(key string) (store.QueueItem, int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	items := o.state.Chats[key]
	var parts, ids []string
	for _, q := range items {
		if q.State == store.ItemWaiting {
			parts, ids = append(parts, strings.TrimRight(q.Text, " \t\r\n")), append(ids, q.ID)
		}
	}
	if len(parts) < 2 {
		return store.QueueItem{}, 0, fail(http.StatusConflict, "there are not two waiting messages to combine")
	}
	text := strings.Join(parts, "\n\n")
	if len(text) > maxMessage {
		return store.QueueItem{}, 0, fail(http.StatusConflict, "combined, the messages would be too long to send as one")
	}
	merged := store.QueueItem{ID: newItemID(), Text: text, Added: o.stamp(), State: store.ItemWaiting}
	next := make([]store.QueueItem, 0, len(items)-len(parts)+1)
	for _, q := range items {
		switch {
		case q.State != store.ItemWaiting:
			next = append(next, q)
		case q.ID == ids[0]:
			next = append(next, merged)
		}
	}
	ev := store.QueueEvent{Event: "combined", ID: merged.ID, Text: text, Note: "from " + strings.Join(ids, ",")}
	err := o.commitLocked(key, withChat(o.state, key, next), []store.QueueEvent{ev}, true)
	return merged, len(parts), err
}
