package worktree

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"agentdesk/internal/store"
)

func setupTestHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	// Keep git independent of any user global gitconfig.
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, ".gitconfig"))
	return home
}

func runTestGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func initTestRepo(t *testing.T, name string, withCommit bool) string {
	t.Helper()
	repoDir := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, repoDir, "init", "-b", "main")
	runTestGit(t, repoDir, "config", "user.name", "Test User")
	runTestGit(t, repoDir, "config", "user.email", "test@example.com")
	runTestGit(t, repoDir, "config", "commit.gpgsign", "false")
	if withCommit {
		writeTestFile(t, filepath.Join(repoDir, "readme.txt"), "line1\nline2\nline3\n")
		writeTestFile(t, filepath.Join(repoDir, "delete-me.txt"), "bye1\nbye2\n")
		writeTestFile(t, filepath.Join(repoDir, "rename-me.txt"), "same1\nsame2\nsame3\n")
		runTestGit(t, repoDir, "add", "readme.txt", "delete-me.txt", "rename-me.txt")
		runTestGit(t, repoDir, "commit", "-m", "initial commit")
	}
	return repoDir
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func findFile(t *testing.T, files []FileDiff, path string) FileDiff {
	t.Helper()
	for _, f := range files {
		if f.Path == path {
			return f
		}
	}
	t.Fatalf("file %q not found in snapshot files: %+v", path, files)
	return FileDiff{}
}

func TestDiffNonGitDir(t *testing.T) {
	setupTestHome(t)
	dir := t.TempDir()

	snap, err := Diff(dir)
	if err != nil {
		t.Fatalf("Diff(%q) unexpected error: %v", dir, err)
	}
	if snap.IsRepo {
		t.Fatalf("expected IsRepo=false, got true")
	}
	if snap.Files == nil || len(snap.Files) != 0 {
		t.Fatalf("expected empty non-nil Files slice, got %#v", snap.Files)
	}

	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("json.Marshal(snap) error: %v", err)
	}
	if !strings.Contains(string(raw), `"files":[]`) {
		t.Fatalf("expected JSON files:[], got %s", string(raw))
	}

	snapEmpty, err := Diff("")
	if err != nil || snapEmpty.IsRepo {
		t.Fatalf("Diff(\"\") = (%+v, %v), want IsRepo=false, nil", snapEmpty, err)
	}
}

func TestCreateValidationErrors(t *testing.T) {
	setupTestHome(t)

	if _, err := Create("", "feat"); err == nil {
		t.Fatal("expected error for empty repoDir")
	}
	if _, err := Create(t.TempDir(), "feat"); err == nil {
		t.Fatal("expected error for non-git directory")
	}

	unborn := initTestRepo(t, "unborn", false)
	if _, err := Create(unborn, "feat"); err == nil {
		t.Fatal("expected error for repo with no commits")
	}
}

