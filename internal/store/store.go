// Package store keeps Agent Desk's small files: the archive of hidden chats
// and the skills and commands "/" offers.
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// WriteJSON writes v to path atomically (mode 600), creating its folder.
func WriteJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return WriteFile(path, data)
}

// WriteFile writes data to path atomically (mode 600), creating its folder:
// a reader sees the old file or the new one, never half of one.
func WriteFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%d.tmp", path, os.Getpid())
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp) // best effort: the rename error is the one to report
		return err
	}
	return nil
}

// loadMap reads a JSON object of strings; a missing file is an empty map.
func loadMap[M ~map[string]string](path string) (M, error) {
	m := M{}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("could not read %s: %w", path, err)
	}
	return m, nil
}

func archiveFile() string { return filepath.Join(StateDir(), "archive.json") }

// Archive maps a chat's key to when it was archived.
type Archive map[string]string

func LoadArchive() (Archive, error) { return loadMap[Archive](archiveFile()) }

// Toggled returns a copy with key archived or restored.
func (a Archive) Toggled(key string) Archive {
	out := Archive{}
	maps.Copy(out, a)
	if _, ok := out[key]; ok {
		delete(out, key)
	} else {
		out[key] = time.Now().UTC().Format(time.RFC3339)
	}
	return out
}

func (a Archive) Save() error { return WriteJSON(archiveFile(), a) }

var frontmatter = regexp.MustCompile(`(?s)^---\n(.*?)\n---`)

func field(front, name string) string {
	m := regexp.MustCompile(`(?m)^` + name + `:\s*(.*)$`).FindStringSubmatch(front)
	if m == nil {
		return ""
	}
	return strings.Trim(strings.TrimSpace(m[1]), `"'`)
}
