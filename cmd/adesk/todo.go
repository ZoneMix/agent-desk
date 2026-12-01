package main

// adesk todo: an agent's view of the requests the person made in its chat
// (the pane it runs in, from REX_BLOCK).
//
//	adesk todo list [--all]
//	adesk todo start ID [--note TEXT]
//	adesk todo done ID [--note TEXT]
//	adesk todo note ID TEXT
//	adesk todo reopen ID
//	adesk todo add [--parent ID] TEXT
//	adesk todo hook session|prompt|stop   (agentdesk-hook: the hook's JSON on stdin)

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"agentdesk/internal/todos"
)

const (
	todoTimeout = 20 * time.Second
	hookTimeout = 3 * time.Second // a hook must never hold Claude up for long
	listChars   = 200
	maxHookBody = 1 << 20
)

const todoUsage = "usage: adesk todo list [--all] | start ID [--note TEXT] | done ID [--note TEXT] | note ID TEXT | reopen ID | add [--parent ID] TEXT"

type todoItem struct {
	ID, Parent         int
	Text, Status, Note string
	From, Chat         string
	Carried, Earlier   bool
}

type todoList struct {
	Items  []todoItem
	Counts todos.Counts
}

var statusWords = map[string]string{todos.Open: "open", todos.Doing: "in progress", todos.Done: "done", todos.Dropped: "dropped"}

func runTodo(args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) == 0 {
		return errors.New(todoUsage)
	}
	if args[0] == "hook" {
		return todoHook(args[1:], stdin, stdout)
	}
	block := os.Getenv("REX_BLOCK")
	if block == "" {
		return errors.New("run adesk todo from an agent in a Rex pane (REX_BLOCK is not set)")
	}
	switch args[0] {
	case "list":
		return listTodos(block, args[1:], stdout)
	case "start", "done", "note", "reopen":
		return changeTodo(block, args[0], args[1:], stdout)
	case "add":
		return addTodo(block, args[1:], stdout)
	}
	return errors.New(todoUsage)
}

func agentCall(body map[string]any, out any) error {
	return call("POST", "/api/todos/agent", body, out, todoTimeout)
}

func listTodos(block string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("todo list", flag.ContinueOnError)
	all := fs.Bool("all", false, "include finished and dropped requests")
	if err := fs.Parse(args); err != nil {
		return err
	}
	var r todoList
	if err := agentCall(map[string]any{"block": block, "op": "list"}, &r); err != nil {
		return err
	}
	printTodos(stdout, r, *all)
	return nil
}

func printTodos(w io.Writer, r todoList, all bool) {
	n := r.Counts
	fmt.Fprintf(w, "Requests in this chat: %d of %d done.\n", n.Done, n.Total)
	parents := map[int]bool{}
	for _, it := range r.Items {
		parents[it.Parent] = true
	}
	shown := 0
	for i := len(r.Items) - 1; i >= 0; i-- { // oldest first
		it := r.Items[i]
		unfinished := it.Status == todos.Open || it.Status == todos.Doing
		// A message split into parts is done through its parts; earlier items
		// predate tracking and are not counted in "N of M done".
		if !all && (it.Earlier || !unfinished || parents[it.ID]) {
			continue
		}
		shown++
		extra := ""
		if it.Parent > 0 {
			extra = fmt.Sprintf(" (part of #%d)", it.Parent)
		}
		if it.Carried {
			extra += " (from the earlier session in this pane)"
		}
		if it.Earlier {
			extra += " (before tracking)"
		}
		fmt.Fprintf(w, "#%d [%s]%s %s\n", it.ID, statusWords[it.Status], extra, clipLine(it.Text, listChars))
		if it.Note != "" {
			fmt.Fprintf(w, "    note: %s\n", clipLine(it.Note, listChars))
		}
	}
	if shown == 0 {
		fmt.Fprintln(w, "Nothing open.")
	}
}

// parseAnywhere parses flags before, between or after the other words
// ("done 12 --note ..." and "done --note ... 12" alike) and returns the words.
func parseAnywhere(fs *flag.FlagSet, args []string) ([]string, error) {
	var words []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if fs.NArg() == 0 {
			return words, nil
		}
		words = append(words, fs.Arg(0))
		args = fs.Args()[1:]
	}
}

func clipLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

