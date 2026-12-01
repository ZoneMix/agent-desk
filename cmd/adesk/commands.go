package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"agentdesk/internal/server"
)

const waitSlack = 30 * time.Second

func newThread(args []string) error {
	fs := flag.NewFlagSet("thread new", flag.ContinueOnError)
	title := fs.String("title", "", "short title")
	agent := fs.String("agent", "claude", "claude or grok")
	model := fs.String("model", "", "model ID")
	effort := fs.String("effort", "", "low, medium, high, xhigh or max")
	after := fs.String("after", "", "thread IDs this one waits for, comma separated")
	parent := fs.String("parent", "", "parent thread ID")
	proj := fs.String("project", "", "project ID")
	if err := fs.Parse(args); err != nil {
		return err
	}
	task := strings.Join(fs.Args(), " ")
	if task == "-" {
		b, err := io.ReadAll(os.Stdin)
		if err != nil {
			return err
		}
		task = string(b)
	}
	p, err := current(*proj)
	if err != nil {
		return err
	}
	var afterIDs []string
	if *after != "" {
		afterIDs = strings.Split(*after, ",")
	}
	var r struct{ Thread string }
	body := map[string]any{"project": p.ID, "title": *title, "prompt": task, "agent": *agent, "model": *model, "effort": *effort, "after": afterIDs, "parent": *parent}
	if err := call("POST", "/api/threads/new", body, &r, 30*time.Second); err != nil {
		return err
	}
	fmt.Printf("Started thread %s: %s\n", r.Thread, *title)
	return nil
}

func threadFor(args []string, n int) (project, string, []string, error) {
	fs := flag.NewFlagSet("thread", flag.ContinueOnError)
	proj := fs.String("project", "", "project ID")
	reopen := fs.Bool("reopen", false, "reopen instead of resolving")
	if err := fs.Parse(args); err != nil {
		return project{}, "", nil, err
	}
	if fs.NArg() < n {
		return project{}, "", nil, errors.New("missing thread ID")
	}
	p, err := current(*proj)
	rest := fs.Args()[1:]
	if *reopen {
		rest = append([]string{"--reopen"}, rest...)
	}
	return p, fs.Arg(0), rest, err
}

func readThread(args []string) error {
	p, id, _, err := threadFor(args, 1)
	if err != nil {
		return err
	}
	for _, t := range p.Threads {
		if t.ID == id {
			fmt.Printf("%s  %s  %s\n\n", t.ID, t.State, t.Title)
			if t.Key == "" {
				fmt.Println(t.Summary)
				return nil
			}
			var m struct {
				Messages []struct{ Kind, Text string }
			}
			if err := call("GET", "/api/messages?key="+url.QueryEscape(t.Key), nil, &m, 20*time.Second); err != nil {
				return err
			}
			for i := len(m.Messages) - 1; i >= 0; i-- {
				if m.Messages[i].Kind == "assistant" {
					fmt.Println(m.Messages[i].Text)
					return nil
				}
			}
			fmt.Println("(no reply yet)")
			return nil
		}
	}
	return errors.New("no thread " + id)
}

func sendThread(args []string) error {
	p, id, rest, err := threadFor(args, 2)
	if err != nil {
		return err
	}
	return call("POST", "/api/threads/send", map[string]any{"project": p.ID, "thread": id, "text": strings.Join(rest, " ")}, nil, 30*time.Second)
}

func resolveThread(args []string) error {
	p, id, rest, err := threadFor(args, 1)
	if err != nil {
		return err
	}
	resolved := !(len(rest) > 0 && rest[0] == "--reopen")
	if err := call("POST", "/api/threads/resolve", map[string]any{"project": p.ID, "thread": id, "resolved": resolved}, nil, 20*time.Second); err != nil {
		return err
	}
	fmt.Printf("Thread %s %s.\n", id, map[bool]string{true: "resolved", false: "reopened"}[resolved])
	return nil
}

func seqFile(projectID string) string {
	return filepath.Join(server.StateDir(), "wait-"+projectID+".seq")
}

// waitThreads blocks until a thread finishes or needs the user.
func waitThreads(args []string) error {
	fs := flag.NewFlagSet("thread wait", flag.ContinueOnError)
	proj := fs.String("project", "", "project ID")
	timeout := fs.Int("timeout", 3600, "seconds to wait")
	if err := fs.Parse(args); err != nil {
		return err
	}
	p, err := current(*proj)
	if err != nil {
		return err
	}
	since := 0
	if b, err := os.ReadFile(seqFile(p.ID)); err == nil {
		since, _ = strconv.Atoi(strings.TrimSpace(string(b)))
	}
	var r struct {
		Events []struct{ Thread, Title, State, Summary string }
		Seq    int
	}
	path := fmt.Sprintf("/api/threads/wait?project=%s&since=%d&timeout=%d", p.ID, since, *timeout)
	if err := call("GET", path, nil, &r, time.Duration(*timeout)*time.Second+waitSlack); err != nil {
		return err
	}
	_ = os.WriteFile(seqFile(p.ID), []byte(strconv.Itoa(r.Seq)), 0o600) // a lost cursor only repeats events
	if len(r.Events) == 0 {
		fmt.Println("No thread changed. Run adesk thread wait again to keep listening.")
		return nil
	}
	for _, ev := range r.Events {
		fmt.Printf("%s  %s: %s\n", ev.Thread, ev.Title, ev.State)
		if s := firstLine(ev.Summary); s != "" {
			fmt.Printf("    %s\n", s)
		}
	}
	return nil
}

func run(args []string) error {
	if len(args) >= 2 && args[0] == "project" && args[1] == "list" {
		list, err := projects()
		for _, p := range list {
			fmt.Printf("%s  %s  %s  (%d threads)\n", p.ID, p.Name, p.Dir, len(p.Threads))
		}
		return err
	}
	if len(args) >= 1 && args[0] == "todo" {
		return runTodo(args[1:], os.Stdin, os.Stdout)
	}
	if len(args) >= 1 && args[0] == "mcp" {
		return runMCP(args[1:], os.Stdin, os.Stdout)
	}
	if len(args) < 2 || args[0] != "thread" {
		return errors.New("usage: adesk thread new|list|read|send|resolve|wait ...  or  adesk todo list|start|done|note|add ...  or  adesk mcp [--chat KEY]  or  adesk project list")
	}
	rest := args[2:]
	switch args[1] {
	case "new":
		return newThread(rest)
	case "list":
		fs := flag.NewFlagSet("thread list", flag.ContinueOnError)
		proj := fs.String("project", "", "project ID")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		p, err := current(*proj)
		if err == nil {
			printThreads(p)
		}
		return err
	case "read":
		return readThread(rest)
	case "send":
		return sendThread(rest)
	case "resolve":
		return resolveThread(rest)
	case "wait":
		return waitThreads(rest)
	}
	return fmt.Errorf("unknown command: thread %s", args[1])
}
