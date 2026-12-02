package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"agentdesk/internal/acp"
	"agentdesk/internal/agents"
	"agentdesk/internal/screen"
	"agentdesk/internal/store"
	"agentdesk/internal/transcript"
)

// Sending the queue: the first message goes only when the agent is at its
// prompt (in its pane, idle or done, and no prompt on its screen), marked
// sending before the send begins. It leaves the queue only once the agent
// has picked it up: it turned to working, or the transcript gained it, or
// pickupWait passed. The next goes only once the agent has also reported
// since (or pickupWait passed), so two messages never land in one prompt. A refused send waits retryWait before the next try.
// A message an earlier run left on its way is checked against the
// transcript once the agent is free: sent again only if it never arrived.

const (
	pickupWait  = 30 * time.Second // stop waiting for a pickup after this
	retryWait   = 15 * time.Second // after a refused send, wait this long before trying again
	commandWait = 3 * time.Second  // a command typed in directly holds the queue this long at most
)

var (
	errPromptOpen = errors.New("a prompt is open on the agent's screen")
	errQueueAhead = "a queued message is on its way to this agent, or waiting; queue this one instead"
)

// chatNow is what the queue needs to know about a chat's agent right now.
type chatNow struct {
	agent    agents.Agent
	isACP    bool
	acpSess  *acp.Session
	state    string   // as the page shows it
	sendable bool     // ready to accept a message now
	reported string   // agent updated_at or ACP revision marker
	read     bool     // its transcript has been read, so counts are real
	users    []string // its user messages, whitespace aside
}

// norm compares message text with the transcript's, whitespace aside.
func norm(s string) string { return strings.Join(strings.Fields(s), " ") }

// count is how often the transcript has text as the user's: a repeat of an
// earlier prompt counts as arrived only when that number grows.
func (c chatNow) count(text string) int {
	n, want := 0, norm(text)
	for _, u := range c.users {
		if u == want {
			n++
		}
	}
	return n
}

func userTexts(msgs []transcript.Message) []string {
	var out []string
	for _, m := range msgs {
		if m.Kind == transcript.KindUser {
			out = append(out, norm(m.Text))
		}
	}
	return out
}