func TestCreateDiffAndRemoveLifecycle(t *testing.T) {
	setupTestHome(t)
	repoDir := initTestRepo(t, "Demo App", true)

	info, err := Create(repoDir, "Fix Auth Bug!")
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	wantBranch := regexp.MustCompile(`^agentdesk/fix-auth-bug-[0-9a-f]{8}$`)
	if !wantBranch.MatchString(info.Branch) {
		t.Fatalf("Branch = %q, want match %s", info.Branch, wantBranch)
	}
	if info.BaseBranch != "main" {
		t.Fatalf("BaseBranch = %q, want main", info.BaseBranch)
	}

	expectedRoot := evalOrClean(filepath.Join(store.StateDir(), "worktrees"))
	if !isStrictlyInside(expectedRoot, info.Path) {
		t.Fatalf("Path %q not strictly inside %q", info.Path, expectedRoot)
	}
	if info.RepoRoot != evalOrClean(repoDir) {
		t.Fatalf("RepoRoot = %q, want %q", info.RepoRoot, evalOrClean(repoDir))
	}

	st, err := os.Stat(expectedRoot)
	if err != nil {
		t.Fatalf("stat worktrees dir: %v", err)
	}
	if perm := st.Mode().Perm(); perm != 0o700 {
		t.Fatalf("worktrees dir mode = %o, want 700", perm)
	}

	// Empty label defaults to "work".
	infoDefault, err := Create(repoDir, "   ")
	if err != nil {
		t.Fatalf("Create with blank label failed: %v", err)
	}
	t.Cleanup(func() { _ = Remove(infoDefault.Path) })
	wantDefaultBranch := regexp.MustCompile(`^agentdesk/work-[0-9a-f]{8}$`)
	if !wantDefaultBranch.MatchString(infoDefault.Branch) {
		t.Fatalf("blank label Branch = %q, want match %s", infoDefault.Branch, wantDefaultBranch)
	}

	// Main repo is clean and not a worktree.
	mainSnap, err := Diff(repoDir)
	if err != nil {
		t.Fatalf("Diff(repoDir) failed: %v", err)
	}
	if !mainSnap.IsRepo || mainSnap.IsWorktree {
		t.Fatalf("main repo flags: IsRepo=%v IsWorktree=%v, want true/false", mainSnap.IsRepo, mainSnap.IsWorktree)
	}
	if mainSnap.Branch != "main" || len(mainSnap.Files) != 0 {
		t.Fatalf("main repo unexpected state: %+v", mainSnap)
	}

	// Mutate files inside the isolated worktree.
	writeTestFile(t, filepath.Join(info.Path, "readme.txt"), "line1\nchanged2\nline3\nline4\n")
	writeTestFile(t, filepath.Join(info.Path, "staged new.txt"), "alpha\nbeta\n")
	runTestGit(t, info.Path, "add", "staged new.txt")
	if err := os.Remove(filepath.Join(info.Path, "delete-me.txt")); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, info.Path, "mv", "rename-me.txt", "renamed.txt")
	writeTestFile(t, filepath.Join(info.Path, "sub", "untracked.txt"), "u1\nu2\nu3\n")
	if err := os.WriteFile(filepath.Join(info.Path, "blob.bin"), []byte{0x89, 0x50, 0x00, 0x4e}, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(info.Path, "staged.bin"), []byte{0x01, 0x00, 0x02, 0x03}, 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, info.Path, "add", "staged.bin")

	// Diff from a nested subdirectory inside the worktree.
	snap, err := Diff(filepath.Join(info.Path, "sub"))
	if err != nil {
		t.Fatalf("Diff(worktree) failed: %v", err)
	}
	if !snap.IsRepo || !snap.IsWorktree {
		t.Fatalf("worktree flags: IsRepo=%v IsWorktree=%v, want true/true", snap.IsRepo, snap.IsWorktree)
	}
	if snap.RepoRoot != info.Path {
		t.Fatalf("RepoRoot = %q, want %q", snap.RepoRoot, info.Path)
	}
	if snap.Branch != info.Branch {
		t.Fatalf("Branch = %q, want %q", snap.Branch, info.Branch)
	}

	mod := findFile(t, snap.Files, "readme.txt")
	if mod.Status != "M" || mod.Added != 2 || mod.Removed != 1 {
		t.Fatalf("modified file mismatch: %+v", mod)
	}
	assertHasOps(t, mod.Lines, "hunk", "ctx", "del", "add")

	added := findFile(t, snap.Files, "staged new.txt")
	if added.Status != "A" || added.Added != 2 || added.Removed != 0 {
		t.Fatalf("staged added file mismatch: %+v", added)
	}

	del := findFile(t, snap.Files, "delete-me.txt")
	if del.Status != "D" || del.Added != 0 || del.Removed != 2 {
		t.Fatalf("deleted file mismatch: %+v", del)
	}

	ren := findFile(t, snap.Files, "renamed.txt")
	if ren.Status != "R" {
		t.Fatalf("renamed file mismatch: %+v", ren)
	}

	untracked := findFile(t, snap.Files, "sub/untracked.txt")
	if untracked.Status != "?" || untracked.Added != 3 || untracked.Binary {
		t.Fatalf("untracked text mismatch: %+v", untracked)
	}
	if len(untracked.Lines) != 3 || untracked.Lines[0] != (DiffLine{Op: "add", Text: "u1"}) {
		t.Fatalf("untracked lines mismatch: %+v", untracked.Lines)
	}

	untrackedBin := findFile(t, snap.Files, "blob.bin")
	if untrackedBin.Status != "?" || !untrackedBin.Binary || len(untrackedBin.Lines) != 0 {
		t.Fatalf("untracked binary mismatch: %+v", untrackedBin)
	}

	stagedBin := findFile(t, snap.Files, "staged.bin")
	if stagedBin.Status != "A" || !stagedBin.Binary || len(stagedBin.Lines) != 0 {
		t.Fatalf("staged binary mismatch: %+v", stagedBin)
	}

	// Totals: readme (+2/-1), staged new (+2/0), delete-me (0/-2), untracked (+3/0) => +7/-3.
	if snap.TotalAdd != 7 || snap.TotalDel != 3 {
		t.Fatalf("totals = +%d/-%d, want +7/-3", snap.TotalAdd, snap.TotalDel)
	}

	// Main repo must remain isolated and clean.
	mainAfter, err := Diff(repoDir)
	if err != nil || len(mainAfter.Files) != 0 {
		t.Fatalf("main repo should stay clean, got files=%+v err=%v", mainAfter.Files, err)
	}

	// Remove cleans up dirty worktree cleanly.
	if err := Remove(info.Path); err != nil {
		t.Fatalf("Remove(%q) failed: %v", info.Path, err)
	}
	if _, err := os.Stat(info.Path); !os.IsNotExist(err) {
		t.Fatalf("worktree path still exists after Remove: err=%v", err)
	}
	wtList := runTestGit(t, repoDir, "worktree", "list", "--porcelain")
	if strings.Contains(wtList, info.Path) {
		t.Fatalf("removed worktree still listed in git worktree list:\n%s", wtList)
	}
}

