// Package worktree manages isolated git worktrees for Agent Desk sessions
// and builds bounded structured diffs for any folder or worktree.
package worktree

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"agentdesk/internal/projects"
	"agentdesk/internal/store"
)

const (
	gitTimeout       = 10 * time.Second
	maxFileLines     = 400
	maxTotalLines    = 1800
	maxUntrackedSize = 64 * 1024
)

// Info describes a newly created isolated worktree.
type Info struct {
	Path       string `json:"path"`
	RepoRoot   string `json:"repoRoot"`
	Branch     string `json:"branch"`
	BaseBranch string `json:"baseBranch"`
}

// DiffLine is a single line inside a structured file diff.
type DiffLine struct {
	Op   string `json:"op"` // "add", "del", "ctx", "hunk"
	Text string `json:"text"`
}

// FileDiff summarizes the changes for one file in a git working tree.
type FileDiff struct {
	Path      string     `json:"path"`
	Status    string     `json:"status"` // "M", "A", "D", "R", "?"
	Added     int        `json:"added"`
	Removed   int        `json:"removed"`
	Binary    bool       `json:"binary,omitempty"`
	Truncated bool       `json:"truncated,omitempty"`
	Lines     []DiffLine `json:"lines,omitempty"`
}

// Snapshot is the live structured diff state of a folder.
type Snapshot struct {
	IsRepo     bool       `json:"isRepo"`
	IsWorktree bool       `json:"isWorktree"`
	RepoRoot   string     `json:"repoRoot,omitempty"`
	Branch     string     `json:"branch,omitempty"`
	BaseBranch string     `json:"baseBranch,omitempty"`
	Ahead      int        `json:"ahead,omitempty"`
	Dirty      bool       `json:"dirty"`
	Files      []FileDiff `json:"files"`
	TotalAdd   int        `json:"totalAdd"`
	TotalDel   int        `json:"totalDel"`
	Truncated  bool       `json:"truncated,omitempty"`
}

// Create creates an isolated git worktree and branch from repoDir's HEAD
// under Agent Desk's state worktrees directory.
func Create(repoDir, label string) (Info, error) {
	if strings.TrimSpace(repoDir) == "" {
		return Info{}, errors.New("repository folder is required")
	}
	rawRoot, err := gitLine(repoDir, "rev-parse", "--show-toplevel")
	if err != nil {
		return Info{}, fmt.Errorf("not a git repository: %s", repoDir)
	}
	repoRoot := evalOrClean(rawRoot)

	if _, err := gitLine(repoRoot, "rev-parse", "--verify", "HEAD"); err != nil {
		return Info{}, errors.New("repository has no commits yet; make an initial commit first")
	}
	baseBranch, err := gitLine(repoRoot, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return Info{}, fmt.Errorf("detect current branch: %w", err)
	}

	wtRoot := worktreesDir()
	if err := os.MkdirAll(wtRoot, 0o700); err != nil {
		return Info{}, fmt.Errorf("create worktrees directory: %w", err)
	}
	wtRoot = evalOrClean(wtRoot)

	id := projects.NewID()
	branch := fmt.Sprintf("agentdesk/%s-%s", labelSlug(label), id)
	wtPath := filepath.Join(wtRoot, repoSlug(filepath.Base(repoRoot))+"-"+id)

	if _, err := gitOut(repoRoot, "worktree", "add", "-b", branch, wtPath, "HEAD"); err != nil {
		return Info{}, fmt.Errorf("create worktree: %w", err)
	}

	return Info{
		Path:       evalOrClean(wtPath),
		RepoRoot:   evalOrClean(repoRoot),
		Branch:     branch,
		BaseBranch: baseBranch,
	}, nil
}

