package ui

import (
	"agentdesk/internal/transcript"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

func TestNarrowLayoutShowsOneColumn(t *testing.T) {
	for _, c := range []struct {
		width int
		split bool
	}{{89, false}, {90, true}} {
		t.Run(strconv.Itoa(c.width), func(t *testing.T) {
			fakeHome(t)
			m := start(t, c.width, 30, agent("b1", "alpha", "idle"))
			list := screenText(m)
			if !strings.Contains(list, "Sessions") {
				t.Fatalf("no list:\n%s", list)
			}
			if got := strings.Contains(list, "Pick a chat on the left"); got != c.split {
				t.Errorf("empty pane beside the list = %v, want %v:\n%s", got, c.split, list)
			}
			press(m, "enter")
			chat := screenText(m)
			if !strings.Contains(chat, "+ Skills") {
				t.Fatalf("no chat:\n%s", chat)
			}
			if got := strings.Contains(chat, "Sessions"); got != c.split {
				t.Errorf("list beside the chat = %v, want %v:\n%s", got, c.split, chat)
			}
		})
	}
}

// The terminal view redraws on every change of the screen, including one
// that keeps its length (a ticking timer, a spinner frame).
func TestTerminalViewFollowsScreen(t *testing.T) {
	fakeHome(t)
	setScreen(t, "elapsed 1s\n")
	m := start(t, 120, 40, agent("b1", "alpha", "idle"))
	deliver(m, press(m, "enter", "ctrl+g")...)
	if !strings.Contains(screenText(m), "elapsed 1s") {
		t.Fatalf("terminal view not shown:\n%s", screenText(m))
	}
	m.Update(screenMsg{pane: 0, target: Target{"agent", "b1"}, text: "elapsed 2s\n"})
	if s := screenText(m); !strings.Contains(s, "elapsed 2s") {
		t.Fatalf("terminal view is stale:\n%s", s)
	}
}

// sgr is the styling the TUI writes itself; agent text must add nothing.
var sgr = regexp.MustCompile(`\x1b\[[0-9;:]*m`)

// Device control and application strings in agent text would reach the
// terminal: Bubble Tea's renderer passes them through, and a terminal
// answers some (DECRQSS here) by typing into the app.
func TestAgentTextCannotSendTerminalControls(t *testing.T) {
	const controls = "\x1bP$qm\x1b\\ \x1b_Ga=d\x1b\\ \x07"
	cases := []struct {
		name, state, screen string
		transcript          bool
		keys                []string
	}{
		{"conversation, title and chips", "idle", "", true, []string{"enter"}},
		{"terminal view", "idle", "$ echo zebra " + controls + "\n", false, []string{"enter", "ctrl+g"}},
		{"prompt card", "blocked", "Allow it?\n❯ 1. Yes\n      zebra " + controls + "\n  2. No\n", false, []string{"enter"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			home := fakeHome(t)
			setScreen(t, c.screen)
			a := agent("b1", "alpha", c.state)
			if c.transcript {
				a.TranscriptPath = transcriptFile(t, home, controls)
			}
			m := start(t, 120, 40, a)
			deliver(m, press(m, c.keys...)...)
			if s := screenText(m); !strings.Contains(s, "zebra") {
				t.Fatalf("agent text not shown:\n%s", s)
			}
			rest := sgr.ReplaceAllString(m.View().Content, "")
			if i := strings.IndexFunc(rest, func(r rune) bool { return unicode.IsControl(r) && r != '\n' }); i >= 0 {
				t.Fatalf("control character reached the terminal: %q", rest[max(0, i-20):min(len(rest), i+20)])
			}
		})
	}
}

// transcriptFile is a Claude transcript with text in its prompt, reply,
// tool call, model, effort and permission mode.
func transcriptFile(t *testing.T, dir, text string) string {
	t.Helper()
	records := []any{
		map[string]any{"type": "user", "timestamp": "2026-01-01T00:00:00Z",
			"message": map[string]any{"content": "say zebra " + text}},
		map[string]any{"type": "permission-mode", "permissionMode": "plan" + text},
		map[string]any{"type": "assistant", "timestamp": "2026-01-01T00:00:01Z", "effort": "high" + text,
			"message": map[string]any{"model": "claude-zebra" + text, "content": []any{
				map[string]any{"type": "text", "text": "zebra " + text},
				map[string]any{"type": "tool_use", "id": "t1", "name": "Bash", "input": map[string]any{"command": "echo zebra " + text}},
			}}},
	}
	var lines []string
	for _, r := range records {
		b, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, string(b))
	}
	path := filepath.Join(dir, "session.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// Reading earlier in a chat, a new transcript line must not jump the view to
// the bottom; at the bottom it keeps following.
func TestNewLinesKeepTheReadingPosition(t *testing.T) {
	p := newPane(NewTheme())
	r := NewRenderer(NewTheme())
	p.show(Target{"agent", "b1"})
	p.resize(80, 20)
	p.layout(4)
	long := func(n int) transcript.Transcript {
		var msgs []transcript.Message
		for i := 0; i < n; i++ {
			msgs = append(msgs, transcript.Message{Kind: transcript.KindAssistant, Text: fmt.Sprintf("reply %d", i)})
		}
		return transcript.Transcript{Messages: msgs, Size: int64(n)}
	}
	p.setTranscript(long(60), "claude")
	p.refresh(r, false)
	if !p.vp.AtBottom() {
		t.Fatal("a chat should open at its end")
	}
	p.vp.SetYOffset(5)
	p.setTranscript(long(61), "claude")
	p.refresh(r, false)
	if p.vp.YOffset() != 5 {
		t.Fatalf("reading position moved to %d after a new line", p.vp.YOffset())
	}
	p.vp.GotoBottom()
	p.setTranscript(long(62), "claude")
	p.refresh(r, false)
	if !p.vp.AtBottom() {
		t.Fatal("at the end, a new line should keep the view at the end")
	}
	p.resize(70, 20)
	p.vp.SetYOffset(3)
	p.refresh(r, false)
	if p.vp.YOffset() != 3 {
		t.Fatalf("a resize moved the reading position to %d", p.vp.YOffset())
	}
}
