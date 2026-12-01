// Package memory reads and edits Claude Code's auto memory for a folder:
// the notes Claude writes itself as it works there. They live in
// ~/.claude/projects/<key>/memory/: MEMORY.md, an index every session in
// that folder reads, and one Markdown file per memory with frontmatter
// (name, description, type).
package memory

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf16"
)

// keyMax is the longest folder key Claude Code uses as is; a longer one is
// cut and gets a hash of the whole path, so two long paths never collide.
const keyMax = 200

func isAlnum(u uint16) bool {
	return (u >= 'a' && u <= 'z') || (u >= 'A' && u <= 'Z') || (u >= '0' && u <= '9')
}

// Key is the folder name Claude Code files a root under: every UTF-16 unit
// that is not an ASCII letter or digit becomes "-" (so /Users/me/.config
// is -Users-me--config), as JavaScript strings count them.
func Key(root string) string {
	units := utf16.Encode([]rune(root))
	out := make([]byte, len(units))
	for i, u := range units {
		out[i] = '-'
		if isAlnum(u) {
			out[i] = byte(u)
		}
	}
	if len(out) <= keyMax {
		return string(out)
	}
	return string(out[:keyMax]) + "-" + hash36(units)
}

// hash36 is the 32-bit string hash Claude Code appends to long keys
// (h = h*31 + unit over UTF-16 units), as a base-36 absolute value.
func hash36(units []uint16) string {
	var h int32
	for _, u := range units {
		h = h*31 + int32(u)
	}
	abs := int64(h)
	if abs < 0 {
		abs = -abs
	}
	return strconv.FormatInt(abs, 36)
}

// Root is the folder Claude Code keys a working folder's memory by: the top
// of its git repository, where a linked worktree counts as its main
// checkout (so every worktree and subfolder shares one memory), or the
// folder itself outside a repository.
func Root(dir string) string {
	dir = filepath.Clean(dir)
	for cur := dir; ; cur = filepath.Dir(cur) {
		if st, err := os.Stat(filepath.Join(cur, ".git")); err == nil && (st.IsDir() || st.Mode().IsRegular()) {
			return mainCheckout(cur)
		}
		if cur == filepath.Dir(cur) {
			return dir // reached / with no repository
		}
	}
}

func resolve(base, p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(base, p)
}

func readTrim(path string) (string, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(data)), true
}

// mainCheckout maps a linked worktree to the checkout that owns it. A .git
// folder is already a main checkout; a .git file is a worktree only when
// its git dir sits in <common>/worktrees and points back here (a submodule
// has no commondir and stays itself).
func mainCheckout(root string) string {
	line, ok := readTrim(filepath.Join(root, ".git"))
	if !ok {
		return root // a .git folder: reading it as a file fails
	}
	gitdir, found := strings.CutPrefix(line, "gitdir:")
	if !found {
		return root
	}
	wt := resolve(root, strings.TrimSpace(gitdir))
	common, ok := readTrim(filepath.Join(wt, "commondir"))
	if !ok {
		return root
	}
	commonDir := resolve(wt, common)
	if filepath.Dir(wt) != filepath.Join(commonDir, "worktrees") {
		return root
	}
	back, ok := readTrim(filepath.Join(wt, "gitdir"))
	if !ok || realpath(resolve(wt, back)) != filepath.Join(realpath(root), ".git") {
		return root
	}
	if filepath.Base(commonDir) != ".git" {
		// A bare repository's worktree: the repository is the root.
		if _, err := os.Lstat(filepath.Join(commonDir, ".git")); err == nil {
			return root
		}
		return commonDir
	}
	return filepath.Dir(commonDir)
}

func realpath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

func claudeHome() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", errors.New("your home folder is unknown: " + err.Error())
	}
	return filepath.Join(home, ".claude"), nil
}

// userSettings is the part of ~/.claude/settings.json that moves or turns
// off auto memory.
type userSettings struct {
	AutoMemoryDirectory string            `json:"autoMemoryDirectory"`
	AutoMemoryEnabled   *bool             `json:"autoMemoryEnabled"`
	Env                 map[string]string `json:"env"`
}

func readSettings(path string) (userSettings, error) {
	var s userSettings
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return s, errors.New("could not read " + path + ": " + err.Error())
	}
	return s, nil
}

// customDir is autoMemoryDirectory from your user settings, with ~/
// expanded, or "" when it is unset or unusable (Claude Code ignores those
// too).
func customDir(s userSettings) string {
	d := strings.TrimSpace(s.AutoMemoryDirectory)
	if rest, ok := strings.CutPrefix(d, "~/"); ok {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		d = filepath.Join(home, rest)
	}
	if !filepath.IsAbs(d) || len(d) < 3 || strings.ContainsRune(d, 0) {
		return ""
	}
	return filepath.Clean(d)
}

// Location is where a folder's memory lives and whether sessions read it.
type Location struct {
	Dir     string
	Enabled bool
}

// Locate finds the memory for a working folder: autoMemoryDirectory from
// your Claude user settings when you set one, else
// ~/.claude/projects/<Key(Root(dir))>/memory. Enabled is false when your
// settings (user, then the folder's own) turn auto memory off.
func Locate(dir string) (Location, error) {
	ch, err := claudeHome()
	if err != nil {
		return Location{}, err
	}
	user, err := readSettings(filepath.Join(ch, "settings.json"))
	if err != nil {
		return Location{}, err
	}
	loc := Location{Dir: customDir(user), Enabled: enabled(user, true)}
	if loc.Dir == "" {
		loc.Dir = filepath.Join(ch, "projects", Key(Root(dir)), "memory")
	}
	for _, name := range []string{"settings.json", "settings.local.json"} {
		s, err := readSettings(filepath.Join(dir, ".claude", name))
		if err != nil {
			continue // a broken project settings file: Claude Code reports it; the user settings still decide
		}
		loc.Enabled = enabled(s, loc.Enabled)
	}
	if v := os.Getenv(disableEnv); truthy(v) {
		loc.Enabled = false
	}
	return loc, nil
}

const disableEnv = "CLAUDE_CODE_DISABLE_AUTO_MEMORY"

func truthy(v string) bool { return v == "1" || strings.EqualFold(v, "true") }

func enabled(s userSettings, was bool) bool {
	if truthy(s.Env[disableEnv]) {
		return false
	}
	if s.AutoMemoryEnabled != nil {
		return *s.AutoMemoryEnabled
	}
	return was
}
