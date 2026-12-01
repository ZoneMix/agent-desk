package todos

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"
)

// A chat seen this soon after tracking first began was already running:
// its messages without a time (Grok's) go on record as earlier.
const launchWindow = 2 * time.Minute

// The same words twice this close together are one message recorded twice.
const echoWindow = 2 * time.Minute

// hookMsgPrefix marks a request captured from a live prompt hook before the
// transcript has flushed it, so a later transcript read upgrades its Msg id.
const hookMsgPrefix = "hook:"

// Prompt is one message the person sent, as the transcript has it.
type Prompt struct {
	ID   string // the transcript's id for it; empty when it has none
	Text string
	TS   string // RFC 3339; empty when the transcript has no times
}

// Info names the chat the prompts belong to.
type Info struct {
	Key, Block, Agent, Cwd, Title string
}

func fingerprint(p Prompt) string {
	if p.ID != "" {
		return p.ID
	}
	sum := sha256.Sum256([]byte(p.TS + "\n" + p.Text))
	return "h" + hex.EncodeToString(sum[:8])
}

func hookFingerprint(p Prompt, now time.Time) string {
	ts := p.TS
	if ts == "" {
		ts = now.UTC().Format(time.RFC3339Nano)
	}
	sum := sha256.Sum256([]byte(ts + "\n" + clean(p.Text, maxText)))
	return hookMsgPrefix + hex.EncodeToString(sum[:8])
}

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// applyInfo updates non-empty metadata fields on c without clobbering existing values.
func applyInfo(c *Chat, info Info) bool {
	changed := false
	if info.Block != "" && c.Block != info.Block {
		c.Block, changed = info.Block, true
	}
	if info.Agent != "" && c.Agent != info.Agent {
		c.Agent, changed = info.Agent, true
	}
	if info.Cwd != "" && c.Cwd != info.Cwd {
		c.Cwd, changed = info.Cwd, true
	}
	if info.Title != "" && c.Title != info.Title {
		c.Title, changed = info.Title, true
	}
	return changed
}

// earlier reports whether p was sent before tracking began.
func (t *Tracker) earlier(p Prompt, firstSight bool, now time.Time) bool {
	if at, err := time.Parse(time.RFC3339Nano, p.TS); err == nil {
		return at.Before(t.started)
	}
	return firstSight && now.Sub(t.started) < launchWindow
}

