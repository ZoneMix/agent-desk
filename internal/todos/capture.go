package todos

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"
)

// A chat seen this soon after tracking first began was already running:
// its messages without a time (Grok's) go on record as earlier.
const launchWindow = 2 * time.Minute

// The same words twice this close together are one message recorded twice.
const echoWindow = 2 * time.Minute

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

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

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
	added := 0
	for _, p := range prompts {
		fp := fingerprint(p)
		if seen[fp] || c.sameMessage(p) {
			continue
		}
		seen[fp] = true
		c.Items = t.appendPrompt(c.Items, p, fp, t.earlier(p, !exists, now), now)
		added++
	}
	changed := c.Block != info.Block || c.Agent != info.Agent || c.Cwd != info.Cwd || (info.Title != "" && c.Title != info.Title)
	if added == 0 && exists && !changed {
		return 0, nil
	}
	c.Block, c.Agent, c.Cwd = info.Block, info.Agent, info.Cwd
	if info.Title != "" {
		c.Title = info.Title
	}
	if added > 0 || !exists {
		c.Updated = stamp(now)
	}
	return added, t.saveLocked(c.settled())
}

// sameMessage reports whether p is already on record under another id: the
// same words, sent within echoWindow (a message Claude Code records twice).
func (c Chat) sameMessage(p Prompt) bool {
	at, err := time.Parse(time.RFC3339Nano, p.TS)
	if err != nil {
		return false
	}
	words := squash(p.Text)
	for _, it := range c.Items {
		if it.From != FromPerson || it.Parent != 0 || it.Msg == "" {
			continue
		}
		asked, err := time.Parse(time.RFC3339Nano, it.Asked)
		if err == nil && (at.Sub(asked) < echoWindow && asked.Sub(at) < echoWindow) && squash(it.Text) == words {
			return true
		}
	}
	return false
}

// previousLocked is the latest other session in the same pane and folder
// that still has unfinished requests.
func (t *Tracker) previousLocked(info Info) string {
	best := Chat{}
	for _, c := range t.chats {
		if c.Key == info.Key || info.Block == "" || c.Block != info.Block || c.Cwd != info.Cwd || len(t.pendingLocked(c.Key)) == 0 {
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
	}
	if ch.Status != "" {
		wasEarlier := it.Earlier
		it.Status = ch.Status
		it.Earlier = false // actively updated: it counts now
		if ch.By == ByPerson && ch.Status == Open && ch.Note == nil {
			it.Note = "" // reopened: the agent's old word on it no longer explains it
		}
		for j, part := range c.Items {
			if part.Parent != it.ID {
				continue
			}
			if wasEarlier && part.Earlier {
				c.Items[j].Earlier = false // keep promoted parent and its parts in the same section
			}
			if cascades(part.Status, ch.Status) {
				c.Items[j].Status, c.Items[j].Earlier, c.Items[j].Updated, c.Items[j].By = ch.Status, false, stamp(now), ch.By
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
