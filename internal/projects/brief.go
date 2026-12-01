package projects

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"agentdesk/internal/store"
)

// maxBrief bounds a brief in bytes: the settings dialog's character cap in UTF-8.
const maxBrief = MaxBriefChars * utf8MaxBytes

// BriefDir holds each project's brief as <project id>.md, so it can be edited.
func BriefDir() string { return filepath.Join(store.StateDir(), "briefs") }

// capBytes cuts s to at most n bytes without splitting a character.
func capBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// SaveBrief writes a project's brief atomically (mode 600) and returns its path.
func SaveBrief(projectID, text string) (string, error) {
	if !safeID.MatchString(projectID) {
		return "", errors.New("that project ID cannot name a file")
	}
	path := filepath.Join(BriefDir(), projectID+".md")
	return path, store.WriteFile(path, []byte(strings.TrimSpace(capBytes(text, maxBrief))+"\n"))
}

// Brief is the project's brief, or "" when it has none or it can't be read.
func Brief(p *Project) string {
	if p.BriefFile == "" {
		return ""
	}
	data, err := os.ReadFile(p.BriefFile)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(capBytes(string(data), maxBrief))
}

// briefSection is the brief as it goes into an agent's instructions.
func briefSection(p *Project) string {
	b := Brief(p)
	if b == "" {
		return ""
	}
	return "\n\nProject brief from the person you work for. Follow it. It may be out of date, so check facts against the files. " +
		"If it has a placeholder for the first task, wait for their first message instead.\n" +
		"=== PROJECT BRIEF ===\n" + b + "\n=== END OF PROJECT BRIEF ==="
}