// Capture records the prompts not seen before as requests in chat info.Key
// and returns how many it added. A new chat carries on from the latest
// session in the same pane and folder that still has open requests.
func (t *Tracker) Capture(info Info, prompts []Prompt, now time.Time) (int, error) {
	if info.Key == "" {
		return 0, errors.New("no chat key")
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	old, exists := t.chats[info.Key]
	c := old.clone()
	if !exists {
		c = Chat{Key: info.Key, Created: stamp(now), Prev: t.previousLocked(info)}
	}
	seen := map[string]bool{}
	for _, it := range c.Items {
		seen[it.Msg] = true
	}
	added, upgraded := 0, false
	for _, p := range prompts {
		fp := fingerprint(p)
		if seen[fp] {
			continue
		}
		if idx := c.matchMessage(p, now, false); idx >= 0 {
			if strings.HasPrefix(c.Items[idx].Msg, hookMsgPrefix) {
				upgradeHookMsg(c.Items, c.Items[idx].Msg, fp, p.TS)
				upgraded = true
				seen[fp] = true
			}
			continue
		}
		seen[fp] = true
		c.Items = t.appendPrompt(c.Items, p, fp, t.earlier(p, !exists, now), now)
		added++
	}
	changed := applyInfo(&c, info) || upgraded
	if added == 0 && exists && !changed {
		return 0, nil
	}
	if added > 0 || !exists {
		c.Updated = stamp(now)
	}
	return added, t.saveLocked(c.settled())
}

// CapturePrompt records a live prompt from a hook immediately (before the
// transcript flushes), marks its open leaf request(s) as Doing, and returns
// the message's request IDs (parent and any parts).
func (t *Tracker) CapturePrompt(info Info, p Prompt, now time.Time) ([]int, error) {
	if info.Key == "" {
		return nil, errors.New("no chat key")
	}
	if clean(p.Text, maxText) == "" {
		return nil, nil
	}
	if p.TS == "" {
		p.TS = now.UTC().Format(time.RFC3339Nano)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	old, exists := t.chats[info.Key]
	c := old.clone()
	if !exists {
		c = Chat{Key: info.Key, Created: stamp(now), Prev: t.previousLocked(info)}
	}
	changed := applyInfo(&c, info)
	msg := ""
	if idx := c.matchMessage(p, now, true); idx >= 0 {
		msg = c.Items[idx].Msg
	} else {
		msg = hookFingerprint(p, now)
		c.Items = t.appendPrompt(c.Items, p, msg, false, now)
		changed = true
	}
	ids, started := startMessageLeaves(&c, msg, now)
	if started {
		changed = true
	}
	if changed || !exists {
		c.Updated = stamp(now)
		if err := t.saveLocked(c.settled()); err != nil {
			return nil, err
		}
	}
	return ids, nil
}

func startMessageLeaves(c *Chat, msg string, now time.Time) ([]int, bool) {
	parents := c.parents()
	var ids []int
	started := false
	for i := range c.Items {
		if c.Items[i].Msg != msg {
			continue
		}
		ids = append(ids, c.Items[i].ID)
		if !parents[c.Items[i].ID] && !c.Items[i].Earlier && c.Items[i].Status == Open {
			c.Items[i].Status = Doing
			c.Items[i].Updated = stamp(now)
			c.Items[i].By = ByAgent
			started = true
		}
	}
	return ids, started
}

func upgradeHookMsg(items []Item, oldMsg, newMsg, newTS string) {
	for i := range items {
		if items[i].Msg == oldMsg {
			items[i].Msg = newMsg
			if newTS != "" {
				items[i].Asked = newTS
			}
		}
	}
}

// matchMessage returns the index of a top-level person item already on record
// for p (same cleaned words within echoWindow), or -1. When onlyUnfinished is
// true, completed or dropped items are ignored.
func (c Chat) matchMessage(p Prompt, now time.Time, onlyUnfinished bool) int {
	at, err := time.Parse(time.RFC3339Nano, p.TS)
	hasTS := err == nil
	words := squash(clean(p.Text, maxText))
	for i, it := range c.Items {
		if it.From != FromPerson || it.Parent != 0 || it.Msg == "" {
			continue
		}
		if onlyUnfinished && it.Status != Open && it.Status != Doing {
			continue
		}
		if squash(it.Text) != words {
			continue
		}
		asked, aerr := time.Parse(time.RFC3339Nano, it.Asked)
		if aerr != nil {
			continue
		}
		ref := at
		if !hasTS {
			if !strings.HasPrefix(it.Msg, hookMsgPrefix) {
				continue
			}
			ref = now
		}
		if ref.Sub(asked) < echoWindow && asked.Sub(ref) < echoWindow {
			return i
		}
	}
	return -1
}

// previousLocked is the latest other session in the same pane and folder
// that still has unfinished requests.
func (t *Tracker) previousLocked(info Info) string {
	best := Chat{}
	wantCwd := resolveDir(info.Cwd)
	for _, c := range t.chats {
		if c.Key == info.Key || info.Block == "" || c.Block != info.Block || resolveDir(c.Cwd) != wantCwd || len(t.pendingLocked(c.Key)) == 0 {
			continue
		}
		if c.Updated > best.Updated {
			best = c
		}
	}
	return best.Key
}

// appendPrompt adds a message as one request, or as a message with a request
// per part when it is a list.
func (t *Tracker) appendPrompt(items []Item, p Prompt, fp string, earlier bool, now time.Time) []Item {
	asked := p.TS
	if asked == "" {
		asked = stamp(now)
	}
	base := Item{From: FromPerson, Status: Open, Earlier: earlier, Msg: fp, Asked: asked, Updated: stamp(now)}
	whole := base
	whole.ID, whole.Text = t.next, clean(p.Text, maxText)
	t.next++
	items = append(items, whole)
	for _, part := range Split(p.Text) {
		it := base
		it.ID, it.Parent, it.Text = t.next, whole.ID, clean(part, maxText)
		t.next++
		items = append(items, it)
	}
	return items
}

// Change is an edit to one request. Empty fields stay as they are.
type Change struct {
	Status string
	Note   *string
	Text   *string
	By     string
}

var (
	ErrNoItem      = errors.New("no such request in this chat")
	ErrBadStatus   = errors.New("status must be open, doing, done or dropped")
	ErrPersonOnly  = errors.New("only the person can drop a request or change its words")
	ErrEmptyText   = errors.New("a request needs some text")
	errNotChanging = errors.New("nothing to change")
)

// Update changes request id, found in chat key or a session it carries on
// from. A message's status passes to its unfinished parts. The agent may
// start, finish, reopen and annotate; dropping and rewording are the
// person's.
func (t *Tracker) Update(key string, id int, ch Change, now time.Time) (Owned, error) {
	if ch.Status != "" && !validStatus(ch.Status) {
		return Owned{}, ErrBadStatus
	}
	if ch.By == ByAgent && (ch.Status == Dropped || ch.Text != nil) {
		return Owned{}, ErrPersonOnly
	}
	if ch.Status == "" && ch.Note == nil && ch.Text == nil {
		return Owned{}, errNotChanging
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, c := range t.chainLocked(key) {
		i := c.index(id)
		if i < 0 {
			continue
		}
		next, err := applyChange(c.clone(), i, ch, now)
		if err != nil {
			return Owned{}, err
		}
		if ch.By == ByAgent {
			next.Gate.Blocks = 0
			if c.Key != key {
				t.resetBlocksLocked(key)
			}
		}
		next = next.settled()
		if err := t.saveLocked(next); err != nil {
			return Owned{}, err
		}
		return Owned{Item: next.Items[next.index(id)], Chat: next.Key, Carried: next.Key != key}, nil
	}
	return Owned{}, ErrNoItem
}

func (t *Tracker) resetBlocksLocked(key string) {
	c, ok := t.chats[key]
	if !ok || c.Gate.Blocks == 0 {
		return
	}
	c = c.clone()
	c.Gate.Blocks = 0
	_ = t.saveLocked(c) // a lost reset only means the check may give up a turn early
}

func applyChange(c Chat, i int, ch Change, now time.Time) (Chat, error) {
	it := c.Items[i]
	if ch.Text != nil {
		text := clean(*ch.Text, maxText)
		if text == "" {
			return c, ErrEmptyText
		}
		it.Text = text
	}
	if ch.Note != nil {
		it.Note = oneLine(*ch.Note, maxNote)
		if ch.By == ByAgent && ch.Status == "" && it.Status == Doing && it.Note != "" {
			it.Status = Open
		}
	}
	if ch.Status != "" {
		wasEarlier := it.Earlier
		it.Status = ch.Status
		it.Earlier = false // actively updated: it counts now
		reopenClear := ch.By == ByPerson && ch.Status == Open && ch.Note == nil
		if reopenClear {
			it.Note = "" // reopened: the agent's old word on it no longer explains it
		}
		desc := c.descendants(it.ID)
		for j, part := range c.Items {
			if !desc[part.ID] {
				continue
			}
			if wasEarlier && part.Earlier {
				c.Items[j].Earlier = false // keep promoted parent and its parts in the same section
			}
			if cascades(part.Status, ch.Status) {
				c.Items[j].Status, c.Items[j].Earlier, c.Items[j].Updated, c.Items[j].By = ch.Status, false, stamp(now), ch.By
			}
			if reopenClear {
				c.Items[j].Note = ""
			}
		}
	}
	it.Updated, it.By = stamp(now), ch.By
	c.Items[i] = it
	c.Updated = stamp(now)
	return c, nil
}

// cascades reports whether a message moving to status takes a part in from
// along: finishing or dropping it closes the parts still open, reopening it
// opens the closed ones.
func cascades(from, to string) bool {
	unfinished := from == Open || from == Doing
	switch to {
	case Done, Dropped:
		return unfinished
	case Open:
		return !unfinished
	}
	return false
}

// Add records a new request in chat key: a sub-item of parent (0 for none).
func (t *Tracker) Add(key string, parent int, text, by string, now time.Time) (Owned, error) {
	text = clean(text, maxText)
	if text == "" {
		return Owned{}, ErrEmptyText
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	owner := key
	if parent > 0 {
		owner = ""
		for _, c := range t.chainLocked(key) {
			if c.index(parent) >= 0 {
				owner = c.Key
			}
		}
		if owner == "" {
			return Owned{}, ErrNoItem
		}
	}
	c, ok := t.chats[owner]
	if !ok {
		return Owned{}, ErrNoChat
	}
	c = c.clone()
	from := FromAgent
	if by == ByPerson {
		from = FromPerson
	}
	it := Item{ID: t.next, Parent: parent, Text: text, Status: Open, From: from, Asked: stamp(now), Updated: stamp(now), By: by}
	t.next++
	c.Items = append(c.Items, it)
	if by == ByAgent {
		c.Gate.Blocks = 0
		if owner != key {
			t.resetBlocksLocked(key)
		}
	}
	c.Updated = stamp(now)
	next := c.settled()
	if err := t.saveLocked(next); err != nil {
		return Owned{}, err
	}
	return Owned{Item: it, Chat: owner, Carried: owner != key}, nil
}

// IsNoop reports whether err only means the change changed nothing.
func IsNoop(err error) bool { return errors.Is(err, errNotChanging) }