// Remove force-removes a linked git worktree managed under Agent Desk's
// worktrees directory. Paths outside that directory are always refused.
func Remove(wtPath string) error {
	if strings.TrimSpace(wtPath) == "" {
		return errors.New("worktree path is required")
	}
	base, err := resolvePath(worktreesDir())
	if err != nil {
		return fmt.Errorf("resolve worktrees directory: %w", err)
	}
	target, err := resolvePath(wtPath)
	if err != nil {
		return fmt.Errorf("resolve worktree path: %w", err)
	}
	if !isStrictlyInside(base, target) {
		return fmt.Errorf("refusing to remove path outside worktrees directory: %s", wtPath)
	}

	st, err := os.Stat(target)
	if err != nil {
		return fmt.Errorf("worktree not found: %w", err)
	}
	if !st.IsDir() {
		return fmt.Errorf("worktree path is not a directory: %s", target)
	}

	repoDir, err := worktreeParentRepo(target)
	if err != nil {
		return err
	}
	if _, err := gitOut(repoDir, "worktree", "remove", "--force", target); err != nil {
		return fmt.Errorf("remove worktree: %w", err)
	}
	return nil
}

// Diff returns a bounded structured diff snapshot for dir.
// If dir is not inside a git repository, it returns Snapshot{IsRepo: false}
// with a nil error.
func Diff(dir string) (Snapshot, error) {
	empty := Snapshot{IsRepo: false, Files: []FileDiff{}}
	if strings.TrimSpace(dir) == "" {
		return empty, nil
	}
	rawRoot, err := gitLine(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return empty, nil
	}
	repoRoot := evalOrClean(rawRoot)

	isWT := detectWorktree(repoRoot)
	branch := currentBranch(repoRoot)
	baseBranch := detectBaseBranch(repoRoot, isWT)
	snap := Snapshot{
		IsRepo:     true,
		IsWorktree: isWT,
		RepoRoot:   repoRoot,
		Branch:     branch,
		BaseBranch: baseBranch,
		Ahead:      commitsAhead(repoRoot, baseBranch, branch),
		Files:      []FileDiff{},
	}

	statusRaw, err := gitOut(repoRoot, "status", "--porcelain=v1", "-uall", "-z")
	if err != nil {
		return Snapshot{}, fmt.Errorf("git status: %w", err)
	}
	entries := parseStatusZ(statusRaw)
	snap.Dirty = len(entries) > 0
	if len(entries) == 0 {
		return snap, nil
	}

	trackedDiffs, err := collectTrackedDiffs(repoRoot, entries)
	if err != nil {
		return Snapshot{}, err
	}
	assembleSnapshot(&snap, repoRoot, entries, trackedDiffs)
	return snap, nil
}

func worktreesDir() string {
	return filepath.Join(store.StateDir(), "worktrees")
}

func labelSlug(label string) string {
	if !hasAlphaNum(label) {
		return "work"
	}
	return projects.Slug(label)
}

func repoSlug(name string) string {
	if !hasAlphaNum(name) {
		return "repo"
	}
	return projects.Slug(name)
}

func hasAlphaNum(s string) bool {
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			return true
		}
	}
	return false
}

func gitOut(dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()

	fullArgs := make([]string, 0, len(args)+2)
	fullArgs = append(fullArgs, "-C", dir)
	fullArgs = append(fullArgs, args...)

	cmd := exec.CommandContext(ctx, "git", fullArgs...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", fmt.Errorf("git %s timed out after %s", firstArg(args), gitTimeout)
		}
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return "", fmt.Errorf("git %s: %s", firstArg(args), msg)
		}
		return "", fmt.Errorf("git %s: %w", firstArg(args), err)
	}
	return stdout.String(), nil
}

func gitLine(dir string, args ...string) (string, error) {
	out, err := gitOut(dir, args...)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

func firstArg(args []string) string {
	for i := 0; i < len(args); i++ {
		if args[i] == "-c" {
			i++
			continue
		}
		if !strings.HasPrefix(args[i], "-") {
			return args[i]
		}
	}
	return "command"
}

func evalOrClean(p string) string {
	if real, err := filepath.EvalSymlinks(p); err == nil {
		return filepath.Clean(real)
	}
	return filepath.Clean(p)
}

func resolvePath(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return filepath.Clean(real), nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}

	var tail []string
	cur := abs
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return filepath.Clean(abs), nil
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
		real, err := filepath.EvalSymlinks(cur)
		if err == nil {
			parts := make([]string, 0, 1+len(tail))
			parts = append(parts, real)
			for i := len(tail) - 1; i >= 0; i-- {
				parts = append(parts, tail[i])
			}
			return filepath.Clean(filepath.Join(parts...)), nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
	}
}

