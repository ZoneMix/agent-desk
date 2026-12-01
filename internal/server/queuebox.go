package server

import (
	"net/http"
	"regexp"
	"strings"

	"agentdesk/internal/store"
)

// A chat's message box besides its queue: the draft and image chips (kept
// in drafts.json), and the one-time import of what a page kept in its own
// storage before the engine kept queues.

var pageItemID = regexp.MustCompile(`^[0-9A-Za-z_-]{1,64}$`)

// importItem is one queued message as a page kept it in its storage.
type importItem struct {
	ID      string `json:"id"`
	Text    string `json:"text"`
	Sending bool   `json:"sending"`
	Seen    int    `json:"seen"`
}

// boxKey checks a chat key for a draft: an agent's chat (live, or one a
// page still remembers), a Claude Desktop session, or a closed thread.
func boxKey(key string) error {
	ok := strings.HasPrefix(key, "agent:") || strings.HasPrefix(key, "desktop:") || strings.HasPrefix(key, closedKeyPrefix) || isACPKey(key)
	if !ok || len(key) > maxChatKey || strings.ContainsAny(key, "\n\r\t") {
		return fail(http.StatusBadRequest, "not a chat")
	}
	return nil
}

// validChip reports whether c names an uploaded image by its saved name.
func validChip(c store.Chip) bool {
	return uploadName.MatchString(c.Name) && strings.HasSuffix(c.Path, "/"+c.Name) && len(c.Path) <= maxPath &&
		!strings.ContainsAny(c.Path, "\n\r]") && len(c.Note) <= maxNote
}

func checkBox(text string, chips []store.Chip) error {
	if len(text) > maxDraft {
		return fail(http.StatusRequestEntityTooLarge, "that draft is too long to keep")
	}
	if len(chips) > maxChips {
		return fail(http.StatusBadRequest, "too many images in one message")
	}
	for _, c := range chips {
		if !validChip(c) {
			return fail(http.StatusBadRequest, "that image is not one Agent Desk saved")
		}
	}
	return nil
}

// draft is chat key's saved box.
func (o *outbox) draft(key string) store.Draft {
	o.mu.Lock()
	defer o.mu.Unlock()
	d := o.drafts[key]
	d.Chips = append([]store.Chip(nil), d.Chips...)
	return d
}

// saveDraftLocked keeps d as key's box; an empty box leaves the file.
func (o *outbox) saveDraftLocked(key string, d store.Draft) error {
	if o.noSave != nil {
		return o.noSave
	}
	next := store.Drafts{}
	for k, v := range o.drafts {
		next[k] = v
	}
	if d.Text == "" && len(d.Chips) == 0 {
		delete(next, key)
	} else {
		d.Saved = o.stamp()
		next[key] = d
	}
	if err := store.SaveDrafts(o.dir, next); err != nil {
		return err
	}
	o.drafts = next
	return nil
}

// saveDraft keeps what key's message box holds now.
func (o *outbox) saveDraft(key, text string, chips []store.Chip) error {
	if err := checkBox(text, chips); err != nil {
		return err
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.saveDraftLocked(key, store.Draft{Text: text, Chips: append([]store.Chip(nil), chips...)})
}

// importResult says what an import took in.
type importResult struct {
	Queued  int  `json:"queued"`  // messages added to the queue
	Known   int  `json:"known"`   // messages taken in by an earlier import
	Skipped int  `json:"skipped"` // image chips that named no saved image
	Draft   bool `json:"draft"`   // the draft was kept
}

// importBox takes in what a page kept for one chat. Each message is taken
// once, by the page's id, however often the page retries; one the page
// was sending goes in as sending, so the transcript decides whether it
// arrived. A draft or chips the engine already has for the chat win.
func (o *outbox) importBox(key, text string, chips []store.Chip, queue []importItem) (importResult, error) {
	var res importResult
	if len(text) > maxDraft {
		return res, fail(http.StatusRequestEntityTooLarge, "that draft is too long to keep")
	}
	for _, q := range queue {
		if !isAgentKey(key) && !isACPKey(key) {
			return res, fail(http.StatusBadRequest, "only an agent's chat has a queue")
		}
		if !pageItemID.MatchString(q.ID) || strings.TrimSpace(q.Text) == "" || len(q.Text) > maxMessage || q.Seen < 0 {
			return res, fail(http.StatusBadRequest, "a queued message there is not readable")
		}
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	st := withChat(o.state, key, o.state.Chats[key])
	next := append([]store.QueueItem(nil), st.Chats[key]...)
	var events []store.QueueEvent
	for _, q := range queue {
		if _, taken := st.Imported[key+" "+q.ID]; taken {
			res.Known++
			continue
		}
		item := store.QueueItem{ID: newItemID(), Text: q.Text, Added: o.stamp(), State: store.ItemWaiting}
		if q.Sending {
			item.State, item.Seen = store.ItemSending, q.Seen
		}
		st.Imported[key+" "+q.ID] = item.Added
		next = append(next, item)
		events = append(events, store.QueueEvent{Event: "imported", ID: item.ID, Text: q.Text, Note: "page id " + q.ID})
		res.Queued++
	}
	if len(events) > 0 {
		if err := o.commitLocked(key, withChat(st, key, next), events, true); err != nil {
			return importResult{}, err
		}
	}
	return o.importDraftLocked(key, text, chips, res)
}

func (o *outbox) importDraftLocked(key, text string, chips []store.Chip, res importResult) (importResult, error) {
	var good []store.Chip
	for _, c := range chips {
		if validChip(c) && len(good) < maxChips {
			good = append(good, c)
		} else {
			res.Skipped++
		}
	}
	d := o.drafts[key]
	changed := false
	if d.Text == "" && text != "" {
		d.Text, changed = text, true
	}
	if len(d.Chips) == 0 && len(good) > 0 {
		d.Chips, changed = good, true
	}
	if changed {
		if err := o.saveDraftLocked(key, d); err != nil {
			return res, err
		}
	}
	res.Draft = d.Text != "" || len(d.Chips) > 0
	return res, nil
}

// rekey moves a chat's queue and draft to the key its agent has after a
// restart in a new pane (as bypass mode does), behind anything already there.
func (o *outbox) rekey(from, to string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	moving := o.state.Chats[from]
	if len(moving) > 0 {
		next := append(append([]store.QueueItem(nil), o.state.Chats[to]...), moving...)
		st := withChat(withChat(o.state, from, nil), to, next)
		events := make([]store.QueueEvent, 0, len(moving))
		for _, q := range moving {
			events = append(events, store.QueueEvent{Event: "rekeyed", ID: q.ID, Note: "from " + from + " to " + to})
		}
		if err := o.commitLocked(to, st, events, true); err != nil {
			return err
		}
	}
	d, ok := o.drafts[from]
	if !ok {
		return nil
	}
	if err := o.saveDraftLocked(to, d); err != nil {
		return err
	}
	return o.saveDraftLocked(from, store.Draft{})
}
