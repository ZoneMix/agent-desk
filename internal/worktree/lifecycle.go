package worktree

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const (
	networkTimeout = 30 * time.Second
	maxCommitMsg   = 4096
)

// ErrDirtyWorktree is returned by SafeRemove when uncommitted changes exist and force is false.
var ErrDirtyWorktree = errors.New("worktree has uncommitted changes; commit or discard them first")

// ghBin is the GitHub CLI binary name; tests may override it.
var ghBin = "gh"

// CommitResult reports a newly created commit.
type CommitResult struct {
	SHA      string `json:"sha"`
	ShortSHA string `json:"shortSha"`
	Branch   string `json:"branch"`
	Summary  string `json:"summary"`
}

// MergeResult reports a completed worktree merge into its target branch.
type MergeResult struct {
	MergedBranch string `json:"mergedBranch"`
	TargetBranch string `json:"targetBranch"`
	SHA          string `json:"sha"`
	Removed      bool   `json:"removed"`
}

// PRResult reports a newly opened pull request for a worktree branch.
type PRResult struct {
	URL        string `json:"url"`
	Branch     string `json:"branch"`
	BaseBranch string `json:"baseBranch"`
}

// Commit stages all working tree changes in dir and creates a commit with message.
func Commit(dir, message string) (CommitResult, error) {
	msg := strings.TrimSpace(message)
	if msg == "" {
		return CommitResult{}, errors.New("commit message is required")
	}
	if len(msg) > maxCommitMsg {
		return CommitResult{}, errors.New("commit message is too long")
	}
	rawRoot, err := gitLine(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return CommitResult{}, fmt.Errorf("not a git repository: %s", dir)
	}
	repoRoot := evalOrClean(rawRoot)

	statusRaw, err := gitOut(repoRoot, "status", "--porcelain=v1", "-uall")
	if err != nil {
		return CommitResult{}, fmt.Errorf("git status: %w", err)
	}
	if strings.TrimSpace(statusRaw) == "" {
		return CommitResult{}, errors.New("nothing to commit; working tree is clean")
	}

	if _, err := gitOut(repoRoot, "add", "-A"); err != nil {
		return CommitResult{}, fmt.Errorf("stage changes: %w", err)
	}
	if _, err := gitOut(repoRoot, "commit", "-m", msg); err != nil {
		return CommitResult{}, fmt.Errorf("create commit: %w", err)
	}
	sha, err := gitLine(repoRoot, "rev-parse", "HEAD")
	if err != nil {
		return CommitResult{}, fmt.Errorf("read commit sha: %w", err)
	}
	shortSHA, _ := gitLine(repoRoot, "rev-parse", "--short", "HEAD")
	if shortSHA == "" && len(sha) >= 7 {
		shortSHA = sha[:7]
	}
	summary, _, _ := strings.Cut(msg, "\n")
	return CommitResult{
		SHA:      sha,
		ShortSHA: shortSHA,
		Branch:   currentBranch(repoRoot),
		Summary:  strings.TrimSpace(summary),
	}, nil
}

