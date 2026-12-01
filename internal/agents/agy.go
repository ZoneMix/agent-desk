package agents

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Antigravity CLI (agy) persists interactive /model and /effort changes to
// ~/.gemini/antigravity-cli/settings.json. Agent Desk guards and restores that
// file around a switch so changing one chat never alters defaults for new ones.

const (
	agyWriteWait  = 5 * time.Second
	agyPoll       = 100 * time.Millisecond
	agyPickerWait = 3 * time.Second
)

var agyConfigMu sync.Mutex

// AgySettingsPath is where agy saves its persistent CLI preferences.
func AgySettingsPath() string {
	if p := os.Getenv("AGY_SETTINGS_PATH"); p != "" {
		return p
	}
	return filepath.Join(home(), ".gemini", "antigravity-cli", "settings.json")
}

// agyModelSearch maps base or variant model IDs to the display label matched in
// agy's interactive /model Search box.
var agyModelSearch = map[string]string{
	"gemini-4-neon":                "Gemini 4 Neon",
	"gemini-4-carbon":              "Gemini 4 Carbon",
	"gemini-4-argon":               "Gemini 4 Argon",
	"gemini-4-hydrogen":            "Gemini 4 Hydrogen",
	"gemini-3.8-flash":             "Gemini 3.8 Flash",
	"claude-opus-5-5":              "Claude Opus 5.5",
	"claude-sonnet-5-5":            "Claude Sonnet 5.5",
	"gpt-oss-120b":                 "GPT-OSS 120B",
	"gemini-pro-orchestrator-neon":  "Orchestrator (Neon)",
	"gemini-pro-orchestrator":       "Orchestrator (Carbon)",
	"gemini-pro-orchestrator-argon": "Orchestrator (Argon)",
}

func agyLabelFor(model string) string {
	for _, eff := range []string{"-xhigh", "-medium", "-high", "-low", "-max"} {
		if strings.HasSuffix(model, eff) && len(model) > len(eff) {
			model = strings.TrimSuffix(model, eff)
			break
		}
	}
	if label, ok := agyModelSearch[model]; ok {
		return label
	}
	return model
}

// aroundAgySettings runs switchFn while holding agyConfigMu, waits briefly for
// settings.json to change, and restores the prior file contents byte-for-byte.
func aroundAgySettings(path string, wait, poll time.Duration, switchFn func() error) error {
	agyConfigMu.Lock()
	defer agyConfigMu.Unlock()
	before, err := copyOf(path)
	if err != nil {
		return fmt.Errorf("could not read %s before the switch, so nothing was sent: %w", path, err)
	}
	runErr := switchFn()
	deadline := time.Now().Add(wait)
	if runErr != nil {
		deadline = time.Now()
	}
	for before.matches(path) && time.Now().Before(deadline) {
		time.Sleep(poll)
	}
	if before.matches(path) {
		return runErr
	}
	if err := before.restore(path); err != nil {
		return errors.Join(runErr, fmt.Errorf("Antigravity saved the switch as your default and putting %s back failed: %w", path, err))
	}
	return runErr
}

func setAgyEffort(a Agent, effort string) error {
	return aroundAgySettings(AgySettingsPath(), agyWriteWait, agyPoll, func() error {
		return Send(a, "/effort "+effort)
	})
}

func setAgyModel(a Agent, model string) error {
	return whilePicking(a, func() error {
		return aroundAgySettings(AgySettingsPath(), agyWriteWait, agyPoll, func() error {
			return pickAgyModel(paneKeys{a}, model, pickerSettle, agyPickerWait)
		})
	})
}

// pickAgyModel drives agy's /model Search picker: opens /model, types the model
// label to filter, waits for the highlighted row to match, and presses Enter.
// Any unexpected state cancels with Esc so the pane is never left in a menu.
func pickAgyModel(k keys, model string, settle, wait time.Duration) error {
	label := agyLabelFor(model)
	if err := k.open(); err != nil {
		return err
	}
	if _, err := waitAgyScreen(k, settle, wait, func(s string) bool {
		return strings.Contains(s, "Switch Model") && strings.Contains(s, "Search:")
	}); err != nil {
		_ = k.press(keyEsc)
		return errors.New("Antigravity's /model picker did not open; nothing was changed")
	}
	if err := k.press(label); err != nil {
		_ = k.press(keyEsc)
		return err
	}
	wantLower := strings.ToLower(label)
	if _, err := waitAgyScreen(k, settle, wait, func(s string) bool {
		return agyHighlightedMatches(s, wantLower)
	}); err != nil {
		_ = k.press(keyEsc)
		return fmt.Errorf("could not find %q in Antigravity's /model picker", label)
	}
	return k.press(keyEnter)
}

func waitAgyScreen(k keys, settle, wait time.Duration, ok func(string) bool) (string, error) {
	deadline := time.Now().Add(wait)
	for {
		text, err := k.capture()
		if err != nil {
			return "", err
		}
		if ok(text) {
			return text, nil
		}
		if time.Now().After(deadline) {
			return text, errNoChange
		}
		time.Sleep(settle)
	}
}

func agyHighlightedMatches(screenText, wantLower string) bool {
	for _, line := range strings.Split(screenText, "\n") {
		trim := strings.TrimSpace(line)
		if (strings.HasPrefix(trim, "> ") || strings.HasPrefix(trim, "❯ ")) &&
			strings.Contains(strings.ToLower(trim), wantLower) {
			return true
		}
	}
	return false
}
