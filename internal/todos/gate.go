package todos

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	// maxBlocks: after this many blocks in a row without the agent touching a
	// request, the check stops asking (the agent may not be able to run adesk).
	maxBlocks   = 3
	listed      = 12   // requests named in one reminder
	itemChars   = 140  // each on one line of at most this many characters
	contextCap  = 4000 // well under Claude Code's 10,000-character limit
	commandHelp = "Update them with adesk: `adesk todo list`, `adesk todo start ID`, " +
		"`adesk todo done ID --note \"what you did\"`, `adesk todo note ID \"where it stands or what you need\"`, " +
		"`adesk todo add --parent ID \"a step\"`."
)

// Decision is the keep-working check's answer when the agent tries to stop.
type Decision struct {
	Block  bool
	Reason string
}

func (t *Tracker) gateOnLocked(c Chat) bool { return !t.settings.GateOff && !c.GateOff }

// Stop decides whether chat key's agent may stop. It blocks once for a list
// of requests it has not finished or explained, never twice for the same
// list, and not after maxBlocks blocks the agent never answered. Another stop
// hook running first (active) does not bypass an unseen list.
func (t *Tracker) Stop(key string, _ bool, now time.Time) (Decision, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	c, ok := t.chats[key]
	if !ok || !t.gateOnLocked(c) {
		return Decision{}, nil
	}
	pending := unexplained(t.pendingLocked(key))
	if len(pending) == 0 {
		if c.Gate == (Gate{}) {
			return Decision{}, nil
		}
		c = c.clone()
		c.Gate = Gate{}
		return Decision{}, t.saveLocked(c)
	}
	sig := signature(pending)
	if sig == c.Gate.Sig || c.Gate.Blocks >= maxBlocks {
		return Decision{}, nil
	}
	c = c.clone()
	c.Gate = Gate{Sig: sig, Blocks: c.Gate.Blocks + 1}
	c.Updated = stamp(now)
	if err := t.saveLocked(c); err != nil {
		return Decision{}, err
	}
	return Decision{Block: true, Reason: stopReason(pending)}, nil
}

func signature(items []Item) string {
	ids := make([]string, len(items))
	for i, it := range items {
		ids[i] = strconv.Itoa(it.ID)
	}
	return strings.Join(ids, ",")
}

func stopReason(pending []Item) string {
	var b strings.Builder
	b.WriteString("Agent Desk: these requests from the person in this chat are not marked done yet:\n")
	writeList(&b, pending)
	b.WriteString("Keep working on them. When one is finished, run `adesk todo done ID --note \"what you did\"`; " +
		"if one is waiting on the person or you can't do it, say why with `adesk todo note ID \"...\"`. " +
		"This reminder comes once for this list.")
	return capText(b.String())
}

func writeList(b *strings.Builder, items []Item) {
	for i, it := range items {
		if i == listed {
			fmt.Fprintf(b, "...and %d more (adesk todo list shows them all)\n", len(items)-listed)
			return
		}
		status := "open"
		if it.Status == Doing {
			status = "in progress"
		}
		fmt.Fprintf(b, "#%d [%s] %s", it.ID, status, oneLine(it.Text, itemChars))
		if it.Note != "" {
			fmt.Fprintf(b, " (note: %s)", oneLine(it.Note, itemChars))
		}
		b.WriteString("\n")
	}
}

func capText(s string) string {
	if r := []rune(s); len(r) > contextCap {
		return string(r[:contextCap-40]) + "\n...(cut; adesk todo list shows all)"
	}
	return s
}

// Hook events that add context.
const (
	EventSession = "session" // SessionStart: a new, resumed, cleared or compacted session
	EventPrompt  = "prompt"  // UserPromptSubmit
)

// Reminder is the context for chat key at a session start (source as Claude
// Code names it: startup, resume, clear, compact) or with a new prompt,
// whose request numbers are newest when the transcript already has it.
func (t *Tracker) Reminder(key, event, source string, newest []int) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	var pending []Item
	for _, it := range t.pendingLocked(key) {
		if !containsID(newest, it.ID) {
			pending = append(pending, it)
		}
	}
	var b strings.Builder
	switch {
	case event == EventSession && source == "compact":
		b.WriteString("Agent Desk: the conversation was just compacted. The person's requests are kept outside it, so none is lost.\n")
	case event == EventSession:
		b.WriteString("Agent Desk records each message the person sends in this chat as a request, with its progress, so none is lost (not even after a compaction).\n")
	case len(newest) > 0:
		fmt.Fprintf(&b, "Agent Desk recorded this message as request %s (in progress). When finished, run `adesk todo done ID --note \"what you did\"`; if waiting on the person or blocked, run `adesk todo note ID \"why\"`.\n", idList(newest))
	default:
		b.WriteString("Agent Desk records this message as a request; `adesk todo list` shows its number. When finished, run `adesk todo done ID --note \"what you did\"`; if waiting on the person or blocked, run `adesk todo note ID \"why\"`.\n")
	}
	if len(pending) > 0 {
		b.WriteString("Requests still open in this chat (oldest first):\n")
		writeList(&b, pending)
		b.WriteString("Run `adesk todo start ID` when picking up an earlier open request, and keep working on them until they are done. ")
	}
	if event == EventSession || len(pending) > 0 {
		b.WriteString(commandHelp)
	}
	return capText(strings.TrimSpace(b.String()))
}

func containsID(ids []int, id int) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

func idList(ids []int) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = "#" + strconv.Itoa(id)
	}
	if len(parts) > 1 {
		return parts[0] + " (its parts: " + strings.Join(parts[1:], ", ") + ")"
	}
	return parts[0]
}

// Newest are the request numbers of chat key's latest message when its text
// is text (compared without spacing), else nil.
func (t *Tracker) Newest(key, text string) []int {
	t.mu.Lock()
	defer t.mu.Unlock()
	c, ok := t.chats[key]
	if !ok || len(c.Items) == 0 {
		return nil
	}
	msg := ""
	for i := len(c.Items) - 1; i >= 0; i-- {
		if c.Items[i].From == FromPerson && c.Items[i].Msg != "" {
			msg = c.Items[i].Msg
			break
		}
	}
	var ids []int
	for _, it := range c.Items {
		if it.Msg == msg && msg != "" {
			ids = append(ids, it.ID)
		}
	}
	if len(ids) == 0 || squash(c.Items[c.index(ids[0])].Text) != squash(clean(text, maxText)) {
		return nil
	}
	return ids
}

func squash(s string) string { return strings.Join(strings.Fields(s), "") }
