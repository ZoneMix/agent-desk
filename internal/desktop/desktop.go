// Package desktop finds Claude Desktop's recent code sessions (they are
// Claude Code sessions on this Mac) and the folders worked in recently.
package desktop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	headBytes    = 64 << 10
	recentWindow = 7 * 24 * time.Hour
	sessionLimit = 20
	projectLimit = 40
	entrypoint   = "claude-desktop"
)

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

type Session struct {
	ID, Cwd, Project, Path string
	Modified               time.Time
}

type file struct {
	path, id string
	mod      time.Time
}

type head struct {
	entrypoint, cwd string
	mod             time.Time
}

var (
	headMu sync.Mutex
	heads  = map[string]head{}
)

func projectsDir() string {
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".claude/projects")
}

func recentFiles() []file {
	cutoff := time.Now().Add(-recentWindow)
	var out []file
	dirs, err := os.ReadDir(projectsDir())
	if err != nil {
		return nil // no Claude projects yet
	}
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		dir := filepath.Join(projectsDir(), d.Name())
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue // unreadable folder: skip it
		}
		for _, e := range entries {
			info, err := e.Info()
			if err != nil || !strings.HasSuffix(e.Name(), ".jsonl") || info.ModTime().Before(cutoff) {
				continue
			}
			out = append(out, file{path: filepath.Join(dir, e.Name()), id: strings.TrimSuffix(e.Name(), ".jsonl"), mod: info.ModTime()})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].mod.After(out[j].mod) })
	return out
}

func readHead(f file) head {
	headMu.Lock()
	defer headMu.Unlock()
	if h, ok := heads[f.path]; ok && h.mod.Equal(f.mod) {
		return h
	}
	h := head{mod: f.mod}
	fh, err := os.Open(f.path)
	if err == nil {
		buf := make([]byte, headBytes)
		n, _ := fh.Read(buf) // a failed read leaves n at 0: an unknown head, so the session is left out
		fh.Close()
		for _, line := range strings.Split(string(buf[:n]), "\n") {
			var rec struct {
				Entrypoint string `json:"entrypoint"`
				Cwd        string `json:"cwd"`
			}
			if json.Unmarshal([]byte(line), &rec) == nil && rec.Entrypoint != "" {
				h.entrypoint, h.cwd = rec.Entrypoint, rec.Cwd
				break
			}
		}
	}
	heads[f.path] = h
	return h
}

// Sessions lists recent Desktop sessions, newest first, leaving out live ones.
func Sessions(live map[string]bool) []Session {
	var out []Session
	files := recentFiles()
	forgetHeads(files)
	for _, f := range files {
		if len(out) >= sessionLimit {
			break
		}
		if !uuidRe.MatchString(f.id) || live[f.id] {
			continue
		}
		h := readHead(f)
		if h.entrypoint != entrypoint || h.cwd == "" {
			continue
		}
		out = append(out, Session{ID: f.id, Cwd: h.cwd, Project: filepath.Base(h.cwd), Path: f.path, Modified: f.mod})
	}
	return out
}

// forgetHeads drops the heads of files no longer recent, so the cache holds
// only the files the last listing saw.
func forgetHeads(files []file) {
	recent := make(map[string]bool, len(files))
	for _, f := range files {
		recent[f.path] = true
	}
	headMu.Lock()
	defer headMu.Unlock()
	for path := range heads {
		if !recent[path] {
			delete(heads, path)
		}
	}
}

func isProjectDir(dir, home string) bool {
	for _, p := range []string{"/private/", "/tmp/", "/var/"} {
		if strings.HasPrefix(dir, p) {
			return false
		}
	}
	for _, p := range []string{".local/state/", "Library/"} {
		if strings.HasPrefix(dir, filepath.Join(home, p)) {
			return false
		}
	}
	st, err := os.Stat(dir)
	return err == nil && st.IsDir()
}

// Projects lists folders worked in recently, for "New session".
func Projects(first []string) []string {
	home, _ := os.UserHomeDir()
	seen := map[string]bool{}
	var out []string
	add := func(dir string) {
		if dir == "" || seen[dir] || len(out) >= projectLimit {
			return
		}
		seen[dir] = true
		if isProjectDir(dir, home) {
			out = append(out, dir)
		}
	}
	for _, d := range first {
		add(d)
	}
	for _, f := range recentFiles() {
		add(readHead(f).cwd)
	}
	return out
}
