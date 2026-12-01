package agents

import (
	"errors"
	"fmt"
	"sync"
)

// SetModel switches a chat's model for that chat only: the person's
// defaults for new sessions stay as they are.
func SetModel(a Agent, model string) error {
	switch a.Agent {
	case "claude":
		return whilePicking(a, func() error { return newPicker(paneKeys{a}).choose(model, "") })
	case "grok":
		return newGrokGuard().around(func() error { return Send(a, "/model "+model) })
	case "agy":
		return setAgyModel(a, model)
	}
	return fmt.Errorf("Agent Desk cannot change the model of a %s chat", a.Agent)
}

// SetEffort switches a chat's effort for that chat only.
func SetEffort(a Agent, effort string) error {
	switch a.Agent {
	case "claude":
		return whilePicking(a, func() error { return newPicker(paneKeys{a}).choose("", effort) })
	case "grok":
		return newGrokGuard().around(func() error { return Send(a, "/effort "+effort) })
	case "agy":
		return setAgyEffort(a, effort)
	}
	return fmt.Errorf("Agent Desk cannot change the effort of a %s chat", a.Agent)
}

// picks holds the panes whose /model picker Agent Desk is driving. Text or
// a key sent there meanwhile (a queued message, a thread's task) would land
// in the picker, where Enter or a digit saves the choice as the default, so
// Send and Key refuse them until it is done.
var picks sync.Map

var errPicking = errors.New("the chat is changing its model or effort; try again in a moment")

func picking(a Agent) bool {
	_, busy := picks.Load(a.BlockID)
	return busy
}

func whilePicking(a Agent, fn func() error) error {
	if _, busy := picks.LoadOrStore(a.BlockID, true); busy {
		return errPicking
	}
	defer picks.Delete(a.BlockID)
	return fn()
}
