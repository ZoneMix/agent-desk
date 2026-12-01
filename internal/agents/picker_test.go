package agents

import (
	"slices"
	"strings"
	"testing"
)

func TestModelLabel(t *testing.T) {
	for id, want := range map[string]string{
		"claude-sonnet-5-5": "Sonnet 5.5", "claude-opus-5-5": "Opus 5.5", "claude-mythos-5-2": "Mythos 5.2",
		"default": "Default", "opus": "Opus", "claude-sonnet-5": "Sonnet 5",
	} {
		if got := ModelLabel(id); got != want {
			t.Errorf("ModelLabel(%q) = %q, want %q", id, got, want)
		}
	}
	if !labelMatches("Default (recommended)", "Default") || !labelMatches("Sonnet 5.5", "Sonnet") || labelMatches("Sonnet 5.5", "Sonnet 5") {
		t.Error("labelMatches matched the wrong rows")
	}
}

// Each change ends with Claude Code's "for this session only", and the
// driver never presses a key that saves a default.
func TestPickerSessionOnly(t *testing.T) {
	cases := []struct {
		name          string
		model, effort string
		setup         func(*fakePicker)
		wantModel     string
		wantEffort    string
	}{
		{name: "a model on screen", model: "claude-haiku-5-5", wantModel: "Haiku 5.5", wantEffort: "high"},
		{name: "a model scrolled out of view", model: "default", wantModel: "Default (recommended)", wantEffort: "high"},
		{name: "a model under More models", model: "claude-mythos-5-2", wantModel: "Mythos 5.2", wantEffort: "high"},
		{name: "effort up", effort: "max", wantModel: "Sonnet 5.5", wantEffort: "max"},
		{name: "effort down", effort: "low", wantModel: "Sonnet 5.5", wantEffort: "low"},
		{name: "model and effort", model: "claude-opus-5-5", effort: "medium", wantModel: "Opus 5.5", wantEffort: "medium"},
		{name: "the conversation is cached for the old model", model: "claude-opus-5-5", wantModel: "Opus 5.5", wantEffort: "high",
			setup: func(f *fakePicker) { f.askSwitch = true }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFake()
			if c.setup != nil {
				c.setup(f)
			}
			if err := fastPicker(f).choose(c.model, c.effort); err != nil {
				t.Fatalf("choose: %v (keys %q)", err, f.keys)
			}
			f.check(t)
			if f.current != c.wantModel || ClaudeEfforts[f.effort] != c.wantEffort {
				t.Errorf("ended on %s, %s; want %s, %s", f.current, ClaudeEfforts[f.effort], c.wantModel, c.wantEffort)
			}
			if last := f.said[len(f.said)-1]; !strings.Contains(last, thisSessionOnly) {
				t.Errorf("Claude Code said %q", last)
			}
		})
	}
}

// A choice the picker can't make cancels it with Esc: nothing is applied.
func TestPickerCancels(t *testing.T) {
	cases := []struct {
		name          string
		model, effort string
		setup         func(*fakePicker)
		wantErr       string
	}{
		{name: "unknown model", model: "claude-nova-9-9", wantErr: "has no Nova 9.9"},
		{name: "effort the model lacks", effort: "max", setup: func(f *fakePicker) { f.maxEffort = 2 }, wantErr: "does not offer max effort"},
		{name: "already set", effort: "high"},
		{name: "already on the model", model: "claude-sonnet-5-5"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFake()
			if c.setup != nil {
				c.setup(f)
			}
			err := fastPicker(f).choose(c.model, c.effort)
			if c.wantErr == "" && err != nil || c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)) {
				t.Fatalf("choose: %v, want %q", err, c.wantErr)
			}
			f.check(t)
			if slices.Contains(f.keys, keySessionOnly) || f.current != "Sonnet 5.5" || f.keys[len(f.keys)-1] != keyEsc {
				t.Errorf("applied something: model %s, keys %q", f.current, f.keys)
			}
		})
	}
}

// When /model shows no picker, no key is pressed at all.
func TestPickerNeverOpened(t *testing.T) {
	f := newFake()
	f.noOpen = true
	if err := fastPicker(f).choose("claude-opus-5-5", ""); err == nil {
		t.Fatal("choose succeeded without a picker")
	}
	if len(f.keys) != 0 {
		t.Errorf("pressed %q with no picker on screen", f.keys)
	}
}

func TestPickerRejectsUnknownEffort(t *testing.T) {
	f := newFake()
	if err := fastPicker(f).choose("", "ultra"); err == nil || f.shown {
		t.Fatalf("an unknown effort opened the picker: %v", err)
	}
}
