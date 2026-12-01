package usage

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func writeReport(t *testing.T, name, body string) string {
	t.Helper()
	path := filepath.Join(Dir(), name)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// Load takes the plan limits from the newest report; on a tie, the one with
// the higher figure. Reports older than three days are removed.
func TestLoad(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.MkdirAll(Dir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{"oauthAccount":{"planDisplayName":"Max"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	writeReport(t, "s1.json", `{"session_id":"s1","ts":"2026-01-01T10:00:00Z","rate_limits":{"five_hour":{"used_percentage":90}}}`)
	writeReport(t, "s2.json", `{"session_id":"s2","ts":"2026-01-02T10:00:00Z","context_window":{"used_percentage":42.7,"context_window_size":200000},"cost":{"total_cost_usd":1.5},"rate_limits":{"five_hour":{"used_percentage":20},"seven_day":{"used_percentage":30}}}`)
	writeReport(t, "s3.json", `{"session_id":"s3","ts":"2026-01-02T10:00:00Z","rate_limits":{"five_hour":{"used_percentage":25,"resets_at":1767400000},"seven_day":{"used_percentage":60},"seven_day_opus":{"used_percentage":5}}}`)
	stale := writeReport(t, "old.json", `{"session_id":"old","ts":"2026-01-03T10:00:00Z","rate_limits":{"five_hour":{"used_percentage":99}}}`)
	old := time.Now().Add(-4 * 24 * time.Hour)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}

	sessions, plan, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	wantPlan := Plan{Name: "Max", AsOf: "2026-01-02T10:00:00Z", Limits: []Limit{
		{Key: "five_hour", Label: "Session, 5 hours", Pct: 25, ResetsAt: 1767400000},
		{Key: "seven_day", Label: "Weekly, all models", Pct: 60},
		{Key: "seven_day_opus", Label: "Weekly, Opus", Pct: 5},
	}}
	if !reflect.DeepEqual(plan, wantPlan) {
		t.Errorf("plan:\n got %+v\nwant %+v", plan, wantPlan)
	}
	if got, want := sessions["s2"], (Session{ContextPct: 42, ContextSize: 200000, CostUSD: 1.5, At: "2026-01-02T10:00:00Z"}); got != want {
		t.Errorf("session s2: got %+v, want %+v", got, want)
	}
	if _, ok := sessions["old"]; ok || len(sessions) != 3 {
		t.Errorf("sessions: got %v, want s1, s2 and s3", sessions)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Error("the stale report was not removed")
	}
}

func TestLabelFor(t *testing.T) {
	cases := []struct{ key, want string }{
		{"five_hour", "Session, 5 hours"},
		{"seven_day", "Weekly, all models"},
		{"seven_day_sonnet", "Weekly, Sonnet"},
		{"seven_day_", "seven day"},
		{"extra_usage", "extra usage"},
	}
	for _, c := range cases {
		if got := labelFor(c.key); got != c.want {
			t.Errorf("%q: got %q, want %q", c.key, got, c.want)
		}
	}
}
