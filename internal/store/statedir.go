package store

import (
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
)

// Home is the user's home folder: $HOME, else the account's own entry.
func Home() (string, error) {
	if h, err := os.UserHomeDir(); err == nil {
		return h, nil
	}
	u, err := user.Current()
	if err != nil || u.HomeDir == "" {
		return "", errors.Join(errors.New("the home folder is unknown"), err)
	}
	return u.HomeDir, nil
}

// StateDir is where Agent Desk keeps its own files. Without a home folder
// it is a folder of this user's in the temp dir: never a path relative to
// wherever the process happens to run, which could put the token there.
func StateDir() string {
	h, err := Home()
	if err != nil {
		return filepath.Join(os.TempDir(), "agentdesk-state-"+strconv.Itoa(os.Getuid()))
	}
	return filepath.Join(h, ".local/state/agentdesk")
}
