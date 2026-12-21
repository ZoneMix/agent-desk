package worktree

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Merging a worktree into a branch the main repository is not on leaves that
// repository where it was, whether the merge works or not, and an error names
// a conflict only when there is one.
func TestMergeIntoAnotherBranch(t *testing.T) {
	for _, c := range []struct {
		name         string
		detached     bool // the main repository is on a commit, not a branch
		setup        func(t *testing.T, repo string)
		wantErr      string // empty: the merge works
		wantConflict bool
	}{
		{name: "merges", setup: func(*testing.T, string) {}},
		{name: "merges, from a detached HEAD", detached: true, setup: func(*testing.T, string) {}},
		{name: "conflict", wantErr: "conflict", wantConflict: true, setup: func(t *testing.T, repo string) {
			runTestGit(t, repo, "checkout", "-q", "release")
			writeTestFile(t, filepath.Join(repo, "readme.txt"), "release side\n")
			runTestGit(t, repo, "commit", "-qam", "release edit")
			runTestGit(t, repo, "checkout", "-q", "main")
		}},
		{name: "no git identity", wantErr: "user.email", setup: func(t *testing.T, repo string) {
			for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL", "EMAIL"} {
				t.Setenv(k, "") // restored when the test ends
				if err := os.Unsetenv(k); err != nil {
					t.Fatal(err)
				}
			}
			runTestGit(t, repo, "config", "--unset", "user.name")
			runTestGit(t, repo, "config", "--unset", "user.email")
			runTestGit(t, repo, "config", "user.useConfigOnly", "true") // never invent one from the host name
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			setupTestHome(t)
			repo := initTestRepo(t, "another-branch", true)
			runTestGit(t, repo, "branch", "release")
			info, err := Create(repo, "feature")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = Remove(info.Path) })
			writeTestFile(t, filepath.Join(info.Path, "readme.txt"), "worktree side\n")
			if _, err := Commit(info.Path, "worktree edit"); err != nil {
				t.Fatal(err)
			}
			c.setup(t, repo)
			if c.detached {
				runTestGit(t, repo, "checkout", "-q", "--detach")
			}
			branch, commit := currentBranch(repo), runTestGit(t, repo, "rev-parse", "HEAD")
			before := runTestGit(t, repo, "rev-parse", "release")

			res, err := Merge(info.Path, "release", c.wantErr == "")

			if b, at := currentBranch(repo), runTestGit(t, repo, "rev-parse", "HEAD"); b != branch || at != commit {
				t.Errorf("main repository is on %s %s, want %s %s", b, at, branch, commit)
			}
			if dirty, err := isDirty(repo); err != nil || dirty {
				t.Errorf("main repository dirty = %v (%v)", dirty, err)
			}
			after := runTestGit(t, repo, "rev-parse", "release")
			if c.wantErr == "" {
				if err != nil {
					t.Fatalf("Merge: %v", err)
				}
				if after == before || res.SHA != after {
					t.Errorf("release is at %s (was %s), result %+v", after, before, res)
				}
				if left := runTestGit(t, repo, "branch", "--list", info.Branch); !res.Removed || left != "" {
					t.Errorf("removed = %v, worktree branch left: %q", res.Removed, left)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("error = %v, want it to say %q", err, c.wantErr)
			}
			if got := strings.Contains(err.Error(), "conflict"); got != c.wantConflict {
				t.Errorf("says conflict = %v, want %v: %v", got, c.wantConflict, err)
			}
			if after != before {
				t.Errorf("release moved from %s to %s", before, after)
			}
		})
	}
}