// Merge merges a clean linked worktree branch into targetBranch in its parent
// repository using --no-ff. Conflicts abort automatically so the main repository
// is never left half-merged, and it ends on the branch it started on. When
// removeAfter is true, the worktree and merged branch are cleaned up after the
// merge succeeds.
func Merge(wtPath, targetBranch string, removeAfter bool) (_ MergeResult, err error) {
	target, parentRepo, err := validateManagedWorktree(wtPath)
	if err != nil {
		return MergeResult{}, err
	}
	dirty, err := isDirty(target)
	if err != nil {
		return MergeResult{}, err
	}
	if dirty {
		return MergeResult{}, ErrDirtyWorktree
	}
	branch := currentBranch(target)
	if branch == "" || branch == "HEAD" {
		return MergeResult{}, errors.New("worktree is on a detached HEAD; create a branch before merging")
	}

	parentDirty, err := isDirty(parentRepo)
	if err != nil {
		return MergeResult{}, err
	}
	if parentDirty {
		return MergeResult{}, errors.New("main repository has uncommitted changes; commit or stash them before merging")
	}

	dest := strings.TrimSpace(targetBranch)
	if dest == "" {
		dest = currentBranch(parentRepo)
	}
	if dest == "" || dest == "HEAD" {
		return MergeResult{}, errors.New("target branch could not be determined")
	}
	if dest == branch {
		return MergeResult{}, fmt.Errorf("worktree branch %q is already the target branch", branch)
	}

	if cur := currentBranch(parentRepo); cur != dest {
		back := cur
		if cur == "HEAD" { // detached: go back to the commit
			if back, err = gitLine(parentRepo, "rev-parse", "HEAD"); err != nil {
				return MergeResult{}, fmt.Errorf("read current commit: %w", err)
			}
		}
		defer func() {
			if _, backErr := gitOut(parentRepo, "checkout", back); backErr != nil && currentBranch(parentRepo) != cur {
				err = errors.Join(err, fmt.Errorf("the main repository is still on %s: %w", dest, backErr))
			}
		}()
		if _, err := gitOut(parentRepo, "checkout", dest); err != nil {
			return MergeResult{}, fmt.Errorf("checkout %s: %w", dest, err)
		}
	}

	if err := mergeOrAbort(parentRepo, branch, dest); err != nil {
		return MergeResult{}, err
	}
	sha, err := gitLine(parentRepo, "rev-parse", "HEAD")
	if err != nil {
		return MergeResult{}, fmt.Errorf("read merge sha: %w", err)
	}

	removed := false
	if removeAfter {
		if err := Remove(target); err != nil {
			return MergeResult{MergedBranch: branch, TargetBranch: dest, SHA: sha}, fmt.Errorf("merged into %s, but removing worktree failed: %w", dest, err)
		}
		_, _ = gitOut(parentRepo, "branch", "-d", branch)
		removed = true
	}
	return MergeResult{
		MergedBranch: branch,
		TargetBranch: dest,
		SHA:          sha,
		Removed:      removed,
	}, nil
}

// mergeOrAbort merges branch into dest, the branch repo is on.
func mergeOrAbort(repo, branch, dest string) error {
	_, err := gitOut(repo, "merge", "--no-ff", "-m", fmt.Sprintf("Merge %s into %s", branch, dest), branch)
	if err == nil {
		return nil
	}
	unmerged, _ := gitLine(repo, "ls-files", "--unmerged") // read before the abort clears it; on error the merge's own error says enough
	_, _ = gitOut(repo, "merge", "--abort")                // fails when the merge never began
	if unmerged != "" {
		return fmt.Errorf("merge conflict merging %s into %s (aborted cleanly): %w", branch, dest, err)
	}
	return fmt.Errorf("could not merge %s into %s: %w", branch, dest, err)
}

// OpenPR pushes the current worktree branch to origin and opens a pull request via gh.
func OpenPR(wtPath, title, body, baseBranch string) (PRResult, error) {
	cleanTitle := strings.TrimSpace(title)
	if cleanTitle == "" {
		return PRResult{}, errors.New("pull request title is required")
	}
	rawRoot, err := gitLine(wtPath, "rev-parse", "--show-toplevel")
	if err != nil {
		return PRResult{}, fmt.Errorf("not a git repository: %s", wtPath)
	}
	repoRoot := evalOrClean(rawRoot)

	dirty, err := isDirty(repoRoot)
	if err != nil {
		return PRResult{}, err
	}
	if dirty {
		return PRResult{}, errors.New("worktree has uncommitted changes; commit them before opening a pull request")
	}
	branch := currentBranch(repoRoot)
	if branch == "" || branch == "HEAD" {
		return PRResult{}, errors.New("cannot open a pull request from detached HEAD")
	}
	base := strings.TrimSpace(baseBranch)
	if base == "" {
		base = detectBaseBranch(repoRoot, detectWorktree(repoRoot))
	}
	if base != "" && base == branch {
		return PRResult{}, fmt.Errorf("branch %q is the same as base branch %q", branch, base)
	}

	if _, err := gitOutTimeout(repoRoot, networkTimeout, "push", "-u", "origin", branch); err != nil {
		return PRResult{}, fmt.Errorf("push branch %s: %w", branch, err)
	}

	args := []string{"pr", "create", "--title", cleanTitle, "--body", strings.TrimSpace(body), "--head", branch}
	if base != "" {
		args = append(args, "--base", base)
	}
	out, err := runToolTimeout(repoRoot, networkTimeout, ghBin, args...)
	if err != nil {
		return PRResult{}, fmt.Errorf("gh pr create: %w", err)
	}
	url := extractPRURL(out)
	return PRResult{URL: url, Branch: branch, BaseBranch: base}, nil
}

