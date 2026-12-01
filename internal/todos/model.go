// Package todos keeps a record of every request the person makes in a chat:
// each message they send (split into its parts when it is a list), with
// its progress and the agent's notes. It lives in the engine's state folder,
// so a request outlasts a compaction, a restart and the chat itself.
package todos

import (
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// A request's status. The agent moves it to Doing and Done; only the person
// drops one.
const (
	Open    = "open"
	Doing   = "doing"
	Done    = "done"
	Dropped = "dropped"
)

// Who changed a request last.
const (
	ByAgent  = "agent"
	ByPerson = "you"
)

// Where a request came from.
const (
	FromPerson = "person" // a message the person sent
	FromAgent  = "agent"  // a sub-item the agent added
)

const (
	maxText  = 4000 // a request's text is kept up to this many characters
	maxNote  = 600
	maxChain = 4 // earlier sessions of a pane whose open requests carry on
)

type Item struct {
	ID      int    `json:"id"`
	Parent  int    `json:"parent,omitempty"`
	Text    string `json:"text"`
	Status  string `json:"status"`
	Note    string `json:"note,omitempty"` // the agent's latest word on it
	From    string `json:"from"`
	Earlier bool   `json:"earlier,omitempty"` // asked before tracking began: on record, never reminded
	Msg     string `json:"msg,omitempty"`     // the message it came from
	Asked   string `json:"asked"`
	Updated string `json:"updated"`
	By      string `json:"by,omitempty"`
}

// Gate remembers the keep-working check's last block, so it never asks
// twice about the same list and gives up on an agent that never answers.
type Gate struct {
	Sig    string `json:"sig,omitempty"`
	Blocks int    `json:"blocks,omitempty"` // blocks in a row with no request touched between
}

// Chat is one agent session's requests.
type Chat struct {
	Key     string `json:"key"` // agent:<session id>
	Block   string `json:"block,omitempty"`
	Agent   string `json:"agent"`
	Cwd     string `json:"cwd"`
	Title   string `json:"title,omitempty"`
	Prev    string `json:"prev,omitempty"` // the earlier session in the same pane and folder
	Created string `json:"created"`
	Updated string `json:"updated"`
	GateOff bool   `json:"gateOff,omitempty"`
	Gate    Gate   `json:"gate"`
	Items   []Item `json:"items"`
}

// Counts is a chat's progress: requests done of those still wanted.
type Counts struct {
	Open  int `json:"open"`
	Doing int `json:"doing"`
	Done  int `json:"done"`
	Total int `json:"total"`
}

func (c Chat) clone() Chat {
	c.Items = slices.Clone(c.Items)
	return c
}

// parents is the set of requests that have parts.
func (c Chat) parents() map[int]bool {
	out := map[int]bool{}
	for _, it := range c.Items {
		if it.Parent > 0 {
			out[it.Parent] = true
		}
	}
	return out
}

// leaves are the requests that count: a message's parts, or the message
// when it has none.
func (c Chat) leaves() []Item {
	var out []Item
	parents := c.parents()
	for _, it := range c.Items {
		if !parents[it.ID] {
			out = append(out, it)
		}
	}
	return out
}

// Count tallies the chat's requests from after tracking began.
func (c Chat) Count() Counts {
	var n Counts
	for _, it := range c.leaves() {
		if it.Earlier || it.Status == Dropped {
			continue
		}
		n.Total++
		switch it.Status {
		case Open:
			n.Open++
		case Doing:
			n.Doing++
		case Done:
			n.Done++
		}
	}
	return n
}

// Unfinished are the requests still to do, oldest first.
func (c Chat) Unfinished() []Item {
	var out []Item
	for _, it := range c.leaves() {
		if !it.Earlier && (it.Status == Open || it.Status == Doing) {
			out = append(out, it)
		}
	}
	return out
}

// unexplained are unfinished requests the agent still needs to finish or
// explain: anything in progress (Doing) always counts, and an Open item
// counts until the agent adds a waiting note with `adesk todo note`.
func unexplained(items []Item) []Item {
	var out []Item
	for _, it := range items {
		if it.Status == Doing || (it.Status == Open && it.Note == "") {
			out = append(out, it)
		}
	}
	return out
}

// settled brings each parent's status in line with its children, iterating
// to fixpoint so grandchildren settle parents and grandparents in one pass.
func (c Chat) settled() Chat {
	out := c.clone()
	parents := out.parents()
	for pass := 0; pass <= len(out.Items); pass++ {
		changed := false
		for i, it := range out.Items {
			if it.Status == Dropped || !parents[it.ID] {
				continue
			}
			next := settleParent(it.ID, out.Items)
			if next != "" && next != out.Items[i].Status {
				out.Items[i].Status = next
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	return out
}

func settleParent(parentID int, items []Item) string {
	allDone, started, live := true, false, false
	for _, ch := range items {
		if ch.Parent != parentID || ch.Status == Dropped {
			continue
		}
		live = true
		allDone = allDone && ch.Status == Done
		started = started || ch.Status == Doing || ch.Status == Done
	}
	switch {
	case !live:
		return Dropped
	case allDone:
		return Done
	case started:
		return Doing
	default:
		return Open
	}
}

// descendants returns the IDs of all items nested under root.
func (c Chat) descendants(root int) map[int]bool {
	out := map[int]bool{}
	for pass := 0; pass <= len(c.Items); pass++ {
		changed := false
		for _, it := range c.Items {
			if it.Parent == 0 || out[it.ID] {
				continue
			}
			if it.Parent == root || out[it.Parent] {
				out[it.ID] = true
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	return out
}

func (c Chat) index(id int) int {
	return slices.IndexFunc(c.Items, func(it Item) bool { return it.ID == id })
}

// clean trims text, turns control characters other than newlines into
// spaces and caps its length.
func clean(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if r == '\n' || !unicode.IsControl(r) {
			return r
		}
		return ' '
	}, strings.TrimSpace(s))
	if r := []rune(s); len(r) > n {
		s = strings.TrimSpace(string(r[:n-1])) + "…"
	}
	return s
}

// oneLine is text on one line of at most n characters.
func oneLine(s string, n int) string {
	return clean(strings.Join(strings.Fields(s), " "), n)
}

// ParseID reads a request number as typed: "12" or "#12".
func ParseID(s string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(s), "#"))
	return n, err == nil && n > 0
}

func validStatus(s string) bool { return s == Open || s == Doing || s == Done || s == Dropped }
