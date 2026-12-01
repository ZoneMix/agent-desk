// adesk: manage an Agent Desk project's threads (used by orchestrators).
//
//	adesk thread new --title T [--agent claude|grok] [--model M] [--effort E] [--after ID,ID] [--parent ID] -- TASK
//	adesk thread list
//	adesk thread read ID
//	adesk thread send ID MESSAGE
//	adesk thread resolve ID [--reopen]
//	adesk thread wait [--timeout SECONDS]
//	adesk project list
//	adesk todo list|start|done|note|reopen|add ...   (this chat's requests; see todo.go)
//	adesk mcp [--chat KEY]                           (stdio MCP server for requests; see mcp.go)
//
// The project comes from --project, or from the current folder.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"agentdesk/internal/server"
)

type thread struct {
	ID, Title, Agent, Model, State, Summary, Key, Failed string
	After                                                []string
	Unblocks, DepsDone, DepsTotal                        int
}

type project struct {
	ID, Name, Dir string
	Threads       []thread
}

// unreachable is a request that never reached the engine.
type unreachable struct{ err error }

func (u unreachable) Error() string { return u.err.Error() }

// call asks the engine, starting it first when it is not running.
func call(method, path string, body any, out any, timeout time.Duration) error {
	err := send(method, path, body, out, timeout)
	var u unreachable
	if !errors.As(err, &u) {
		return err
	}
	if exec.Command("agentdesk-server", "ensure").Run() == nil {
		return send(method, path, body, out, timeout)
	}
	return fmt.Errorf("the Agent Desk engine is not running (agentdesk-server ensure): %w", u.err)
}

// send asks the engine once.
func send(method, path string, body any, out any, timeout time.Duration) error {
	tok, err := server.Token()
	if err != nil {
		return err
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, server.BaseURL()+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	res, err := (&http.Client{Timeout: timeout}).Do(req)
	if err != nil {
		return unreachable{err}
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK {
		var e struct{ Error string }
		_ = json.Unmarshal(data, &e) // a non-JSON error falls back to the status
		if e.Error == "" {
			e.Error = res.Status
		}
		return errors.New(e.Error)
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

func projects() ([]project, error) {
	var r struct{ Projects []project }
	return r.Projects, call("GET", "/api/projects", nil, &r, 20*time.Second)
}

// current picks the project from --project or the folder we are in.
func current(flagID string) (project, error) {
	list, err := projects()
	if err != nil {
		return project{}, err
	}
	cwd, _ := os.Getwd()
	cwd, _ = filepath.EvalSymlinks(cwd)
	var best project
	for _, p := range list {
		if p.ID == flagID || (flagID == "" && (cwd == p.Dir || strings.HasPrefix(cwd, p.Dir+"/")) && len(p.Dir) > len(best.Dir)) {
			best = p
		}
	}
	if best.ID == "" {
		return best, errors.New("no Agent Desk project here; pass --project ID (see adesk project list)")
	}
	return best, nil
}

func printThreads(p project) {
	if len(p.Threads) == 0 {
		fmt.Println("No threads yet.")
		return
	}
	for _, t := range p.Threads {
		extra := ""
		if t.DepsTotal > 0 {
			extra += fmt.Sprintf("  waits on %s (%d/%d done)", strings.Join(t.After, ","), t.DepsDone, t.DepsTotal)
		}
		if t.Unblocks > 0 {
			extra += fmt.Sprintf("  unblocks %d", t.Unblocks)
		}
		fmt.Printf("%s  %-9s %s  [%s]%s\n", t.ID, t.State, t.Title, t.Agent, extra)
		if t.Failed != "" {
			fmt.Printf("    failed: %s\n", t.Failed)
		} else if s := firstLine(t.Summary); s != "" {
			fmt.Printf("    %s\n", s)
		}
	}
}

func firstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) != "" {
			return strings.TrimSpace(l)
		}
	}
	return ""
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "adesk:", err)
		os.Exit(1)
	}
}
