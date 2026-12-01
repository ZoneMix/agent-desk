package ui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

const promptScreen = "Do you want to make this edit?\n" +
	"❯ 1. Yes\n  2. Yes, and don't ask again\n  3. No, and tell Claude what to do differently\n"

// waiting opens the chat of a blocked agent whose screen shows a prompt.
func waiting(t *testing.T) *Model {
	t.Helper()
	fakeHome(t)
	setScreen(t, promptScreen)
	m := start(t, 120, 40, agent("b1", "alpha", "blocked"))
	deliver(m, press(m, "enter")...) // opening the chat reads its screen
	if !strings.Contains(screenText(m), "tab to answer") {
		t.Fatal("the prompt card did not show")
	}
	return m
}

func TestComposerNeverAnswersPrompt(t *testing.T) {
	cases := []struct {
		name   string
		act    func(m *Model) []tea.Cmd
		draft  string
		queued bool
	}{
		{"typed digit", func(m *Model) []tea.Cmd { return press(m, "1") }, "1", false},
		{"enter queues the text", func(m *Model) []tea.Cmd { return press(m, "2", "enter") }, "", true},
		{"paste leaves the card", func(m *Model) []tea.Cmd {
			cmds := append(press(m, "tab"), paste(m, "3"))
			return append(cmds, press(m, "1")...)
		}, "31", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := waiting(t)
			run(c.act(m)...)
			if calls := agentCalls(t); len(calls) > 0 {
				t.Fatalf("keys reached the agent: %q", calls)
			}
			if got := composer(m); got != c.draft {
				t.Errorf("composer = %q, want %q", got, c.draft)
			}
			if got := strings.Contains(screenText(m), "Queued 1"); got != c.queued {
				t.Errorf("queued shown = %v, want %v", got, c.queued)
			}
		})
	}
}

func TestPromptCardAnswers(t *testing.T) {
	cases := []struct {
		name string
		keys []string
	}{
		{"digit", []string{"tab", "2"}},
		{"arrows and enter", []string{"tab", "down", "down", "up", "enter"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := waiting(t)
			typeText(m, "keep")
			run(press(m, c.keys...)...)
			if calls := agentCalls(t); !slices.Equal(calls, []string{"key b1 2"}) {
				t.Fatalf("agent got %q, want option 2 pressed once", calls)
			}
			typeText(m, "!") // answering hands the keys back to the composer
			if got := composer(m); got != "keep!" {
				t.Errorf("composer = %q, want %q", got, "keep!")
			}
		})
	}
}

func TestRenameEditorTakesEveryKey(t *testing.T) {
	m := waiting(t)
	var got struct{ auth, key, title string }
	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		got.auth, got.key, got.title = r.Header.Get("Authorization"), body["key"], body["title"]
	}))
	defer engine.Close()
	u, err := url.Parse(engine.URL)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGENTDESK_PORT", u.Port())

	press(m, "tab", "ctrl+k") // the card has the keys when the palette opens
	typeText(m, "rename")
	press(m, "enter")
	typeText(m, "2")
	cmds := append([]tea.Cmd{paste(m, " x\n")}, press(m, "enter")...)
	deliver(m, cmds...)

	if calls := agentCalls(t); len(calls) > 0 {
		t.Fatalf("editor keys reached the agent: %q", calls)
	}
	if c := composer(m); c != "" {
		t.Errorf("composer = %q, want it untouched", c)
	}
	if got.key != "agent:b1" || got.title != "alpha2x" || !strings.HasPrefix(got.auth, "Bearer ") {
		t.Fatalf("engine got %+v, want agent:b1 renamed to alpha2x with the token", got)
	}
	if side := sidebarText(m); !strings.Contains(side, "alpha2x") {
		t.Errorf("the list does not show the new name:\n%s", side)
	}
}

func TestPromptHistory(t *testing.T) {
	fakeHome(t)
	m := start(t, 120, 40, agent("b1", "alpha", "idle"))
	press(m, "enter")
	for _, p := range []string{"first", "second"} {
		typeText(m, p)
		press(m, "enter")
	}
	typeText(m, "draft")
	steps := []struct{ key, want string }{
		{"up", "second"}, {"up", "first"}, {"up", "first"}, {"down", "second"},
		{"down", "draft"}, // past the newest is the draft again
		{"up", "second"}, {"esc", "draft"},
		{"up", "second"}, {"ctrl+c", "draft"},
	}
	for i, s := range steps {
		msgs := run(press(m, s.key)...)
		if got := composer(m); got != s.want {
			t.Fatalf("step %d (%s): composer = %q, want %q", i, s.key, got, s.want)
		}
		if slices.ContainsFunc(msgs, isQuit) {
			t.Fatalf("step %d (%s) quit the app", i, s.key)
		}
	}
}