func isStrictlyInside(base, target string) bool {
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return false
	}
	if rel == "." || rel == ".." || filepath.IsAbs(rel) {
		return false
	}
	return !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func resolveGitDir(repoRoot, gitDir string) string {
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(repoRoot, gitDir)
	}
	return evalOrClean(gitDir)
}

func worktreeParentRepo(target string) (string, error) {
	commonDir, err := gitLine(target, "rev-parse", "--git-common-dir")
	if err != nil {
		return "", fmt.Errorf("not a git worktree: %w", err)
	}
	gitDir, err := gitLine(target, "rev-parse", "--git-dir")
	if err != nil {
		return "", fmt.Errorf("not a git worktree: %w", err)
	}
	realCommon := resolveGitDir(target, commonDir)
	if resolveGitDir(target, gitDir) == realCommon {
		return "", fmt.Errorf("refusing to remove main repository working tree: %s", target)
	}
	if filepath.Base(realCommon) == ".git" {
		return filepath.Dir(realCommon), nil
	}
	return realCommon, nil
}

func currentBranch(repoRoot string) string {
	if b, err := gitLine(repoRoot, "symbolic-ref", "--short", "HEAD"); err == nil && b != "" {
		return b
	}
	if b, err := gitLine(repoRoot, "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
		return b
	}
	return ""
}

func detectWorktree(repoRoot string) bool {
	gitDir, err1 := gitLine(repoRoot, "rev-parse", "--git-dir")
	commonDir, err2 := gitLine(repoRoot, "rev-parse", "--git-common-dir")
	if err1 != nil || err2 != nil {
		return false
	}
	return resolveGitDir(repoRoot, gitDir) != resolveGitDir(repoRoot, commonDir)
}

type statusEntry struct {
	path   string
	status string
}

func parseStatusZ(out string) []statusEntry {
	if out == "" {
		return nil
	}
	parts := strings.Split(out, "\x00")
	entries := make([]statusEntry, 0, len(parts))
	for i := 0; i < len(parts); i++ {
		rec := parts[i]
		if len(rec) < 4 {
			continue
		}
		x, y := rec[0], rec[1]
		path := rec[3:]
		if x == 'R' || x == 'C' || y == 'R' || y == 'C' {
			i++ // skip the original path that follows in -z output
		}
		if x == '!' && y == '!' {
			continue
		}
		entries = append(entries, statusEntry{path: path, status: mapStatus(x, y)})
	}
	return entries
}

func mapStatus(x, y byte) string {
	switch {
	case x == '?' && y == '?':
		return "?"
	case x == 'R' || y == 'R':
		return "R"
	case x == 'C' || y == 'C':
		return "A"
	case x == 'A' && y == 'D':
		return "D"
	case x == 'A':
		return "A"
	case x == 'D' || y == 'D':
		return "D"
	default:
		return "M"
	}
}

type parsedDiff struct {
	path      string
	status    string
	binary    bool
	truncated bool
	added     int
	removed   int
	lines     []DiffLine
}

func collectTrackedDiffs(repoRoot string, entries []statusEntry) (map[string]*parsedDiff, error) {
	diffs := map[string]*parsedDiff{}
	hasTracked := false
	for _, e := range entries {
		if e.status != "?" {
			hasTracked = true
			break
		}
	}
	if !hasTracked {
		return diffs, nil
	}

	baseArgs := []string{
		"-c", "core.quotePath=false",
		"diff", "--no-color", "--no-ext-diff", "-M",
		"--src-prefix=a/", "--dst-prefix=b/",
		"-U3",
	}

	if _, err := gitLine(repoRoot, "rev-parse", "--verify", "HEAD"); err == nil {
		raw, err := gitOut(repoRoot, append(baseArgs, "HEAD", "--")...)
		if err != nil {
			return nil, fmt.Errorf("git diff: %w", err)
		}
		mergeDiffs(diffs, parseUnifiedDiff(raw))
		return diffs, nil
	}

	cachedRaw, err := gitOut(repoRoot, append(append([]string{}, baseArgs...), "--cached", "--")...)
	if err != nil {
		return nil, fmt.Errorf("git diff --cached: %w", err)
	}
	mergeDiffs(diffs, parseUnifiedDiff(cachedRaw))

	workRaw, err := gitOut(repoRoot, append(append([]string{}, baseArgs...), "--")...)
	if err != nil {
		return nil, fmt.Errorf("git diff: %w", err)
	}
	mergeDiffs(diffs, parseUnifiedDiff(workRaw))
	return diffs, nil
}