func TestRemoveSafetyBoundary(t *testing.T) {
	setupTestHome(t)
	repoDir := initTestRepo(t, "safety", true)
	wtRoot := filepath.Join(store.StateDir(), "worktrees")
	if err := os.MkdirAll(wtRoot, 0o700); err != nil {
		t.Fatal(err)
	}

	outsideDir := t.TempDir()
	siblingDir := filepath.Join(store.StateDir(), "worktrees-other", "victim")
	if err := os.MkdirAll(siblingDir, 0o700); err != nil {
		t.Fatal(err)
	}
	escapeLink := filepath.Join(wtRoot, "escape-link")
	if err := os.Symlink(outsideDir, escapeLink); err != nil {
		t.Fatal(err)
	}

	refused := []string{
		"",
		repoDir,
		outsideDir,
		wtRoot,
		filepath.Join(wtRoot, "..", "agents"),
		siblingDir,
		escapeLink,
	}
	for _, target := range refused {
		if err := Remove(target); err == nil {
			t.Errorf("Remove(%q) succeeded, want boundary refusal error", target)
		}
	}

	// Main repository placed inside worktrees/ must also be refused.
	fakeMain := filepath.Join(wtRoot, "not-a-linked-worktree")
	if err := os.MkdirAll(fakeMain, 0o700); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, fakeMain, "init", "-b", "main")
	if err := Remove(fakeMain); err == nil {
		t.Fatal("Remove on main repo inside worktrees/ succeeded, want error")
	}

	// Confirm outside directories were never touched.
	for _, kept := range []string{repoDir, outsideDir, siblingDir} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("protected directory %q missing after refused Remove: %v", kept, err)
		}
	}
}

func TestDiffUnbornRepo(t *testing.T) {
	setupTestHome(t)
	repoDir := initTestRepo(t, "unborn-diff", false)

	writeTestFile(t, filepath.Join(repoDir, "staged.txt"), "first\n")
	runTestGit(t, repoDir, "add", "staged.txt")
	writeTestFile(t, filepath.Join(repoDir, "staged.txt"), "first\nsecond\n")
	writeTestFile(t, filepath.Join(repoDir, "untracked.txt"), "hello\n")

	snap, err := Diff(repoDir)
	if err != nil {
		t.Fatalf("Diff on unborn repo failed: %v", err)
	}
	if !snap.IsRepo || snap.IsWorktree {
		t.Fatalf("unborn repo flags: IsRepo=%v IsWorktree=%v, want true/false", snap.IsRepo, snap.IsWorktree)
	}
	if snap.Branch != "main" {
		t.Fatalf("Branch = %q, want main", snap.Branch)
	}

	staged := findFile(t, snap.Files, "staged.txt")
	if staged.Status != "A" || staged.Added != 2 {
		t.Fatalf("unborn staged file mismatch: %+v", staged)
	}
	untracked := findFile(t, snap.Files, "untracked.txt")
	if untracked.Status != "?" || untracked.Added != 1 {
		t.Fatalf("unborn untracked file mismatch: %+v", untracked)
	}
	if snap.TotalAdd != 3 || snap.TotalDel != 0 {
		t.Fatalf("unborn totals = +%d/-%d, want +3/-0", snap.TotalAdd, snap.TotalDel)
	}
}

