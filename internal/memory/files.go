package memory

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	// IndexName is the memory index every session in the folder reads.
	IndexName = "MEMORY.md"
	// MaxFileBytes caps a memory file Agent Desk opens or writes.
	MaxFileBytes = 64 << 10
	maxFiles     = 500
	frontBytes   = 4 << 10 // how much of a file is read for its frontmatter
)

var (
	ErrBadName  = errors.New("a memory file name is letters, digits, - and _, ending in .md")
	ErrNotFound = errors.New("that memory file is gone")
	ErrNotFile  = errors.New("that is not a plain file, so Agent Desk leaves it alone")
	ErrTooBig   = fmt.Errorf("memory files are capped at %d KB", MaxFileBytes>>10)
	ErrIndex    = errors.New("MEMORY.md is the index; edit it instead of deleting it")
	ErrEmpty    = errors.New("write the note first")
)

// validName is one file directly in the memory folder: no separators, no
// leading dot, nothing but .md.
var validName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,99}\.md$`)

// ValidName reports whether name is a memory file Agent Desk may open.
func ValidName(name string) bool { return validName.MatchString(name) }

// File is one memory file as the settings dialog lists it.
type File struct {
	Name        string    `json:"name"`
	Title       string    `json:"title"` // the frontmatter name
	Description string    `json:"description"`
	Type        string    `json:"type"`
	Updated     time.Time `json:"updated"`
	Size        int64     `json:"size"`
}

// Listing is a memory folder: its index, its files (newest first), and how
// many entries were left out (odd names, links, folders, or too many).
type Listing struct {
	Exists  bool   `json:"exists"`
	Index   *File  `json:"index"`
	Files   []File `json:"files"`
	Skipped int    `json:"skipped"`
}

// open opens the memory folder as a root, so no name can reach outside it.
func open(dir string) (*os.Root, error) {
	return os.OpenRoot(dir)
}

// List reads the memory folder; a missing folder is an empty listing.
func List(dir string) (Listing, error) {
	out := Listing{Files: []File{}}
	root, err := open(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	defer root.Close()
	out.Exists = true
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return out, err
	}
	for _, e := range entries {
		if !ValidName(e.Name()) || !e.Type().IsRegular() || (len(out.Files) >= maxFiles && e.Name() != IndexName) {
			if !strings.HasPrefix(e.Name(), ".") {
				out.Skipped++ // dot files are temporary or hidden, not memories
			}
			continue
		}
		f, err := describe(root, e.Name())
		if err != nil {
			out.Skipped++ // unreadable: listed as skipped rather than failing the whole folder
			continue
		}
		if e.Name() == IndexName {
			out.Index = &f
		} else {
			out.Files = append(out.Files, f)
		}
	}
	sort.SliceStable(out.Files, func(i, j int) bool { return out.Files[i].Updated.After(out.Files[j].Updated) })
	return out, nil
}

func describe(root *os.Root, name string) (File, error) {
	st, err := root.Lstat(name)
	if err != nil {
		return File{}, err
	}
	f := File{Name: name, Updated: st.ModTime().UTC(), Size: st.Size()}
	h, err := root.Open(name)
	if err != nil {
		return File{}, err
	}
	defer h.Close()
	head, err := io.ReadAll(io.LimitReader(h, frontBytes))
	if err != nil {
		return File{}, err
	}
	front := parseFront(string(head))
	f.Title, f.Description, f.Type = front["name"], front["description"], front["type"]
	return f, nil
}

// parseFront reads the simple frontmatter Claude Code writes: top-level
// name and description, and type at the top or under metadata.
func parseFront(text string) map[string]string {
	out := map[string]string{}
	body, ok := strings.CutPrefix(text, "---\n")
	if !ok {
		return out
	}
	end := strings.Index(body, "\n---")
	if end < 0 {
		return out
	}
	for _, line := range strings.Split(body[:end], "\n") {
		key, val, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		indented := strings.HasPrefix(key, " ")
		key = strings.TrimSpace(key)
		if ((key == "name" || key == "description") && !indented) || key == "type" {
			if _, seen := out[key]; !seen {
				out[key] = unquote(strings.TrimSpace(val))
			}
		}
	}
	return out
}

func unquote(v string) string {
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		if s, err := strconv.Unquote(v); err == nil {
			return s
		}
		return v[1 : len(v)-1]
	}
	if len(v) >= 2 && v[0] == '\'' && v[len(v)-1] == '\'' {
		return strings.ReplaceAll(v[1:len(v)-1], "''", "'")
	}
	return v
}

// regular checks that name is a plain file in root (not a link or folder).
func regular(root *os.Root, name string) (fs.FileInfo, error) {
	st, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, ErrNotFile
	}
	return st, nil
}

// Read returns one memory file's text and when it last changed.
func Read(dir, name string) (string, time.Time, error) {
	if !ValidName(name) {
		return "", time.Time{}, ErrBadName
	}
	root, err := open(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return "", time.Time{}, ErrNotFound
	}
	if err != nil {
		return "", time.Time{}, err
	}
	defer root.Close()
	st, err := regular(root, name)
	if err != nil {
		return "", time.Time{}, err
	}
	if st.Size() > MaxFileBytes {
		return "", time.Time{}, ErrTooBig
	}
	data, err := root.ReadFile(name)
	if err != nil {
		return "", time.Time{}, err
	}
	return string(data), st.ModTime().UTC(), nil
}

// writeIn replaces name in root atomically (mode 600): a temporary dot file
// (never a .md, so no session reads it as a memory) renamed over it.
func writeIn(root *os.Root, name string, data []byte) error {
	if _, err := regular(root, name); err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	tmp := fmt.Sprintf(".%s.%d.tmp", name, time.Now().UnixNano())
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	cerr := f.Close()
	if err := errors.Join(werr, cerr); err != nil {
		_ = root.Remove(tmp) // best effort: the write error is the one to report
		return err
	}
	if err := root.Rename(tmp, name); err != nil {
		_ = root.Remove(tmp) // as above
		return err
	}
	return nil
}

// Write replaces one memory file's text (or MEMORY.md's) in place.
func Write(dir, name, text string) error {
	if !ValidName(name) {
		return ErrBadName
	}
	if len(text) > MaxFileBytes {
		return ErrTooBig
	}
	root, err := open(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	defer root.Close()
	if name != IndexName {
		if _, err := regular(root, name); err != nil {
			return err // editing changes a memory that exists; notes add new ones
		}
	}
	return writeIn(root, name, []byte(text))
}
