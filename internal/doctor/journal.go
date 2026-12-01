// Package doctor looks into Agent Desk's own errors. Errors are recorded in a
// journal; an error that repeats is handed to a headless investigator that
// works only in a scratch copy of the code and proposes a patch. The engine
// re-verifies the patch on a fresh copy, and a person applies it with one
// click (with undo). The investigator never touches the live code, never
// rebuilds or restarts anything, and can't approve its own work.
package doctor

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	maxPerDay          = 5              // investigations started per day
	repeatsNeeded      = 2              // an error must happen this often before anyone looks
	maxField           = 1500           // characters kept from a message or stack
	reinvestigateAfter = 24 * time.Hour // a signature is looked at again only after this
)

type Report struct {
	Source  string `json:"source"` // page or engine
	Message string `json:"message"`
	Stack   string `json:"stack"`
	Route   string `json:"route"`
	Detail  Detail `json:"detail"`
	Build   string `json:"build"`
}

// Detail is what the page knew about a failed request: the endpoint and
// its HTTP status (0 when there was no response). The investigator sees it.
type Detail struct {
	Endpoint string `json:"endpoint,omitempty"`
	Status   int    `json:"status,omitempty"`
}

type Entry struct {
	Sig     string    `json:"sig"`
	Source  string    `json:"source"`
	Message string    `json:"message"`
	Stack   string    `json:"stack"`
	Route   string    `json:"route"`
	Detail  Detail    `json:"detail,omitzero"`
	Count   int       `json:"count"`
	First   time.Time `json:"first"`
	Last    time.Time `json:"last"`
	Status  string    `json:"status"` // new, investigating, done, skipped
	FixID   string    `json:"fixId,omitempty"`
	Looked  time.Time `json:"looked,omitempty"`
	Reason  string    `json:"reason,omitempty"`
}

type Doctor struct {
	mu       sync.Mutex
	dir      string // ~/.local/state/agentdesk/doctor
	repo     string // the Agent Desk source tree
	build    string // this engine build; reports from other builds are stale
	entries  map[string]*Entry
	day      string
	started  int
	busy     bool
	applying bool
}

var (
	digits = regexp.MustCompile(`\d+`)
	hexIDs = regexp.MustCompile(`[0-9a-f]{8,}`)
	spaces = regexp.MustCompile(`\s+`)
)

func clip(s string) string {
	if r := []rune(s); len(r) > maxField {
		return string(r[:maxField])
	}
	return s
}

// signature groups reports of the same error: numbers and IDs are blanked.
func signature(r Report) string {
	msg := hexIDs.ReplaceAllString(strings.ToLower(r.Message), "#")
	msg = spaces.ReplaceAllString(digits.ReplaceAllString(msg, "#"), " ")
	frame := ""
	if lines := strings.Split(r.Stack, "\n"); len(lines) > 0 {
		frame = digits.ReplaceAllString(strings.TrimSpace(lines[0]), "#")
	}
	h := sha1.Sum([]byte(r.Source + "|" + msg + "|" + frame))
	return hex.EncodeToString(h[:8])
}

func New(stateDir, repo, build string) *Doctor {
	d := &Doctor{dir: filepath.Join(stateDir, "doctor"), repo: repo, build: build, entries: map[string]*Entry{}}
	if data, err := os.ReadFile(d.journal()); err == nil {
		_ = json.Unmarshal(data, &d.entries) // a damaged journal starts over; it only holds error history
	}
	d.resetInterrupted()
	return d
}

// interruptedReason marks work an engine restart cut short.
const interruptedReason = "the engine restarted before the investigation finished"

// resetInterrupted runs once at load. No investigation outlives the engine
// that started it, so an entry still "investigating" is stale: it goes back
// to new, to be looked at when it repeats, and its fix is marked failed.
func (d *Doctor) resetInterrupted() {
	changed := false
	for _, e := range d.entries {
		if e.Status == "investigating" {
			e.Status, e.Reason, changed = "new", interruptedReason, true
		}
	}
	if changed {
		d.saveLocked() // nothing else runs yet
	}
	dirs, err := filepath.Glob(filepath.Join(d.dir, "fixes", "*"))
	if err != nil {
		return // a bad pattern only; it is a constant
	}
	for _, dir := range dirs {
		if f, ok := loadFix(dir); ok && f.Status == "investigating" {
			f.Status, f.Reason = "failed", interruptedReason
			f.save(dir)
		}
	}
}

func (d *Doctor) journal() string { return filepath.Join(d.dir, "errors.json") }
func (d *Doctor) Build() string   { return d.build }

func (d *Doctor) saveLocked() {
	if err := os.MkdirAll(d.dir, 0o700); err != nil {
		return // nowhere to save; the journal is history, not state the app depends on
	}
	if data, err := json.MarshalIndent(d.entries, "", "  "); err == nil {
		_ = os.WriteFile(d.journal(), data, 0o600) // as above
	}
}

// Record notes an error and starts an investigation when it qualifies. It
// returns the error's signature and whether someone is now looking into it.
func (d *Doctor) Record(r Report) (string, bool) {
	if r.Source == "page" && r.Build != "" && r.Build != d.build {
		return "", false // from a page built before the current engine: stale
	}
	r.Message, r.Stack, r.Route, r.Detail.Endpoint = clip(r.Message), clip(r.Stack), clip(r.Route), clip(r.Detail.Endpoint)
	sig := signature(r)
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now()
	e := d.entries[sig]
	if e == nil {
		e = &Entry{Sig: sig, Source: r.Source, Message: r.Message, Stack: r.Stack, Route: r.Route, First: now, Status: "new"}
		d.entries[sig] = e
	}
	e.Detail = r.Detail // the latest occurrence's
	e.Count++
	e.Last = now
	if e.Status != "new" && now.Sub(e.Looked) > reinvestigateAfter && e.Status != "investigating" {
		e.Status = "new"
	}
	start := d.shouldStartLocked(e)
	if start {
		e.Status, e.Looked = "investigating", now
		d.busy = true
		d.started++
	}
	d.saveLocked()
	if start {
		go d.investigate(*e)
	}
	return sig, start || e.Status == "investigating"
}

func (d *Doctor) shouldStartLocked(e *Entry) bool {
	if today := time.Now().Format("2006-01-02"); today != d.day {
		d.day, d.started = today, 0
	}
	return Enabled(d.dir) && e.Status == "new" && e.Count >= repeatsNeeded && !d.busy && !d.applying && d.started < maxPerDay
}

func (d *Doctor) finish(sig, status, fixID, reason string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if e := d.entries[sig]; e != nil {
		e.Status, e.FixID, e.Reason = status, fixID, reason
	}
	d.busy = false
	d.saveLocked()
}

// Settings: the doctor can be paused. It is on unless doctor.json says otherwise.
func settingsFile(dir string) string { return filepath.Join(dir, "doctor.json") }

func Enabled(dir string) bool {
	data, err := os.ReadFile(settingsFile(dir))
	if err != nil {
		return true
	}
	var s struct {
		Enabled bool `json:"enabled"`
	}
	return json.Unmarshal(data, &s) != nil || s.Enabled
}

func (d *Doctor) SetEnabled(on bool) error {
	if err := os.MkdirAll(d.dir, 0o700); err != nil {
		return err
	}
	data, _ := json.Marshal(map[string]bool{"enabled": on}) // a fixed map always encodes
	return os.WriteFile(settingsFile(d.dir), data, 0o600)
}

func (d *Doctor) IsEnabled() bool { return Enabled(d.dir) }
