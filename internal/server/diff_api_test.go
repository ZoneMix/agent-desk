package server

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentdesk/internal/desktop"
	"agentdesk/internal/projects"
)

func TestDiffAPIForKeyAndProject(t *testing.T) {
	env := newTestEnv(t)
	wireFakeACP(t, env)

	repo := filepath.Join(env.home, "git-repo")
	initGitRepo(t, repo)
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("hello\nworld\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "notes.txt"), []byte("new file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	nonGit := filepath.Join(env.home, "plain-dir")
	mkdir(t, nonGit)

	// Rex agent in git repo.
	rexKey := env.agent("block:d1")
	env.eng.agents[0].Cwd = repo
	status, body := env.call("GET", "/api/diff?key="+url.QueryEscape(rexKey), cookieCred, nil)
	if status != http.StatusOK || body["isRepo"] != true || body["totalAdd"] != 2.0 {
		t.Fatalf("GET /api/diff rex: %d %v", status, body)
	}
	files, _ := body["files"].([]any)
	if len(files) != 2 {
		t.Fatalf("expected 2 diff files, got %v", files)
	}

	// Desktop session in non-git folder returns isRepo: false.
	env.eng.sessions = append(env.eng.sessions, desktop.Session{ID: "desk-1", Cwd: nonGit, Project: "plain-dir"})
	status, body = env.call("GET", "/api/diff?key=desktop:desk-1", cookieCred, nil)
	if status != http.StatusOK || body["isRepo"] != false {
		t.Fatalf("GET /api/diff non-git desktop: %d %v", status, body)
	}

	// ACP session in a worktree reports isRepo: true and isWorktree: true.
	status, created := env.call("POST", "/api/new", cookieCred, map[string]any{
		"agent": "agy", "dir": repo, "transport": "acp", "worktree": true, "label": "diff-wt",
	})
	if status != http.StatusOK {
		t.Fatalf("new ACP worktree: %d %v", status, created)
	}
	acpKey := created["key"].(string)
	status, body = env.call("GET", "/api/diff?key="+url.QueryEscape(acpKey), cookieCred, nil)
	if status != http.StatusOK || body["isRepo"] != true || body["isWorktree"] != true {
		t.Fatalf("GET /api/diff ACP worktree: %d %v", status, body)
	}

	// Project lookup in git repo and non-git dir.
	env.eng.mu.Lock()
	env.eng.projects = []*projects.Project{
		{ID: "p-git", Name: "GitProj", Dir: repo},
		{ID: "p-plain", Name: "PlainProj", Dir: nonGit},
	}
	env.eng.mu.Unlock()
	status, body = env.call("GET", "/api/diff?project=p-git", cookieCred, nil)
	if status != http.StatusOK || body["isRepo"] != true || body["totalAdd"] != 2.0 {
		t.Fatalf("GET /api/diff project git: %d %v", status, body)
	}
	status, body = env.call("GET", "/api/diff?project=p-plain", cookieCred, nil)
	if status != http.StatusOK || body["isRepo"] != false {
		t.Fatalf("GET /api/diff project plain: %d %v", status, body)
	}

	// Validation & 404 checks.
	if status, _ := env.call("GET", "/api/diff", cookieCred, nil); status != http.StatusBadRequest {
		t.Fatalf("missing query: %d, want 400", status)
	}
	if status, _ := env.call("GET", "/api/diff?key=agent:block:missing", cookieCred, nil); status != http.StatusNotFound {
		t.Fatalf("unknown key: %d, want 404", status)
	}
	if status, _ := env.call("GET", "/api/diff?project=missing", cookieCred, nil); status != http.StatusNotFound {
		t.Fatalf("unknown project: %d, want 404", status)
	}
}

func TestNewThreadWorktreeLaunchesInWorktreeDir(t *testing.T) {
	env := newTestEnv(t)
	repo := filepath.Join(env.home, "proj-repo")
	initGitRepo(t, repo)

	env.eng.projects = []*projects.Project{{ID: "p1", Name: "Demo", Dir: repo, MaxThreads: 2}}
	status, body := env.call("POST", "/api/threads/new", cookieCred, map[string]any{
		"project":  "p1",
		"title":    "Isolated fix",
		"prompt":   "Fix it cleanly",
		"agent":    "claude",
		"worktree": true,
	})
	if status != http.StatusOK {
		t.Fatalf("POST /api/threads/new worktree: %d %v", status, body)
	}
	env.eng.WaitBackground()

	env.eng.mu.Lock()
	th := env.eng.projects[0].Thread(body["thread"].(string))
	thDir := ""
	if th != nil {
		thDir = th.Dir
	}
	env.eng.mu.Unlock()

	if thDir == "" || thDir == repo || !strings.Contains(thDir, string(filepath.Separator)+"worktrees"+string(filepath.Separator)) {
		t.Fatalf("thread Dir = %q, want worktree path under worktrees/", thDir)
	}
	if !strings.Contains(env.calls(), "--cwd "+thDir) {
		t.Fatalf("expected thread launch in worktree dir %q, calls:\n%s", thDir, env.calls())
	}
}

func TestWorktreeLifecycleHTTP(t *testing.T) {
	env := newTestEnv(t)
	wireFakeACP(t, env)

	repo := filepath.Join(env.home, "wt-repo")
	initGitRepo(t, repo)

	status, created := env.call("POST", "/api/new", cookieCred, map[string]any{
		"agent": "agy", "dir": repo, "transport": "acp", "worktree": true, "label": "ship-it",
	})
	if status != http.StatusOK {
		t.Fatalf("new ACP worktree: %d %v", status, created)
	}
	key := created["key"].(string)
	sess, _ := env.eng.acpManager().Get(key)
	wtDir := sess.Cwd()

	// Modify a file inside the worktree.
	if err := os.WriteFile(filepath.Join(wtDir, "added.txt"), []byte("worktree line\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Dirty worktree refuses non-force remove with 409.
	if st, _ := env.call("POST", "/api/worktree/remove", cookieCred, map[string]any{"key": key, "force": false}); st != http.StatusConflict {
		t.Fatalf("dirty remove: %d, want 409", st)
	}

	// Commit via HTTP endpoint.
	st, commitBody := env.call("POST", "/api/worktree/commit", cookieCred, map[string]any{
		"key": key, "message": "feat: add worktree file",
	})
	if st != http.StatusOK || commitBody["shortSha"] == "" {
		t.Fatalf("POST /api/worktree/commit: %d %v", st, commitBody)
	}

	// Diff reports ahead=1, dirty=false, baseBranch=main.
	st, diffBody := env.call("GET", "/api/diff?key="+url.QueryEscape(key), cookieCred, nil)
	if st != http.StatusOK || diffBody["dirty"] != false || diffBody["ahead"] != 1.0 || diffBody["baseBranch"] != "main" {
		t.Fatalf("GET /api/diff after commit: %d %v", st, diffBody)
	}

	// Merge + remove cleans up the worktree and merges into main.
	st, mergeBody := env.call("POST", "/api/worktree/merge", cookieCred, map[string]any{
		"key": key, "remove": true,
	})
	if st != http.StatusOK || mergeBody["removed"] != true || mergeBody["targetBranch"] != "main" {
		t.Fatalf("POST /api/worktree/merge: %d %v", st, mergeBody)
	}
	if _, err := os.Stat(filepath.Join(repo, "added.txt")); err != nil {
		t.Fatalf("merged file missing from repo: %v", err)
	}
}
