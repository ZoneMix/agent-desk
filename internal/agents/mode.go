package agents

import (
	"errors"
	"fmt"
	"time"

	"agentdesk/internal/screen"
)

const (
	modeSteps  = 6
	modeSettle = 350 * time.Millisecond
)

func footerMode(a Agent) (string, error) {
	text, err := Capture(a)
	if err != nil {
		return "", err
	}
	mode := screen.FooterMode(text)
	if mode == "" {
		// The footer may be redrawing; look once more.
		time.Sleep(modeSettle)
		if text, err = Capture(a); err != nil {
			return "", err
		}
		mode = screen.FooterMode(text)
	}
	return mode, nil
}

// cycle presses shift+tab until the footer shows want, at most modeSteps
// times, and returns the mode it ends on.
func cycle(a Agent, cur, want string) (string, error) {
	for step := 0; step < modeSteps && cur != want; step++ {
		if err := Key(a, "shift+tab"); err != nil {
			return cur, err
		}
		time.Sleep(modeSettle)
		next, err := footerMode(a)
		if err != nil {
			return cur, err
		}
		if next == "" {
			return cur, errors.New("lost track of the permission mode on the agent's screen")
		}
		cur = next
	}
	return cur, nil
}

// SetMode switches a Claude Code agent's permission mode. If it cannot reach
// want, it cycles back to the mode it started in, so a failed switch never
// leaves the agent more permissive. It returns the mode the footer shows.
func SetMode(a Agent, want string) (string, error) {
	start, err := footerMode(a)
	if err != nil {
		return "", err
	}
	if start == "" {
		return "", errors.New("could not read the current permission mode on the agent's screen; nothing was pressed")
	}
	cur, err := cycle(a, start, want)
	if err == nil && cur == want {
		return cur, nil
	}
	back, backErr := cycle(a, cur, start)
	if backErr != nil || back != start {
		return back, fmt.Errorf("could not reach that mode, and could not return to %s; check the agent's pane (it shows %s)", start, back)
	}
	return back, fmt.Errorf("could not reach that mode (it may be off in your CLI settings); left it in %s", start)
}
