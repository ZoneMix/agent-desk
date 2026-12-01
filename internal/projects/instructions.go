package projects

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"agentdesk/internal/store"
)

// Project instructions are like a CLAUDE.md for the project: rules the
// person writes that the orchestrator and every new thread follow. Agent
// Desk keeps them under its own state folder, so the project's folder (often
// a shared repository) is never changed.

// maxInstructionsBytes bounds what is read back: every character in UTF-8.
const maxInstructionsBytes = MaxInstructionsChars * utf8MaxBytes

const utf8MaxBytes = 4

// safeID is a project ID that can name a file. IDs come from projects.json,
// which a person can edit.
var safeID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// InstructionsDir holds each project's instructions as <project id>.md.
func InstructionsDir() string { return filepath.Join(store.StateDir(), "instructions") }

func instructionsPath(projectID string) (string, error) {
	if !safeID.MatchString(projectID) {
		return "", errors.New("that project ID cannot name a file")
	}
	return filepath.Join(InstructionsDir(), projectID+".md"), nil
}

// SaveInstructions writes a project's instructions atomically (mode 600);
// empty instructions remove the file.
func SaveInstructions(projectID, text string) error {
	if err := tooLong("project instructions", text, MaxInstructionsChars); err != nil {
		return err
	}
	path, err := instructionsPath(projectID)
	if err != nil {
		return err
	}
	text = strings.TrimSpace(text)
	if text == "" {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	return store.WriteFile(path, []byte(text+"\n"))
}

// Instructions are the project's instructions, or "" when it has none or
// they can't be read.
func Instructions(p *Project) string {
	path, err := instructionsPath(p.ID)
	if err != nil {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "" // none yet; an unreadable file reads as none, like the brief
	}
	return strings.TrimSpace(capBytes(string(data), maxInstructionsBytes))
}

// instructionsSection is the instructions as they go into an agent's
// system prompt.
func instructionsSection(p *Project) string {
	text := Instructions(p)
	if text == "" {
		return ""
	}
	return "\n\nProject instructions from the person you work for. Follow them as you would a CLAUDE.md for this project; " +
		"where they conflict with the brief, they win.\n" +
		"=== PROJECT INSTRUCTIONS ===\n" + text + "\n=== END OF PROJECT INSTRUCTIONS ==="
}