func mergeDiffs(dst map[string]*parsedDiff, items []*parsedDiff) {
	for _, item := range items {
		if item.path == "" {
			continue
		}
		prev, ok := dst[item.path]
		if !ok {
			dst[item.path] = item
			continue
		}
		prev.added += item.added
		prev.removed += item.removed
		if item.binary {
			prev.binary = true
			prev.lines = nil
			prev.truncated = false
			continue
		}
		if item.truncated {
			prev.truncated = true
		}
		for _, dl := range item.lines {
			appendParsedLine(prev, dl)
		}
	}
}

func parseUnifiedDiff(raw string) []*parsedDiff {
	if raw == "" {
		return nil
	}
	lines := strings.Split(strings.TrimSuffix(raw, "\n"), "\n")
	var out []*parsedDiff
	var cur *parsedDiff
	inHunk := false

	for _, line := range lines {
		line = strings.TrimSuffix(line, "\r")
		if strings.HasPrefix(line, "diff --git ") {
			cur = &parsedDiff{path: parseDiffGitHeader(line), status: "M"}
			out = append(out, cur)
			inHunk = false
			continue
		}
		if cur == nil {
			continue
		}
		if !inHunk {
			if strings.HasPrefix(line, "@@ ") {
				inHunk = true
				appendParsedLine(cur, DiffLine{Op: "hunk", Text: line})
			} else {
				applyDiffHeader(cur, line)
			}
			continue
		}
		applyDiffBody(cur, line)
	}
	return out
}

func parseDiffGitHeader(line string) string {
	rest := strings.TrimPrefix(line, "diff --git ")
	if len(rest) >= 5 && (len(rest)-5)%2 == 0 && strings.HasPrefix(rest, "a/") {
		pLen := (len(rest) - 5) / 2
		if rest[2+pLen:5+pLen] == " b/" && rest[2:2+pLen] == rest[5+pLen:] {
			return rest[2 : 2+pLen]
		}
	}
	if idx := strings.LastIndex(rest, " b/"); idx >= 0 {
		return rest[idx+3:]
	}
	return ""
}

func applyDiffHeader(cur *parsedDiff, line string) {
	switch {
	case strings.HasPrefix(line, "rename from "):
		cur.status = "R"
	case strings.HasPrefix(line, "rename to "):
		cur.status = "R"
		cur.path = strings.TrimPrefix(line, "rename to ")
	case strings.HasPrefix(line, "copy to "):
		cur.status = "A"
		cur.path = strings.TrimPrefix(line, "copy to ")
	case strings.HasPrefix(line, "new file mode "):
		cur.status = "A"
	case strings.HasPrefix(line, "deleted file mode "):
		cur.status = "D"
	case strings.HasPrefix(line, "Binary files "), line == "GIT binary patch":
		cur.binary = true
	case strings.HasPrefix(line, "+++ b/"):
		if cur.path == "" {
			cur.path = strings.TrimPrefix(line, "+++ b/")
		}
	case strings.HasPrefix(line, "--- a/"):
		if cur.path == "" {
			cur.path = strings.TrimPrefix(line, "--- a/")
		}
	}
}

func applyDiffBody(cur *parsedDiff, line string) {
	switch {
	case strings.HasPrefix(line, "@@ "):
		appendParsedLine(cur, DiffLine{Op: "hunk", Text: line})
	case strings.HasPrefix(line, "+"):
		cur.added++
		appendParsedLine(cur, DiffLine{Op: "add", Text: line[1:]})
	case strings.HasPrefix(line, "-"):
		cur.removed++
		appendParsedLine(cur, DiffLine{Op: "del", Text: line[1:]})
	case strings.HasPrefix(line, " "):
		appendParsedLine(cur, DiffLine{Op: "ctx", Text: line[1:]})
	case strings.HasPrefix(line, "\\"):
		// Ignore "\ No newline at end of file" markers.
	}
}

