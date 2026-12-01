package agents

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"agentdesk/internal/screen"
)

// toRow moves the highlight to the first row match accepts: straight there
// when the row is on screen, otherwise up to the top and down the list,
// opening "More models" on the way. The list wraps, so coming back to the
// top means the model is not in it.
func (d *picker) toRow(p *screen.ModelPicker, match func(screen.PickerRow) bool, name string) (*screen.ModelPicker, error) {
	scanning, left := false, false
	for step := 0; step < pickerSteps; step++ {
		row, onRow := p.CursorRow()
		if onRow && match(row) {
			return p, nil
		}
		if onRow && row.Number == 1 {
			if scanning && left {
				return nil, fmt.Errorf("Claude Code's /model list has no %s", name)
			}
			scanning = true
		}
		key := keyDown
		target, seen := findRow(p, match)
		switch {
		case seen && onRow:
			if target.Number < row.Number {
				key = keyUp
			}
		case !scanning:
			key = keyUp
		case p.OnMore && p.Expandable:
			key = keyEnter // its footer offers Enter to expand, not to save
		}
		next, err := d.press(key, p)
		if err != nil {
			return nil, err
		}
		if samePicker(next, p) {
			return nil, errors.New("Claude Code's /model picker did not move")
		}
		left = left || scanning
		p = next
	}
	return nil, fmt.Errorf("could not reach %s in Claude Code's /model list", name)
}

func findRow(p *screen.ModelPicker, match func(screen.PickerRow) bool) (screen.PickerRow, bool) {
	for _, r := range p.Rows {
		if match(r) {
			return r, true
		}
	}
	return screen.PickerRow{}, false
}

// toEffort moves the effort with left and right until the picker shows it.
func (d *picker) toEffort(p *screen.ModelPicker, effort string) (*screen.ModelPicker, error) {
	if effort == "" {
		return p, nil
	}
	want := slices.Index(ClaudeEfforts, effort)
	for range len(ClaudeEfforts) + 1 {
		cur := slices.Index(ClaudeEfforts, p.Effort)
		if cur < 0 {
			return nil, errors.New("could not read the effort in Claude Code's /model picker")
		}
		if cur == want {
			return p, nil
		}
		key := keyRight
		if want < cur {
			key = keyLeft
		}
		next, err := d.press(key, p)
		if err != nil {
			return nil, err
		}
		if next.Effort == p.Effort {
			return nil, fmt.Errorf("this model does not offer %s effort", effort)
		}
		p = next
	}
	return nil, fmt.Errorf("could not reach %s effort", effort)
}

// confirm waits for Claude Code to say it applied the change for this
// session only, answering "Switch model?" (asked when the conversation is
// cached for the old model) with yes once.
func (d *picker) confirm(before int) error {
	deadline := time.Now().Add(d.final)
	answered := false
	for {
		text, err := d.k.capture()
		if err != nil {
			return err
		}
		asking := screen.SwitchConfirm(text)
		switch {
		case asking && !answered:
			if err := d.k.press(keyYesSwitch); err != nil {
				return err
			}
			answered = true
		case !asking && screen.ParseModelPicker(text) == nil:
			if said := screen.ModelResults(text); len(said) > before {
				return judge(said[len(said)-1])
			}
		}
		if time.Now().After(deadline) {
			return errors.Join(errors.New("could not see Claude Code confirm the change; check the chat's pane"), d.cancel())
		}
		time.Sleep(d.settle)
	}
}

func judge(said string) error {
	switch {
	case strings.Contains(said, savedAsDefault):
		return fmt.Errorf("Claude Code saved this as your default for new sessions (%s)", said)
	case strings.Contains(said, thisSessionOnly):
		return nil
	}
	return fmt.Errorf("Claude Code said: %s", said)
}

// cancel presses Esc while the picker or its question is on screen.
func (d *picker) cancel() error {
	for range pickerCancelAttempts {
		text, err := d.k.capture()
		if err != nil {
			return err
		}
		if screen.ParseModelPicker(text) == nil && !screen.SwitchConfirm(text) {
			return nil
		}
		if err := d.k.press(keyEsc); err != nil {
			return err
		}
		time.Sleep(d.settle)
	}
	return errors.New("could not close Claude Code's /model picker; press Esc in the chat's pane")
}

// ModelLabel is how Claude Code's picker names a model id or alias:
// claude-sonnet-5-5 is "Sonnet 5.5", opus is "Opus", default is "Default".
func ModelLabel(id string) string {
	parts := strings.Split(strings.TrimPrefix(strings.ToLower(id), "claude-"), "-")
	i := len(parts)
	for i > 1 && isNumber(parts[i-1]) {
		i--
	}
	name := strings.Join(parts[:i], " ")
	if name == "" {
		return id
	}
	label := strings.ToUpper(name[:1]) + name[1:]
	if i < len(parts) {
		label += " " + strings.Join(parts[i:], ".")
	}
	return label
}

func isNumber(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

// labelMatches: "Sonnet 5.5" is Sonnet 5.5, and the alias Sonnet; "Default
// (recommended)" is Default.
func labelMatches(label, want string) bool {
	return strings.EqualFold(label, want) || strings.HasPrefix(strings.ToLower(label), strings.ToLower(want)+" ")
}
