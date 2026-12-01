package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// drafts.json keeps what each chat's message box holds besides its queue:
// the text typed so far and the image chips waiting to go, so a reload or
// a relaunch of the app loses nothing typed.

const draftsName = "drafts.json"

// Chip is an uploaded image waiting in a message box.
type Chip struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Note string `json:"note,omitempty"`
}

// Draft is one chat's message box.
type Draft struct {
	Text  string `json:"draft"`
	Chips []Chip `json:"chips,omitempty"`
	Saved string `json:"saved,omitempty"`
}

// Drafts maps a chat key to its box.
type Drafts map[string]Draft

func draftsFile(dir string) string { return filepath.Join(dir, draftsName) }

// LoadDrafts reads drafts.json from dir; a missing file is empty. A file
// that is not valid JSON is moved aside (never written over) and reported.
func LoadDrafts(dir string) (Drafts, error) {
	path := draftsFile(dir)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Drafts{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	d := Drafts{}
	if err := json.Unmarshal(data, &d); err != nil {
		aside := path + ".corrupt-" + time.Now().Format("20060102-150405")
		if rerr := os.Rename(path, aside); rerr != nil {
			return nil, fmt.Errorf("%s is not valid JSON (%v) and could not be moved aside: %w", path, err, rerr)
		}
		return Drafts{}, fmt.Errorf("%s was not valid JSON (%v); kept it as %s", path, err, aside)
	}
	return d, nil
}

// SaveDrafts writes d to drafts.json in dir (mode 600, atomically).
func SaveDrafts(dir string, d Drafts) error { return WriteJSON(draftsFile(dir), d) }
