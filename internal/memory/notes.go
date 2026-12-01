package memory

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	// MaxNoteChars caps a note added from the settings dialog.
	MaxNoteChars = 4000
	titleChars   = 60
	descChars    = 150
	slugChars    = 48
	maxTries     = 99
)

var (
	nonSlug = regexp.MustCompile(`[^a-z0-9]+`)
	spaces  = regexp.MustCompile(`\s+`)
	// leadIns are how people start a note; the title and file name skip them.
	leadIns = []string{"note that ", "remember that ", "note: ", "remember: "}
)

// Delete removes one memory file and its line in MEMORY.md.
func Delete(dir, name string) error {
	if !ValidName(name) {
		return ErrBadName
	}
	if name == IndexName {
		return ErrIndex
	}
	root, err := open(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	defer root.Close()
	if _, err := regular(root, name); err != nil {
		return err
	}
	if err := root.Remove(name); err != nil {
		return err
	}
	return dropPointer(root, name)
}

// dropPointer removes the index lines that link to name.
func dropPointer(root *os.Root, name string) error {
	index, err := readIndex(root)
	if err != nil || index == "" {
		return err
	}
	link := "](" + name + ")"
	lines := strings.SplitAfter(index, "\n")
	kept := make([]string, 0, len(lines))
	for _, l := range lines {
		if !strings.Contains(l, link) {
			kept = append(kept, l)
		}
	}
	if len(kept) == len(lines) {
		return nil
	}
	return writeIn(root, IndexName, []byte(strings.Join(kept, "")))
}

// readIndex is MEMORY.md's text, or "" when there is none yet.
func readIndex(root *os.Root) (string, error) {
	st, err := regular(root, IndexName)
	if errors.Is(err, ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if st.Size() > MaxFileBytes {
		return "", ErrTooBig
	}
	data, err := root.ReadFile(IndexName)
	return string(data), err
}

// oneLine is s on one line: whitespace and control characters become
// single spaces.
func oneLine(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	return strings.TrimSpace(spaces.ReplaceAllString(s, " "))
}

// clipWords cuts s to at most n characters, at a word break when there is
// one, with an ellipsis when cut.
func clipWords(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)[:n-1]
	cut := string(r)
	if i := strings.LastIndex(cut, " "); i > n/2 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,.;:") + "…"
}

func withoutLeadIn(s string) string {
	for _, l := range leadIns {
		if len(s) > len(l) && strings.EqualFold(s[:len(l)], l) {
			return s[len(l):]
		}
	}
	return s
}

func capitalized(s string) string {
	r, size := utf8.DecodeRuneInString(s)
	if r == utf8.RuneError {
		return s
	}
	return string(unicode.ToUpper(r)) + s[size:]
}

// slug is a file name stem from a note: lower case words joined by -.
func slug(s string) string {
	out := strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if len(out) > slugChars {
		out = out[:slugChars]
		if i := strings.LastIndex(out, "-"); i > slugChars/2 {
			out = out[:i]
		}
	}
	if out = strings.Trim(out, "-"); out == "" {
		return "note"
	}
	return out
}

// freeName is the first of stem.md, stem-2.md, ... not taken in root.
func freeName(root *os.Root, stem string) (string, error) {
	for i := 1; i <= maxTries; i++ {
		name := stem + ".md"
		if i > 1 {
			name = fmt.Sprintf("%s-%d.md", stem, i)
		}
		if _, err := root.Lstat(name); errors.Is(err, fs.ErrNotExist) {
			return name, nil
		} else if err != nil {
			return "", err
		}
	}
	return "", errors.New("too many notes with that name; reword it")
}

// noteFile is a memory in the shape Claude Code writes: frontmatter with
// name, a quoted one-line description, and the type under metadata.
func noteFile(stem, desc, text string, now time.Time) string {
	return "---\n" +
		"name: " + stem + "\n" +
		"description: " + strconv.Quote(desc) + "\n" +
		"metadata:\n" +
		"  node_type: memory\n" +
		"  type: project\n" +
		"  modified: " + now.UTC().Format("2006-01-02T15:04:05.000Z") + "\n" +
		"---\n\n" + text + "\n"
}

// pointer is the note's line in MEMORY.md: a link, then a short hook.
func pointer(title, name, desc string) string {
	line := "- [" + strings.NewReplacer("[", "(", "]", ")").Replace(title) + "](" + name + ")"
	if desc != title {
		line += ": " + desc
	}
	return line + "\n"
}

// AddNote saves text as a new project memory and points MEMORY.md at it,
// creating the folder when this is the first. It returns the file's name.
func AddNote(dir, text string, now time.Time) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", ErrEmpty
	}
	if utf8.RuneCountInString(text) > MaxNoteChars {
		return "", fmt.Errorf("a note is at most %d characters", MaxNoteChars)
	}
	flat := capitalized(withoutLeadIn(oneLine(text)))
	title, desc := clipWords(flat, titleChars), clipWords(flat, descChars)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	root, err := open(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	index, err := readIndex(root)
	if err != nil {
		return "", err
	}
	name, err := freeName(root, slug(flat))
	if err != nil {
		return "", err
	}
	if err := writeIn(root, name, []byte(noteFile(strings.TrimSuffix(name, ".md"), desc, text, now))); err != nil {
		return "", err
	}
	if index != "" && !strings.HasSuffix(index, "\n") {
		index += "\n"
	}
	if err := writeIn(root, IndexName, []byte(index+pointer(title, name, desc))); err != nil {
		return "", fmt.Errorf("saved %s, but could not add it to MEMORY.md: %w", name, err)
	}
	return name, nil
}