func changeTodo(block, op string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("todo "+op, flag.ContinueOnError)
	note := fs.String("note", "", "a short note: what you did, or where it stands")
	words, err := parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	if len(words) < 1 {
		return errors.New(todoUsage)
	}
	id, ok := todos.ParseID(words[0])
	if !ok {
		return fmt.Errorf("not a request number: %s", words[0])
	}
	body := map[string]any{"block": block, "op": op, "id": id}
	text := *note
	if op == "note" {
		text = strings.Join(words[1:], " ")
	}
	if text != "" || op == "note" {
		body["note"] = text
	}
	var r struct{ Item todoItem }
	if err := agentCall(body, &r); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "#%d is %s.\n", r.Item.ID, statusWords[r.Item.Status])
	return nil
}

func addTodo(block string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("todo add", flag.ContinueOnError)
	parent := fs.String("parent", "", "the request this is a step of")
	words, err := parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	body := map[string]any{"block": block, "op": "add", "text": strings.Join(words, " ")}
	if *parent != "" {
		id, ok := todos.ParseID(*parent)
		if !ok {
			return fmt.Errorf("not a request number: %s", *parent)
		}
		body["parent"] = id
	}
	var r struct{ Item todoItem }
	if err := agentCall(body, &r); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Added #%d.\n", r.Item.ID)
	return nil
}

type hookPayload struct {
	SessionID          string `json:"session_id"`
	SessionIDCamel     string `json:"sessionId"`
	ConversationID     string `json:"conversationId"`
	TranscriptPath     string `json:"transcript_path"`
	TranscriptCamel    string `json:"transcriptPath"`
	Cwd                string `json:"cwd"`
	Source             string `json:"source"`
	Prompt             string `json:"prompt"`
	LastUserInput      string `json:"lastUserInput"`
	StopHookActive     bool   `json:"stop_hook_active"`
	ContinuationActive bool   `json:"continuationActive"`
	ContinuationSnake  bool   `json:"continuation_active"`
	TerminationReason  string `json:"terminationReason"`
	TerminationSnake   string `json:"termination_reason"`
	InvocationNum      int    `json:"invocationNum"`
	InvocationSnake    int    `json:"invocation_num"`
	FullyIdle          *bool  `json:"fullyIdle"`
	FullyIdleSnake     *bool  `json:"fully_idle"`
}

func firstNonEmpty(xs ...string) string {
	for _, x := range xs {
		if x != "" {
			return x
		}
	}
	return ""
}

// todoHook passes a Claude Code, Antigravity (agy), or Grok hook event to the
// engine and prints the JSON the hook should answer with, or nothing. It never
// starts the engine and gives up quickly: a hook must not hold the agent up.
func todoHook(args []string, stdin io.Reader, stdout io.Writer) error {
	fs := flag.NewFlagSet("todo hook", flag.ContinueOnError)
	agent := fs.String("agent", "", "agent kind: claude, agy, or grok")
	words, err := parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	if len(words) != 1 {
		return errors.New("usage: adesk todo hook [--agent NAME] session|prompt|stop (the hook's JSON on stdin)")
	}
	var in hookPayload
	if err := json.NewDecoder(io.LimitReader(stdin, maxHookBody)).Decode(&in); err != nil {
		return fmt.Errorf("unreadable hook input: %w", err)
	}
	invNum := in.InvocationNum
	if invNum == 0 {
		invNum = in.InvocationSnake
	}
	fullyIdle := in.FullyIdle
	if fullyIdle == nil {
		fullyIdle = in.FullyIdleSnake
	}
	body := map[string]any{
		"event":             words[0],
		"agent":             *agent,
		"block":             os.Getenv("REX_BLOCK"),
		"session":           firstNonEmpty(in.SessionID, in.SessionIDCamel, in.ConversationID),
		"cwd":               in.Cwd,
		"transcript":        firstNonEmpty(in.TranscriptPath, in.TranscriptCamel),
		"source":            in.Source,
		"prompt":            firstNonEmpty(in.Prompt, in.LastUserInput),
		"stopActive":        in.StopHookActive || in.ContinuationActive || in.ContinuationSnake,
		"terminationReason": firstNonEmpty(in.TerminationReason, in.TerminationSnake),
		"invocationNum":     invNum,
	}
	if fullyIdle != nil {
		body["fullyIdle"] = *fullyIdle
	}
	var r struct {
		Output json.RawMessage `json:"output"`
	}
	if err := send("POST", "/api/todos/hook", body, &r, hookTimeout); err != nil {
		return err
	}
	if out := strings.TrimSpace(string(r.Output)); out != "" && out != "null" {
		fmt.Fprintln(stdout, out)
	}
	return nil
}
