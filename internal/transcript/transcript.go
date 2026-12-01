// Package transcript reads Claude Code, Grok and Antigravity (agy) transcripts into one message
// shape, reading each file incrementally from where the last read stopped.
package transcript

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"agentdesk/internal/cache"
)

const (
	KindUser      = "user"
	KindAssistant = "assistant"
	KindTool      = "tool"
	KindQuestion  = "question"
	KindThinking  = "thinking" // a summary of the model's reasoning (only when the session shows them)
)

const tailBytes = 6 << 20
const maxMessages = 400

// maxHistory caps how far back a chat can be expanded (Expand).
const maxHistory = 20000

type DiffLine struct {
	Op   byte
	Text string
}

type Tool struct {
	ID      string
	Name    string
	Summary string
	Diff    []DiffLine
	Added   int // lines the edit adds and removes, counted before the diff is clipped
	Removed int
	Input   string   // the command, or the input as JSON
	Output  string   // what it returned, clipped
	Images  []string // images it returned, saved by ToolImages (names only)
	Failed  bool
}

type Question struct {
	Question string
	Options  []string
}

type Message struct {
	Kind      string
	Text      string
	Images    int
	From      string
	Tools     []Tool
	Questions []Question
	TS        string
	Pending   bool
	ID        string // the record's own id (Claude's uuid, Grok's prompt number), when it has one
	Shell     bool   // a shell command typed with "!", or its output
	Compacted bool   // the summary a compacted chat starts again from
}

type Meta struct {
	CustomTitle, AgentName, Model, Effort, Mode string
	InterruptedAt                               string // when you last pressed Esc to stop a turn (Claude records no hook for it)
	ModelSeen                                   int    `json:"-"`
	EffortSeen                                  int    `json:"-"`
}

type Transcript struct {
	Messages  []Message
	Queued    []Message // what the person typed while the agent was busy (requests.go)
	Meta      Meta
	LastTS    string
	Truncated bool
	Missing   bool
	Size      int64
}

type cached struct {
	t       Transcript
	partial string
}

// Reader caches what it has read of each file.
type Reader struct {
	mu     sync.Mutex
	files  *cache.Bounded[*cached]
	limits map[string]int // messages kept per file once expanded past maxMessages
}

// Caps on the files each cache remembers, well above the transcripts open
// at once (running agents and recent Desktop sessions), so a long-running
// engine forgets the ones it no longer reads.
const (
	readerFiles = 128
	tokenFiles  = 256
	helperFiles = 1024
	titleFiles  = 1024
)

func NewReader() *Reader {
	return &Reader{files: cache.New[*cached](readerFiles), limits: map[string]int{}}
}

// limitLocked is how many messages path keeps.
func (r *Reader) limitLocked(path string) int {
	if n := r.limits[path]; n > maxMessages {
		return n
	}
	return maxMessages
}

// Expand keeps by more messages of path from now on, reading the whole file
// once so earlier ones are there; later reads stay incremental.
func (r *Reader) Expand(path, agent string, by int) (Transcript, error) {
	r.mu.Lock()
	r.limits[path] = min(r.limitLocked(path)+by, maxHistory)
	r.files.Delete(path)
	r.mu.Unlock()
	return r.Read(path, agent)
}

var nonAlnum = regexp.MustCompile(`[^A-Za-z0-9]`)

// PathFor finds an agent's transcript when the hook did not record it.
func PathFor(agent, cwd, sessionID, explicit string) string {
	if explicit != "" {
		return explicit
	}
	if cwd == "" || sessionID == "" {
		return ""
	}
	home, _ := os.UserHomeDir()
	if agent == AgyAgent {
		return agyTranscript(home, sessionID)
	}
	if agent == "grok" {
		return filepath.Join(home, ".grok/sessions", url.PathEscape(cwd), sessionID, "chat_history.jsonl")
	}
	return filepath.Join(home, ".claude/projects", nonAlnum.ReplaceAllString(cwd, "-"), sessionID+".jsonl")
}