func TestDiffTruncationCaps(t *testing.T) {
	setupTestHome(t)
	repoDir := initTestRepo(t, "caps", true)

	var b strings.Builder
	for i := range 500 {
		b.WriteString("row ")
		b.WriteString(strconv.Itoa(i))
		b.WriteByte('\n')
	}

	// Phase 1: verify per-file line cap (400) and untracked 64 KiB byte cap
	// before hitting the snapshot-wide 1800-line cap.
	writeTestFile(t, filepath.Join(repoDir, "big-untracked.txt"), b.String())
	writeTestFile(t, filepath.Join(repoDir, "huge-bytes.txt"), strings.Repeat("x", maxUntrackedSize+1024))
	writeTestFile(t, filepath.Join(repoDir, "file-0.txt"), b.String())
	runTestGit(t, repoDir, "add", "file-0.txt")

	snap1, err := Diff(repoDir)
	if err != nil {
		t.Fatalf("Diff phase 1 failed: %v", err)
	}
	if !snap1.Truncated {
		t.Fatal("expected phase 1 Snapshot.Truncated=true")
	}

	trackedBig := findFile(t, snap1.Files, "file-0.txt")
	if !trackedBig.Truncated || trackedBig.Added != 500 || len(trackedBig.Lines) != maxFileLines {
		t.Fatalf("file-0.txt mismatch: truncated=%v added=%d lines=%d", trackedBig.Truncated, trackedBig.Added, len(trackedBig.Lines))
	}

	bigUntracked := findFile(t, snap1.Files, "big-untracked.txt")
	if !bigUntracked.Truncated || bigUntracked.Added != 500 || len(bigUntracked.Lines) != maxFileLines {
		t.Fatalf("big-untracked mismatch: truncated=%v added=%d lines=%d", bigUntracked.Truncated, bigUntracked.Added, len(bigUntracked.Lines))
	}

	hugeBytes := findFile(t, snap1.Files, "huge-bytes.txt")
	if !hugeBytes.Truncated {
		t.Fatalf("expected huge-bytes.txt Truncated=true, got %+v", hugeBytes)
	}

	// Phase 2: add more tracked files to saturate maxTotalLines (1800).
	for i := 1; i < 5; i++ {
		name := "file-" + strconv.Itoa(i) + ".txt"
		writeTestFile(t, filepath.Join(repoDir, name), b.String())
		runTestGit(t, repoDir, "add", name)
	}

	snap2, err := Diff(repoDir)
	if err != nil {
		t.Fatalf("Diff phase 2 failed: %v", err)
	}
	if !snap2.Truncated {
		t.Fatal("expected phase 2 Snapshot.Truncated=true")
	}

	totalLines := 0
	for _, f := range snap2.Files {
		if len(f.Lines) > maxFileLines {
			t.Errorf("file %q exceeded maxFileLines: %d > %d", f.Path, len(f.Lines), maxFileLines)
		}
		totalLines += len(f.Lines)
	}
	if totalLines != maxTotalLines {
		t.Fatalf("expected total emitted lines to saturate at %d, got %d", maxTotalLines, totalLines)
	}

	// Files past the total line budget keep accurate counts and Truncated=true.
	cappedUntracked := findFile(t, snap2.Files, "big-untracked.txt")
	if !cappedUntracked.Truncated || cappedUntracked.Added != 500 || len(cappedUntracked.Lines) != 0 {
		t.Fatalf("post-cap big-untracked mismatch: truncated=%v added=%d lines=%d", cappedUntracked.Truncated, cappedUntracked.Added, len(cappedUntracked.Lines))
	}
}

func assertHasOps(t *testing.T, lines []DiffLine, wantOps ...string) {
	t.Helper()
	seen := map[string]bool{}
	for _, l := range lines {
		seen[l.Op] = true
	}
	for _, op := range wantOps {
		if !seen[op] {
			t.Errorf("expected diff line op %q in %+v", op, lines)
		}
	}
}

