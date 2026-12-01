package agents

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"agentdesk/internal/screen"
)

// Claude Code saves a typed `/model X`, `/effort L` or a picker digit as the
// person's default for new sessions (~/.claude/settings.json). So Agent Desk
// opens the /model picker instead, moves to the model with the arrow keys
// and to the effort with left and right, then presses s, which Claude Code
// applies "for this session only". Every key is chosen from a fresh read of
// the screen. Enter is pressed only on the "More models" row while its
// footer offers Enter to expand (never Enter to save), a digit only on the
// "Switch model?" question, and s only while the footer offers it. Anything
// unexpected cancels the picker with Esc.

const (
	keyUp, keyDown       = "\x1b[A", "\x1b[B"
	keyRight, keyLeft    = "\x1b[C", "\x1b[D"
	keyEsc, keyEnter     = "\x1b", "\r"
	keySessionOnly       = "s"
	keyYesSwitch         = "1"
	pickerSettle         = 250 * time.Millisecond
	pickerWait           = 3 * time.Second
	pickerConfirmWait    = 5 * time.Second
	pickerSteps          = 40 // the full list is under 20 rows
	pickerCancelAttempts = 3
	savedAsDefault       = "saved as your default"
	thisSessionOnly      = "this session only"
)

// ClaudeEfforts are the effort levels, lowest first, as the picker orders them.
var ClaudeEfforts = []string{"low", "medium", "high", "xhigh", "max"}

var (
	errUnchanged = errors.New("already set")
	errNoChange  = errors.New("the screen did not change as expected")
)

// keys is what the driver does to a pane: type /model at the prompt, press
// keys, and read the screen. Tests replace it with a simulated picker.
type keys interface {
	open() error
	press(data string) error
	capture() (string, error)
}

type paneKeys struct{ a Agent }

func (p paneKeys) open() error              { return send(p.a, "/model") }
func (p paneKeys) press(data string) error  { return Type(p.a, data) }
func (p paneKeys) capture() (string, error) { return Capture(p.a) }

type picker struct {
	k                   keys
	settle, wait, final time.Duration
}

func newPicker(k keys) *picker {
	return &picker{k: k, settle: pickerSettle, wait: pickerWait, final: pickerConfirmWait}
}

// choose sets the model, the effort, or both (an empty one stays as it is)
// for this Claude Code session only.
func (d *picker) choose(model, effort string) error {
	if effort != "" && !slices.Contains(ClaudeEfforts, effort) {
		return fmt.Errorf("unknown effort %q", effort)
	}
	if err := d.k.open(); err != nil {
		return err
	}
	p, text, err := d.read(func(p *screen.ModelPicker, _ string) bool { return p != nil })
	if err != nil {
		return errors.New("the /model picker did not open; nothing was changed")
	}
	before := len(screen.ModelResults(text))
	err = d.pick(p, model, effort)
	if errors.Is(err, errUnchanged) {
		return d.cancel()
	}
	if err != nil {
		return errors.Join(err, d.cancel())
	}
	return d.confirm(before)
}

// read polls the screen until done accepts it or the wait runs out.
func (d *picker) read(done func(*screen.ModelPicker, string) bool) (*screen.ModelPicker, string, error) {
	deadline := time.Now().Add(d.wait)
	for {
		text, err := d.k.capture()
		if err != nil {
			return nil, "", err
		}
		p := screen.ParseModelPicker(text)
		if done(p, text) {
			return p, text, nil
		}
		if time.Now().After(deadline) {
			return p, text, errNoChange
		}
		time.Sleep(d.settle)
	}
}

// press sends one key and returns the picker it leads to. A key that
// changes nothing (the end of a list) returns the same picker; the caller
// compares.
func (d *picker) press(key string, before *screen.ModelPicker) (*screen.ModelPicker, error) {
	if err := d.k.press(key); err != nil {
		return nil, err
	}
	time.Sleep(d.settle)
	p, _, err := d.read(func(p *screen.ModelPicker, _ string) bool { return p != nil && !samePicker(p, before) })
	if err != nil && !errors.Is(err, errNoChange) {
		return nil, err
	}
	if p == nil {
		return nil, errors.New("the /model picker closed unexpectedly")
	}
	return p, nil
}

func samePicker(a, b *screen.ModelPicker) bool {
	ar, _ := a.CursorRow()
	br, _ := b.CursorRow()
	return a.Cursor == b.Cursor && ar == br && a.OnMore == b.OnMore && a.MoreOpen == b.MoreOpen && a.Effort == b.Effort &&
		slices.Equal(a.Rows, b.Rows)
}

func (d *picker) pick(p *screen.ModelPicker, model, effort string) error {
	match := func(r screen.PickerRow) bool { return r.Current }
	name := "the current model"
	if model != "" {
		want := ModelLabel(model)
		match = func(r screen.PickerRow) bool { return labelMatches(r.Label, want) }
		name = want
	}
	p, err := d.toRow(p, match, name)
	if err != nil {
		return err
	}
	row, _ := p.CursorRow()
	if row.Current && (effort == "" || p.Effort == effort) {
		return errUnchanged
	}
	if p, err = d.toEffort(p, effort); err != nil {
		return err
	}
	if !p.SessionOnly {
		return errors.New("Claude Code's picker does not offer a session-only choice here")
	}
	return d.k.press(keySessionOnly)
}