// SafeRemove removes a linked managed worktree. When force is false and
// uncommitted changes exist, it returns ErrDirtyWorktree without deleting anything.
func SafeRemove(wtPath string, force bool) error {
	target, parentRepo, err := validateManagedWorktree(wtPath)
	if err != nil {
		return err
	}
	if !force {
		dirty, err := isDirty(target)
		if err != nil {
			return err
		}
		if dirty {
			return ErrDirtyWorktree
		}
	}
	branch := currentBranch(target)
	if err := Remove(target); err != nil {
		return err
	}
	if strings.HasPrefix(branch, "agentdesk/") {
		flag := "-d"
		if force {
			flag = "-D"
		}
		_, _ = gitOut(parentRepo, "branch", flag, branch)
	}
	return nil
}

func validateManagedWorktree(wtPath string) (target, parentRepo string, err error) {
	if strings.TrimSpace(wtPath) == "" {
		return "", "", errors.New("worktree path is required")
	}
	base, err := resolvePath(worktreesDir())
	if err != nil {
		return "", "", fmt.Errorf("resolve worktrees directory: %w", err)
	}
	target, err = resolvePath(wtPath)
	if err != nil {
		return "", "", fmt.Errorf("resolve worktree path: %w", err)
	}
	if !isStrictlyInside(base, target) {
		return "", "", fmt.Errorf("refusing operation outside worktrees directory: %s", wtPath)
	}
	st, err := os.Stat(target)
	if err != nil {
		return "", "", fmt.Errorf("worktree not found: %w", err)
	}
	if !st.IsDir() {
		return "", "", fmt.Errorf("worktree path is not a directory: %s", target)
	}
	parentRepo, err = worktreeParentRepo(target)
	if err != nil {
		return "", "", err
	}
	return target, parentRepo, nil
}

func isDirty(dir string) (bool, error) {
	raw, err := gitOut(dir, "status", "--porcelain=v1", "-uall")
	if err != nil {
		return false, fmt.Errorf("git status: %w", err)
	}
	return strings.TrimSpace(raw) != "", nil
}

func detectBaseBranch(repoRoot string, isWT bool) string {
	if isWT {
		if parent, err := worktreeParentRepo(repoRoot); err == nil {
			if b := currentBranch(parent); b != "" && b != "HEAD" {
				return b
			}
		}
	}
	if ref, err := gitLine(repoRoot, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); err == nil {
		if trimmed := strings.TrimPrefix(ref, "origin/"); trimmed != "" && trimmed != ref {
			return trimmed
		}
	}
	for _, candidate := range []string{"main", "master"} {
		if _, err := gitLine(repoRoot, "rev-parse", "--verify", "refs/heads/"+candidate); err == nil {
			return candidate
		}
	}
	return ""
}

func commitsAhead(repoRoot, baseBranch, branch string) int {
	if baseBranch == "" || branch == "" || branch == "HEAD" || baseBranch == branch {
		return 0
	}
	out, err := gitLine(repoRoot, "rev-list", "--count", baseBranch+"..HEAD")
	if err != nil {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func gitOutTimeout(dir string, timeout time.Duration, args ...string) (string, error) {
	fullArgs := make([]string, 0, len(args)+2)
	fullArgs = append(fullArgs, "-C", dir)
	fullArgs = append(fullArgs, args...)
	return runToolTimeout(dir, timeout, "git", fullArgs...)
}

func runToolTimeout(dir string, timeout time.Duration, bin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "GH_PROMPT_DISABLED=1")

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", fmt.Errorf("%s timed out after %s", bin, timeout)
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		if msg != "" {
			return "", errors.New(msg)
		}
		return "", err
	}
	return strings.TrimSpace(stdout.String()), nil
}

func extractPRURL(out string) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if strings.HasPrefix(line, "https://") || strings.HasPrefix(line, "http://") {
			return line
		}
	}
	return strings.TrimSpace(out)
}