// chatsNow describes the agents behind keys; a chat whose agent is
// not running is left out (its queue waits, it is never dropped).
func (e *Engine) chatsNow(keys []string) map[string]chatNow {
	out := map[string]chatNow{}
	if m := e.acpManager(); m != nil {
		for _, k := range keys {
			if !isACPKey(k) {
				continue
			}
			if sess, ok := m.Get(k); ok {
				snap := sess.State()
				msgs, _ := sess.Messages()
				out[k] = chatNow{
					isACP:    true,
					acpSess:  sess,
					state:    snap.State,
					sendable: acpSendable(snap.State),
					reported: strconv.FormatInt(snap.Size, 10),
					read:     true,
					users:    userTexts(msgs),
				}
				continue
			}
			if snap, ok := m.Snapshot(k); ok {
				msgs, _, _ := m.Messages(k)
				out[k] = chatNow{
					isACP:    true,
					state:    snap.State,
					sendable: acpSendable(snap.State),
					reported: strconv.FormatInt(snap.Size, 10),
					read:     true,
					users:    userTexts(msgs),
				}
			}
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, k := range keys {
		if isACPKey(k) {
			continue
		}
		a := e.agentLocked(k)
		if a == nil {
			continue
		}
		t, read := e.scripts[k]
		if e.paths[k] == "" {
			read = true // no transcript to wait for
		}
		out[k] = chatNow{
			agent:    *a,
			state:    effectiveState(*a, t),
			sendable: a.Sendable(),
			reported: a.UpdatedAt,
			read:     read,
			users:    userTexts(t.Messages),
		}
	}
	return out
}

// userCount is how often key's transcript has text as the user's.
func (e *Engine) userCount(key, text string) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return chatNow{users: userTexts(e.scripts[key].Messages)}.count(text)
}

// delivery is one queued message to type into its agent.
type delivery struct {
	key, id, text string
	agent         agents.Agent
	isACP         bool
	acpSess       *acp.Session
	reported      string
	seen          int
	wasWorking    bool
}

// settled ends a settle once the agent has reported since the send,
// or the pickup wait has passed (an agent whose hooks never report).
func settled(s *settle, c chatNow, found bool, now time.Time) bool {
	return !now.Before(s.until) || (found && c.reported != s.reported)
}

// drainQueues sends the next message of each chat whose agent is free.
func (e *Engine) drainQueues() {
	keys := e.queue.keys()
	if len(keys) == 0 {
		return
	}
	now := e.chatsNow(keys)
	sends, changed := e.queue.step(now)
	for _, d := range sends {
		e.queue.spawn(func() { e.deliver(d) })
	}
	if changed {
		e.publish()
	}
}

// deliver types one queued message, after checking the screen holds no
// prompt that would take the text as its answer.
func (e *Engine) deliver(d delivery) {
	var err error
	if d.isACP {
		err = e.deliverACP(d)
	} else {
		err = e.queue.gate(d.agent)
		if err == nil {
			err = e.queue.send(d.agent, d.text)
		}
	}
	e.queue.finish(d, err)
	if err != nil {
		log.Printf("queued message %q for %q not sent yet: %v", d.id, d.key, err)
	} else {
		log.Printf("sent queued message %q to %q", d.id, d.key)
	}
	e.publish()
	if d.isACP {
		if err == nil {
			e.drainQueues()
		}
		return
	}
	e.Poke() // the agent's state changes soon
}

func (e *Engine) deliverACP(d delivery) error {
	sess := d.acpSess
	if sess == nil {
		m := e.acpManager()
		if m == nil {
			return acp.ErrNotFound
		}
		ctx, cancel := context.WithTimeout(context.Background(), pickupWait)
		defer cancel()
		var err error
		sess, err = m.GetOrResume(ctx, d.key)
		if err != nil {
			return err
		}
	}
	snap := sess.State()
	if !acpSendable(snap.State) {
		return errBusy
	}
	if err := sess.Send(d.text); err != nil {
		return err
	}
	e.captureACPPrompt(snap, d.text)
	return nil
}

// gate refuses a send while a prompt is on the agent's screen. It reads
// the screen itself: the engine only follows prompts while a page watches.
func (o *outbox) gate(a agents.Agent) error {
	text, err := o.screen(a)
	if err != nil {
		return fmt.Errorf("reading the agent's screen: %w", err)
	}
	if screen.ParsePrompt(text) != nil {
		return errPromptOpen
	}
	return nil
}

func pickedUp(f flight, c chatNow, found bool, now time.Time) bool {
	if now.Sub(f.at) > f.wait {
		return true
	}
	return found && ((c.state == "working" && !f.wasWorking) || c.count(f.text) > f.seen)
}

// step settles pickups and starts at most one send per chat.
func (o *outbox) step(chats map[string]chatNow) ([]delivery, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	now := o.now()
	var out []delivery
	changed := false
	for _, key := range o.keysLocked() {
		c, found := chats[key]
		d, ch := o.stepChatLocked(key, c, found, now)
		changed = changed || ch
		if d != nil {
			out = append(out, *d)
		}
	}
	return out, changed
}

func (o *outbox) stepChatLocked(key string, c chatNow, found bool, now time.Time) (*delivery, bool) {
	l := o.lines[key]
	changed := false
	if l.flight != nil && pickedUp(*l.flight, c, found, now) {
		f := *l.flight
		l.flight = nil
		l.settle = &settle{reported: f.reported, until: f.at.Add(f.wait)}
		changed = true
		if f.id != "" && indexOf(o.state.Chats[key], f.id) >= 0 {
			_ = o.commitLocked(key, withChat(o.state, key, without(o.state.Chats[key], f.id)), // not strict: failures are noted
				[]store.QueueEvent{{Event: "delivered", ID: f.id}}, false)
		}
	}
	if l.settle != nil && settled(l.settle, c, found, now) {
		l.settle = nil
	}
	o.lines[key] = l
	items := o.state.Chats[key]
	if l.holds() || len(items) == 0 || !found || !c.sendable {
		return nil, changed
	}
	first := items[0]
	if first.State != store.ItemWaiting {
		// Left on its way by an earlier run: decide once the transcript is read.
		if !c.read {
			return nil, changed
		}
		if c.count(first.Text) > first.Seen {
			_ = o.commitLocked(key, withChat(o.state, key, items[1:]), // not strict: failures are noted
				[]store.QueueEvent{{Event: "arrived", ID: first.ID, Note: "found in the transcript after a restart"}}, false)
			return nil, true
		}
		first.State, first.SentAt = store.ItemWaiting, ""
		changed = true
	}
	if now.Before(l.retryAt) {
		if changed {
			_ = o.commitLocked(key, withChat(o.state, key, replacedAt(items, 0, first)), nil, false) // not strict: failures are noted
		}
		return nil, changed
	}
	marked := first
	marked.State, marked.Seen, marked.Error = store.ItemSending, c.count(first.Text), ""
	_ = o.commitLocked(key, withChat(o.state, key, replacedAt(items, 0, marked)), // not strict: failures are noted
		[]store.QueueEvent{{Event: "sending", ID: first.ID}}, false)
	l.busy = true
	o.lines[key] = l
	return &delivery{key: key, id: first.ID, text: first.Text, agent: c.agent, isACP: c.isACP, acpSess: c.acpSess, reported: c.reported, seen: marked.Seen, wasWorking: c.state == "working"}, true
}

// finish records how a send went: sent waits for its pickup; refused goes
// back to waiting, with the reason, until retryWait has passed.
func (o *outbox) finish(d delivery, err error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	now := o.now()
	l := o.lines[d.key]
	l.busy = false
	items := o.state.Chats[d.key]
	i := indexOf(items, d.id)
	if err == nil {
		l.flight = &flight{id: d.id, text: d.text, at: now, wasWorking: d.wasWorking, seen: d.seen, reported: d.reported, wait: pickupWait}
	} else {
		l.retryAt = now.Add(retryWait)
	}
	o.lines[d.key] = l
	if i < 0 {
		return
	}
	q := items[i]
	ev := store.QueueEvent{Event: "sent", ID: d.id}
	if err == nil {
		q.State, q.SentAt = store.ItemSent, now.UTC().Format(timeLayout)
	} else {
		q.State, q.Error = store.ItemWaiting, err.Error()
		ev = store.QueueEvent{Event: "refused", ID: d.id, Note: err.Error()}
	}
	_ = o.commitLocked(d.key, withChat(o.state, d.key, replacedAt(items, i, q)), []store.QueueEvent{ev}, false) // not strict: failures are noted
}

// claim reserves key's agent for a message typed in directly; false when
// the queue has one on its way or waiting, which would share its prompt.
func (o *outbox) claim(key string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	l := o.lines[key]
	if l.holds() || len(o.state.Chats[key]) > 0 {
		return false
	}
	l.busy = true
	o.lines[key] = l
	return true
}

// release ends a claim; f is the message on its way, or nil if none went.
func (o *outbox) release(key string, f *flight) {
	o.mu.Lock()
	defer o.mu.Unlock()
	l := o.lines[key]
	l.busy, l.flight = false, f
	o.lines[key] = l
}

// sendDirect types text into the agent now, sharing the queue's rule that
// one message goes at a time: refused while the queue holds the chat, and
// holding the queue until the agent picks the text up (at most wait).
func (e *Engine) sendDirect(key string, a agents.Agent, text string, wait time.Duration) error {
	if !e.queue.claim(key) {
		return fail(http.StatusConflict, errQueueAhead)
	}
	seen := e.userCount(key, text)
	err := e.queue.send(a, text)
	var f *flight
	if err == nil {
		f = &flight{text: text, at: e.queue.now(), wasWorking: a.State == "working", seen: seen, reported: a.UpdatedAt, wait: wait}
	}
	e.queue.release(key, f)
	return err
}

// withQueueHeld runs fn while the chat's queue sends nothing: for a change
// that drives the agent's own menus (the model picker), so no queued message
// is typed into them meanwhile.
func (e *Engine) withQueueHeld(key string, fn func() error) error {
	if !e.queue.claim(key) {
		return fail(http.StatusConflict, errQueueAhead)
	}
	err := fn()
	e.queue.release(key, nil)
	return err
}
