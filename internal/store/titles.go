package store

import (
	"maps"
	"path/filepath"
	"strings"
	"unicode"
)

// MaxTitle caps a chat's name, in characters; the rename editors stop there too.
const MaxTitle = 80

func titlesFile() string { return filepath.Join(StateDir(), "titles.json") }

// Titles maps a chat's stable key (agent:<session id> or desktop:<id>) to
// the name you gave it in Agent Desk. It wins over every automatic name.
type Titles map[string]string

func LoadTitles() (Titles, error) { return loadMap[Titles](titlesFile()) }

// CleanTitle trims a name, drops control characters and caps its length.
// An empty result means "go back to the automatic name".
func CleanTitle(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > MaxTitle {
		s = strings.TrimRight(string(r[:MaxTitle]), " ")
	}
	return s
}

// With returns a copy with key named title, or unnamed when title is empty.
func (t Titles) With(key, title string) Titles {
	out := Titles{}
	maps.Copy(out, t)
	if title == "" {
		delete(out, key)
	} else {
		out[key] = title
	}
	return out
}

func (t Titles) Save() error { return WriteJSON(titlesFile(), t) }
