package todos

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"agentdesk/internal/store"
)

// On disk, under the state folder: settings.json, and one file per chat in
// chats/, each written whole and atomically (mode 600).
const (
	settingsFile = "settings.json"
	chatsDir     = "chats"
	unreadable   = ".unreadable"
)

// Settings apply to every chat.
type Settings struct {
	Started string `json:"started"` // when tracking began: messages before it are on record only
	GateOff bool   `json:"gateOff,omitempty"`
}

// Tracker holds every chat's requests. Its methods take and return copies.
type Tracker struct {
	mu       sync.Mutex
	dir      string
	settings Settings
	started  time.Time
	chats    map[string]Chat
	next     int
	loadErr  error
}

var safeName = regexp.MustCompile(`[^A-Za-z0-9-]`)

func (t *Tracker) chatPath(key string) string {
	return filepath.Join(t.dir, chatsDir, safeName.ReplaceAllString(key, "-")+".json")
}

// Load reads the tracker in dir. A file it cannot read is moved aside (so no
// write replaces it) and reported by LoadError; the rest still loads.
func Load(dir string, now time.Time) *Tracker {
	t := &Tracker{dir: dir, chats: map[string]Chat{}, next: 1}
	var errs []error
	if err := t.loadSettings(now); err != nil {
		errs = append(errs, err)
	}
	if err := t.loadChats(); err != nil {
		errs = append(errs, err)
	}
	t.loadErr = errors.Join(errs...)
	return t
}

// LoadError is what went wrong reading the files, if anything.
func (t *Tracker) LoadError() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.loadErr
}

func (t *Tracker) loadSettings(now time.Time) error {
	path := filepath.Join(t.dir, settingsFile)
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		err = nil
	case err == nil:
		if jerr := json.Unmarshal(data, &t.settings); jerr != nil {
			t.settings = Settings{}
			err = errors.Join(fmt.Errorf("could not read %s: %w", path, jerr), moveAside(path))
		}
	}
	if st, perr := time.Parse(time.RFC3339Nano, t.settings.Started); perr == nil {
		t.started = st
		return err
	}
	// The first run: tracking begins now.
	t.started = now.UTC()
	t.settings.Started = t.started.Format(time.RFC3339Nano)
	return errors.Join(err, store.WriteJSON(path, t.settings))
}

func moveAside(path string) error {
	return os.Rename(path, path+"."+time.Now().UTC().Format("20060102T150405")+unreadable)
}

func (t *Tracker) loadChats() error {
	paths, err := filepath.Glob(filepath.Join(t.dir, chatsDir, "*.json"))
	if err != nil {
		return err
	}
	var errs []error
	for _, p := range paths {
		var c Chat
		data, err := os.ReadFile(p)
		if err == nil {
			err = json.Unmarshal(data, &c)
		}
		if err == nil && c.Key == "" {
			err = errors.New("no chat key")
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("could not read %s: %w", p, err))
			if merr := moveAside(p); merr != nil {
				errs = append(errs, merr)
			}
			continue
		}
		t.chats[c.Key] = c
		for _, it := range c.Items {
			t.next = max(t.next, it.ID+1)
		}
	}
	return errors.Join(errs...)
}

// saveLocked writes chat c and keeps it.
func (t *Tracker) saveLocked(c Chat) error {
	if err := store.WriteJSON(t.chatPath(c.Key), c); err != nil {
		return fmt.Errorf("could not save the requests: %w", err)
	}
	t.chats[c.Key] = c
	return nil
}

// Chat returns the chat behind key.
func (t *Tracker) Chat(key string) (Chat, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	c, ok := t.chats[key]
	return c.clone(), ok
}

// chainLocked is chat key and the earlier sessions it carries on from.
func (t *Tracker) chainLocked(key string) []Chat {
	var out []Chat
	for k := key; k != "" && len(out) < maxChain; {
		c, ok := t.chats[k]
		if !ok {
			break
		}
		out = append(out, c)
		k = c.Prev
	}
	return out
}

// Owned is a request with the chat it belongs to.
type Owned struct {
	Item
	Chat    string `json:"chat"`
	Carried bool   `json:"carried,omitempty"` // from an earlier session in the same pane
}

// Items are chat key's requests and the unfinished ones of the sessions it
// carries on from, newest first.
func (t *Tracker) Items(key string) []Owned {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.itemsLocked(key)
}

func (t *Tracker) itemsLocked(key string) []Owned {
	var out []Owned
	for i, c := range t.chainLocked(key) {
		for _, it := range c.Items {
			carried := i > 0
			if carried && !carries(it) {
				continue
			}
			out = append(out, Owned{Item: it, Chat: c.Key, Carried: carried})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	return out
}

// carries reports whether an earlier session's request goes on in the next:
// it is unfinished (a message is while any part is).
func carries(it Item) bool {
	return !it.Earlier && (it.Status == Open || it.Status == Doing)
}

// pendingLocked are the unfinished requests of chat key and its chain.
func (t *Tracker) pendingLocked(key string) []Item {
	var out []Item
	for _, c := range t.chainLocked(key) {
		out = append(out, c.Unfinished()...)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Count is chat key's progress, its carried requests included.
func (t *Tracker) Count(key string) (Counts, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	chain := t.chainLocked(key)
	if len(chain) == 0 {
		return Counts{}, false
	}
	n := chain[0].Count()
	for _, c := range chain[1:] {
		for _, it := range c.Unfinished() {
			n.Total++
			if it.Status == Doing {
				n.Doing++
			} else {
				n.Open++
			}
		}
	}
	return n, true
}

func resolveDir(dir string) string {
	if dir == "" {
		return ""
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		return filepath.Clean(real)
	}
	return filepath.Clean(dir)
}

// Under lists the chats whose folder is dir or inside it, most recently
// changed first.
func (t *Tracker) Under(dir string) []Chat {
	if dir == "" {
		return nil
	}
	want := resolveDir(dir)
	prefix := strings.TrimSuffix(want, string(filepath.Separator)) + string(filepath.Separator)
	t.mu.Lock()
	defer t.mu.Unlock()
	var out []Chat
	for _, c := range t.chats {
		cwd := resolveDir(c.Cwd)
		if cwd != "" && (cwd == want || strings.HasPrefix(cwd, prefix)) {
			out = append(out, c.clone())
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Updated > out[j].Updated })
	return out
}

// Settings returns the settings for every chat.
func (t *Tracker) Settings() Settings {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.settings
}

// SetGate turns keeping the agent working on or off, for chat key or (with
// key "") for every chat.
func (t *Tracker) SetGate(key string, on bool) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if key == "" {
		next := t.settings
		next.GateOff = !on
		if err := store.WriteJSON(filepath.Join(t.dir, settingsFile), next); err != nil {
			return fmt.Errorf("could not save the setting: %w", err)
		}
		t.settings = next
		return nil
	}
	c, ok := t.chats[key]
	if !ok {
		return ErrNoChat
	}
	c = c.clone()
	c.GateOff, c.Gate = !on, Gate{}
	return t.saveLocked(c)
}

// ErrNoChat means no request was ever recorded for the chat.
var ErrNoChat = errors.New("no requests recorded for this chat yet")