func appendParsedLine(cur *parsedDiff, dl DiffLine) {
	if len(cur.lines) >= maxFileLines {
		cur.truncated = true
		return
	}
	cur.lines = append(cur.lines, dl)
}

func assembleSnapshot(snap *Snapshot, repoRoot string, entries []statusEntry, tracked map[string]*parsedDiff) {
	totalLines := 0
	for _, entry := range entries {
		remaining := maxTotalLines - totalLines
		if remaining < 0 {
			remaining = 0
		}
		var fd FileDiff
		if entry.status == "?" {
			var ok bool
			fd, ok = buildUntrackedDiff(repoRoot, entry.path, remaining)
			if !ok {
				continue
			}
		} else {
			fd = buildTrackedDiff(entry, tracked[entry.path], remaining)
		}
		totalLines += len(fd.Lines)
		snap.TotalAdd += fd.Added
		snap.TotalDel += fd.Removed
		if fd.Truncated {
			snap.Truncated = true
		}
		snap.Files = append(snap.Files, fd)
	}
}

func buildTrackedDiff(entry statusEntry, pd *parsedDiff, remaining int) FileDiff {
	fd := FileDiff{Path: entry.path, Status: entry.status}
	if pd == nil {
		return fd
	}
	fd.Added = pd.added
	fd.Removed = pd.removed
	fd.Binary = pd.binary
	fd.Truncated = pd.truncated
	if pd.binary || len(pd.lines) == 0 {
		return fd
	}
	if len(pd.lines) > remaining {
		fd.Truncated = true
		if remaining > 0 {
			fd.Lines = append([]DiffLine(nil), pd.lines[:remaining]...)
		}
		return fd
	}
	fd.Lines = append([]DiffLine(nil), pd.lines...)
	return fd
}

func buildUntrackedDiff(repoRoot, relPath string, remaining int) (FileDiff, bool) {
	fd := FileDiff{Path: relPath, Status: "?"}
	fullPath := filepath.Join(repoRoot, filepath.FromSlash(relPath))

	info, err := os.Lstat(fullPath)
	if err != nil {
		return FileDiff{}, false
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return buildUntrackedSymlink(fd, fullPath, remaining), true
	}
	if !info.Mode().IsRegular() {
		return fd, true
	}

	data, overBytes, err := readLimited(fullPath, maxUntrackedSize)
	if err != nil {
		return FileDiff{}, false
	}
	if bytes.IndexByte(data, 0) >= 0 {
		fd.Binary = true
		return fd, true
	}

	rawLines := splitFileLines(data)
	fd.Added = len(rawLines)
	limit := min(maxFileLines, remaining)
	if overBytes || len(rawLines) > limit {
		fd.Truncated = true
	}
	take := min(len(rawLines), limit)
	if take > 0 {
		fd.Lines = make([]DiffLine, take)
		for i := range take {
			fd.Lines[i] = DiffLine{Op: "add", Text: rawLines[i]}
		}
	}
	return fd, true
}

func buildUntrackedSymlink(fd FileDiff, fullPath string, remaining int) FileDiff {
	target, err := os.Readlink(fullPath)
	if err != nil {
		return fd
	}
	fd.Added = 1
	if remaining > 0 {
		fd.Lines = []DiffLine{{Op: "add", Text: target}}
	} else {
		fd.Truncated = true
	}
	return fd
}

func readLimited(path string, limit int64) ([]byte, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, false, err
	}
	if int64(len(data)) > limit {
		return data[:limit], true, nil
	}
	return data, false, nil
}

func splitFileLines(data []byte) []string {
	if len(data) == 0 {
		return nil
	}
	text := strings.TrimSuffix(string(data), "\n")
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSuffix(l, "\r")
	}
	return lines
}
