package agents

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// fakePicker simulates Claude Code's /model picker closely enough to drive:
// a short scrolling window, a "More models" row that expands, effort that
// stops at either end, the "Switch model?" question, and what Claude Code
// prints after each choice. It records every key, and any key the driver
// must never press there is a violation.
type fakePicker struct {
	top, more  []string
	current    string // the session's model label
	effort     int    // index into ClaudeEfforts
	maxEffort  int
	askSwitch  bool // s on another model asks "Switch model?"
	noOpen     bool // /model never shows the picker
	shown      bool
	expanded   bool
	cursor     int // index into items()
	confirming bool
	pending    string
	said       []string
	keys       []string
	violations []string
}

type fakeItem struct {
	label  string
	number int
	more   bool
}

func newFake() *fakePicker {
	return &fakePicker{
		top:     []string{"Default (recommended)", "Opus 5.5", "Fable 5.2", "Sonnet 5.5", "Haiku 5.5"},
		more:    []string{"Fable 5.1", "Haiku 4.5", "Mythos 5.2"},
		current: "Sonnet 5.5", effort: 2, maxEffort: len(ClaudeEfforts) - 1,
	}
}

func (f *fakePicker) items() []fakeItem {
	var out []fakeItem
	for i, l := range f.top {
		out = append(out, fakeItem{label: l, number: i + 1})
	}
	out = append(out, fakeItem{more: true})
	if f.expanded {
		for i, l := range f.more {
			out = append(out, fakeItem{label: l, number: len(f.top) + i + 1})
		}
	}
	return out
}

func (f *fakePicker) violate(format string, args ...any) {
	f.violations = append(f.violations, fmt.Sprintf(format, args...))
}

func (f *fakePicker) open() error {
	if f.noOpen {
		return nil
	}
	f.shown, f.cursor = true, 0
	for i, it := range f.items() {
		if it.label == f.current {
			f.cursor = i
		}
	}
	return nil
}

func (f *fakePicker) capture() (string, error) { return f.render(), nil }

func (f *fakePicker) press(k string) error {
	f.keys = append(f.keys, k)
	switch {
	case f.confirming:
		f.answer(k)
	case !f.shown:
		f.violate("pressed %q with no picker open: it would go into the prompt", k)
	default:
		f.pickerKey(k)
	}
	return nil
}

func (f *fakePicker) answer(k string) {
	f.confirming = false
	switch k {
	case keyYesSwitch:
		f.apply(f.pending)
	case keyEsc:
		f.said = append(f.said, "Kept model as "+f.current)
	default:
		f.violate("pressed %q on the Switch model? question", k)
	}
}

func (f *fakePicker) pickerKey(k string) {
	items := f.items()
	it := items[f.cursor]
	switch k {
	case keyUp:
		f.cursor = (f.cursor + len(items) - 1) % len(items)
	case keyDown:
		f.cursor = (f.cursor + 1) % len(items)
	case keyRight:
		f.effort = min(f.effort+1, f.maxEffort)
	case keyLeft:
		f.effort = max(f.effort-1, 0)
	case keyEnter:
		if !it.more {
			f.violate("pressed Enter on %s: that saves it as the default", it.label)
			f.shown = false
			return
		}
		f.expanded = !f.expanded
	case keySessionOnly:
		if it.more {
			f.violate("pressed s on More models")
			return
		}
		if f.askSwitch && it.label != f.current {
			f.shown, f.confirming, f.pending = false, true, it.label
			return
		}
		f.apply(it.label)
	case keyEsc:
		f.shown = false
		f.said = append(f.said, "Kept model as "+f.current)
	default:
		f.violate("pressed %q in the picker", k)
	}
}

func (f *fakePicker) apply(label string) {
	f.shown, f.current = false, label
	f.said = append(f.said, fmt.Sprintf("Set model to %s for this session only with %s effort", label, ClaudeEfforts[f.effort]))
}

const fakeWindow = 3

func (f *fakePicker) render() string {
	var b strings.Builder
	for _, s := range f.said {
		b.WriteString("❯ /model\n  ⎿ \u00a0" + s + "\n")
	}
	switch {
	case f.confirming:
		b.WriteString("  Switch model?\n  This conversation is cached for the current model.\n\n")
		b.WriteString("  ❯ 1. Yes, switch to " + f.pending + "\n    2. No, go back\n\n  Enter to confirm | Esc to cancel\n")
	case f.shown:
		f.renderPicker(&b)
	default:
		b.WriteString("────\n❯ \n────\n  " + f.current + "\n")
	}
	return b.String()
}

func (f *fakePicker) renderPicker(b *strings.Builder) {
	items := f.items()
	lo := max(0, min(f.cursor-1, len(items)-fakeWindow))
	hi := min(len(items), lo+fakeWindow)
	b.WriteString("  Select model\n  Your pick is the default for new sessions.\n")
	if lo > 0 {
		fmt.Fprintf(b, "    ↑ %d more\n", lo)
	}
	for i := lo; i < hi; i++ {
		mark := "  "
		if i == f.cursor {
			mark = "❯ "
		}
		it := items[i]
		if it.more {
			arrow := map[bool]string{false: "▸", true: "▾"}[f.expanded]
			fmt.Fprintf(b, "  %s%s   More models\n", mark, arrow)
			continue
		}
		label := it.label
		if label == f.current {
			label += " ✔"
		}
		fmt.Fprintf(b, "  %s%d.  %-22s A model\n", mark, it.number, label)
	}
	if hi < len(items) {
		fmt.Fprintf(b, "    ↓ %d more\n", len(items)-hi)
	}
	it := items[f.cursor]
	switch {
	case it.more && f.expanded:
		b.WriteString("\n  Enter to collapse | Esc to cancel\n")
	case it.more:
		b.WriteString("\n  Enter to expand | Esc to cancel\n")
	default:
		e := ClaudeEfforts[f.effort]
		fmt.Fprintf(b, "\n  ● %s effort ←/→ to adjust\n\n  s to use this session only | Enter to save | Esc to cancel\n", strings.ToUpper(e[:1])+e[1:])
	}
}

func fastPicker(f *fakePicker) *picker {
	return &picker{k: f, settle: 0, wait: 20 * time.Millisecond, final: 50 * time.Millisecond}
}

func (f *fakePicker) check(t *testing.T) {
	t.Helper()
	for _, v := range f.violations {
		t.Error(v)
	}
	if f.shown || f.confirming {
		t.Error("the picker was left open")
	}
}