// Read returns the transcript at path, parsing only bytes not seen before.
func (r *Reader) Read(path, agent string) (Transcript, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	st, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Transcript{Missing: true}, nil
	}
	if err != nil {
		return Transcript{}, err
	}
	prev, _ := r.files.Get(path)
	if prev != nil && st.Size() == prev.t.Size {
		return prev.t, nil
	}
	fresh := prev == nil || st.Size() < prev.t.Size
	base := &cached{}
	start := int64(0)
	limit := r.limitLocked(path)
	if fresh {
		if limit == maxMessages {
			start = max(0, st.Size()-tailBytes) // an expanded chat reads from the start
		}
		base.t.Truncated = start > 0
	} else {
		base = &cached{t: prev.t, partial: prev.partial}
		start = prev.t.Size
	}
	text, err := readRange(path, start, st.Size())
	if err != nil {
		return Transcript{}, err
	}
	text = base.partial + text
	if fresh && start > 0 {
		if i := strings.IndexByte(text, '\n'); i >= 0 {
			text = text[i+1:]
		}
	}
	lines := strings.Split(text, "\n")
	partial := lines[len(lines)-1]
	t := parseLines(lines[:len(lines)-1], agent, base.t)
	t.Size = st.Size()
	if len(t.Queued) > maxMessages {
		t.Queued = t.Queued[len(t.Queued)-maxMessages:]
	}
	if len(t.Messages) > limit {
		t.Messages = t.Messages[len(t.Messages)-limit:]
		t.Truncated = true
	}
	r.files.Put(path, &cached{t: t, partial: partial})
	return t, nil
}

func readRange(path string, start, end int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	buf := make([]byte, end-start)
	if _, err := f.ReadAt(buf, start); err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return string(buf), nil
}

func parseLines(lines []string, agent string, t Transcript) Transcript {
	msgs := append([]Message(nil), t.Messages...)
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if agent == AgyAgent {
			t, msgs = parseAgyLine(line, t, msgs)
			continue
		}
		var rec record
		if json.Unmarshal([]byte(line), &rec) != nil {
			continue // a torn or foreign line
		}
		if agent == HelperAgent {
			rec.IsSidechain = false // a helper's own transcript is all sidechain; here it is the main line
		}
		if !rec.IsSidechain {
			t.Meta = metaOf(rec, t.Meta) // a helper's model or interrupt is not the session's
		}
		if rec.Type == "user" && rec.Message != nil && agent != "grok" {
			attachResults(msgs, rec.Message.Content)
		}
		items := parseClaude(rec)
		if agent == "grok" {
			items = parseGrok(rec)
		} else if q, ok := queuedPrompt(rec); ok {
			t.Queued = append(t.Queued, q)
		}
		if len(items) > 0 && rec.Timestamp != "" {
			t.LastTS = rec.Timestamp
		}
		for _, it := range items {
			it.TS = rec.Timestamp
			msgs = appendMessage(msgs, it)
		}
	}
	t.Messages = msgs
	return t
}

// A run of tool calls folds into one message, and so does a run of thinking.
func appendMessage(msgs []Message, m Message) []Message {
	if m.Kind == KindThinking && len(msgs) > 0 && msgs[len(msgs)-1].Kind == KindThinking {
		last := msgs[len(msgs)-1]
		last.Text += "\n\n" + m.Text
		last.TS = m.TS
		return append(msgs[:len(msgs)-1:len(msgs)-1], last)
	}
	if m.Kind == KindTool && len(msgs) > 0 && msgs[len(msgs)-1].Kind == KindTool {
		last := msgs[len(msgs)-1]
		last.Tools = append(append([]Tool(nil), last.Tools...), m.Tools...)
		last.TS = m.TS
		return append(msgs[:len(msgs)-1:len(msgs)-1], last)
	}
	return append(msgs, m)
}

var notATitle = regexp.MustCompile(`^(This session is being continued|Caveat:|\[Request interrupted)`)

// realPrompt reports whether m is something the person typed, not a peer's
// message or a note Claude Code wrote.
func realPrompt(m Message) bool {
	return m.Kind == KindUser && m.From == "" && strings.TrimSpace(m.Text) != "" && !notATitle.MatchString(m.Text) && !strings.HasPrefix(m.Text, "<")
}

// Title is the session's name, or its first real prompt.
func Title(t Transcript) string {
	if t.Meta.CustomTitle != "" {
		return t.Meta.CustomTitle
	}
	if t.Meta.AgentName != "" {
		return t.Meta.AgentName
	}
	for _, m := range t.Messages {
		if realPrompt(m) {
			return clip(m.Text, 60)
		}
	}
	return ""
}
