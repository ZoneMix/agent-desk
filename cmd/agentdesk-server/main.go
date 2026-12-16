// agentdesk-server: the local engine behind the Agent Desk GUIs (the Mac
// app and the Rex-tab GUI).
//
//	agentdesk-server serve    run in the foreground
//	agentdesk-server ensure   start it in the background if needed
//	agentdesk-server url      print a one-time sign-in link (valid a minute)
//	agentdesk-server token    print the session token (for the Mac app)
//	agentdesk-server stop     stop it
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"agentdesk/internal/agents"
	"agentdesk/internal/live"
	"agentdesk/internal/server"
)

const (
	startWait = 8 * time.Second
	pollEvery = 100 * time.Millisecond
)

func healthy() bool {
	c := http.Client{Timeout: time.Second}
	res, err := c.Get(server.BaseURL() + "/healthz")
	if err != nil {
		return false
	}
	res.Body.Close()
	return res.StatusCode == http.StatusOK
}

func serve() error {
	tok, err := server.Token()
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(server.Port()))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hub, err := live.Start(ctx, agents.RexBin())
	if err != nil {
		return err
	}
	engine := server.NewEngine(hub)
	defer func() {
		cancel()
		engine.Shutdown()
	}()
	go engine.Run(ctx)
	srv := server.New(engine, tok, server.Port())
	httpSrv := &http.Server{Handler: srv, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-srv.Quit()
		_ = httpSrv.Close() // stopping anyway
	}()
	pid := filepath.Join(server.StateDir(), "server.pid")
	_ = os.WriteFile(pid, []byte(strconv.Itoa(os.Getpid())), 0o600) // only used for diagnosis
	defer os.Remove(pid)
	if err := httpSrv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func ensure() error {
	if healthy() {
		return nil
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	// The Mac app's first run comes here before anything has made the state folder.
	if err := os.MkdirAll(server.StateDir(), 0o700); err != nil {
		return err
	}
	logf, err := os.OpenFile(filepath.Join(server.StateDir(), "server.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	cmd := exec.Command(self, "serve")
	cmd.Stdout, cmd.Stderr = logf, logf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = cmd.Process.Release() // it runs on its own
	for deadline := time.Now().Add(startWait); time.Now().Before(deadline); time.Sleep(pollEvery) {
		if healthy() {
			return nil
		}
	}
	return errors.New("the server did not start; see " + filepath.Join(server.StateDir(), "server.log"))
}

func authPost(path string) (*http.Response, error) {
	tok, err := server.Token()
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodPost, server.BaseURL()+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	return http.DefaultClient.Do(req)
}

func url() error {
	if err := ensure(); err != nil {
		return err
	}
	res, err := authPost("/auth/nonce")
	if err != nil {
		return err
	}
	defer res.Body.Close()
	var body struct {
		Nonce string `json:"nonce"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil || body.Nonce == "" {
		return errors.New("could not get a sign-in link")
	}
	fmt.Println(server.BaseURL() + "/auth/login?nonce=" + body.Nonce)
	return nil
}

// ensureUserPath adds standard user tool directories to PATH when the engine
// is started from a macOS GUI app (whose LaunchServices PATH omits ~/.local/bin
// and Homebrew).
func ensureUserPath() {
	parts := filepath.SplitList(os.Getenv("PATH"))
	var extra []string
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		extra = append(extra,
			filepath.Join(home, ".local", "bin"),
			filepath.Join(home, ".grok", "bin"),
			filepath.Join(home, ".claude", "bin"),
		)
	}
	extra = append(extra, "/opt/homebrew/bin", "/usr/local/bin")
	added := false
	for _, dir := range extra {
		if slices.Contains(parts, dir) {
			continue
		}
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			parts = append(parts, dir)
			added = true
		}
	}
	if added {
		_ = os.Setenv("PATH", strings.Join(parts, string(os.PathListSeparator)))
	}
}

func main() {
	ensureUserPath()
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	var err error
	switch cmd {
	case "serve":
		err = serve()
	case "ensure":
		if err = ensure(); err == nil {
			fmt.Println(server.Port())
		}
	case "url":
		err = url()
	case "token":
		var tok string
		if tok, err = server.Token(); err == nil {
			fmt.Println(tok)
		}
	case "stop":
		if healthy() {
			var res *http.Response
			if res, err = authPost("/auth/shutdown"); err == nil {
				res.Body.Close()
			}
		}
	default:
		err = fmt.Errorf("usage: agentdesk-server [serve|ensure|url|token|stop]")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "agentdesk-server:", err)
		os.Exit(1)
	}
}