func TestCommitMergeConflictAndSafeRemove(t *testing.T) {
	setupTestHome(t)
	repoDir := initTestRepo(t, "lifecycle", true)

	info, err := Create(repoDir, "feature")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { _ = Remove(info.Path) })

	// Clean worktree refuses commit.
	if _, err := Commit(info.Path, "empty"); err == nil {
		t.Fatal("expected Commit error on clean tree")
	}

	// Dirty worktree refuses SafeRemove(force=false) and Merge.
	writeTestFile(t, filepath.Join(info.Path, "feature.txt"), "new feature\n")
	if err := SafeRemove(info.Path, false); err == nil {
		t.Fatal("expected SafeRemove(force=false) error on dirty worktree")
	}
	if _, err := Merge(info.Path, "", false); err == nil {
		t.Fatal("expected Merge error on dirty worktree")
	}

	// Commit succeeds and increments Ahead while clearing Dirty.
	res, err := Commit(info.Path, "feat: add feature file")
	if err != nil {
		t.Fatalf("Commit: %v", err)
	}
	if res.SHA == "" || res.ShortSHA == "" || res.Branch != info.Branch || res.Summary != "feat: add feature file" {
		t.Fatalf("unexpected CommitResult: %+v", res)
	}
	snap, err := Diff(info.Path)
	if err != nil {
		t.Fatalf("Diff after commit: %v", err)
	}
	if snap.Dirty || snap.Ahead != 1 || snap.BaseBranch != "main" {
		t.Fatalf("post-commit Snapshot = dirty:%v ahead:%d base:%q", snap.Dirty, snap.Ahead, snap.BaseBranch)
	}

	// Merge into main with removeAfter=true succeeds and cleans up worktree + branch.
	mres, err := Merge(info.Path, "", true)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if mres.MergedBranch != info.Branch || mres.TargetBranch != "main" || !mres.Removed || mres.SHA == "" {
		t.Fatalf("unexpected MergeResult: %+v", mres)
	}
	if _, err := os.Stat(info.Path); !os.IsNotExist(err) {
		t.Fatalf("worktree still exists after merge+remove: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repoDir, "feature.txt")); err != nil {
		t.Fatalf("merged file missing from main repo: %v", err)
	}

	// Conflict test: conflicting edits on main and worktree must abort cleanly.
	conflictInfo, err := Create(repoDir, "conflict")
	if err != nil {
		t.Fatalf("Create conflict: %v", err)
	}
	t.Cleanup(func() { _ = Remove(conflictInfo.Path) })

	writeTestFile(t, filepath.Join(repoDir, "readme.txt"), "main-side change\n")
	runTestGit(t, repoDir, "add", "readme.txt")
	runTestGit(t, repoDir, "commit", "-m", "main edit")

	writeTestFile(t, filepath.Join(conflictInfo.Path, "readme.txt"), "worktree-side change\n")
	if _, err := Commit(conflictInfo.Path, "worktree edit"); err != nil {
		t.Fatalf("Commit conflict: %v", err)
	}
	if _, err := Merge(conflictInfo.Path, "main", false); err == nil {
		t.Fatal("expected merge conflict error")
	}
	// Main repo must be clean (merge aborted, not left in MERGE_HEAD state).
	mainDirty, err := isDirty(repoDir)
	if err != nil || mainDirty {
		t.Fatalf("main repo left dirty after conflict abort: dirty=%v err=%v", mainDirty, err)
	}

	// Force SafeRemove removes dirty worktree and deletes agentdesk/* branch.
	writeTestFile(t, filepath.Join(conflictInfo.Path, "scratch.txt"), "discard me\n")
	if err := SafeRemove(conflictInfo.Path, true); err != nil {
		t.Fatalf("SafeRemove(force=true): %v", err)
	}
	if _, err := os.Stat(conflictInfo.Path); !os.IsNotExist(err) {
		t.Fatalf("worktree still exists after force SafeRemove: %v", err)
	}
}

func TestOpenPRWithFakeGHAndBareRemote(t *testing.T) {
	setupTestHome(t)
	bare := filepath.Join(t.TempDir(), "origin.git")
	runTestGit(t, t.TempDir(), "init", "--bare", bare)

	repoDir := initTestRepo(t, "pr-repo", true)
	runTestGit(t, repoDir, "remote", "add", "origin", bare)
	runTestGit(t, repoDir, "push", "-u", "origin", "main")

	info, err := Create(repoDir, "pr-branch")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { _ = Remove(info.Path) })

	writeTestFile(t, filepath.Join(info.Path, "pr.txt"), "pull request change\n")
	if _, err := Commit(info.Path, "feat: pr change"); err != nil {
		t.Fatalf("Commit: %v", err)
	}

	fakeGH := filepath.Join(t.TempDir(), "gh")
	script := "#!/bin/sh\necho 'https://github.com/example/repo/pull/42'\n"
	if err := os.WriteFile(fakeGH, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	prev := ghBin
	ghBin = fakeGH
	t.Cleanup(func() { ghBin = prev })

	pr, err := OpenPR(info.Path, "Add PR change", "Body text", "")
	if err != nil {
		t.Fatalf("OpenPR: %v", err)
	}
	if pr.URL != "https://github.com/example/repo/pull/42" || pr.Branch != info.Branch || pr.BaseBranch != "main" {
		t.Fatalf("unexpected PRResult: %+v", pr)
	}
}
