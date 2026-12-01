// Package usage reads what Claude Code's status line reports through
// agentdesk-statusline: each session's context fill and cost, and the plan's
// usage limits. Files live in ~/.local/state/agentdesk/status/<session>.json.
package usage

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"agentdesk/internal/store"
)

const staleAfter = 3 * 24 * time.Hour

// Session is one Claude session's latest status line report.
type Session struct {
	ContextPct  int     `json:"contextPct"`
	ContextSize int     `json:"contextSize"`
	ContextUsed int     `json:"contextUsed"` // tokens in the context at the last turn
	CostUSD     float64 `json:"costUsd"`
	At          string  `json:"at"`
}

// Limit is one plan usage limit, such as the weekly one.
type Limit struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Pct      int    `json:"pct"`
	ResetsAt int64  `json:"resetsAt"`
}

type Plan struct {
	Name   string  `json:"name"`
	Limits []Limit `json:"limits"`
	AsOf   string  `json:"asOf"`
}

type report struct {
	SessionID     string `json:"session_id"`
	ContextWindow struct {
		UsedPercentage    *float64 `json:"used_percentage"`
		ContextWindowSize int      `json:"context_window_size"`
		CurrentUsage      *struct {
			InputTokens   int `json:"input_tokens"`
			CacheCreation int `json:"cache_creation_input_tokens"`
			CacheRead     int `json:"cache_read_input_tokens"`
		} `json:"current_usage"`
	} `json:"context_window"`
	Cost struct {
		TotalCostUSD float64 `json:"total_cost_usd"`
	} `json:"cost"`
	RateLimits map[string]struct {
		UsedPercentage float64 `json:"used_percentage"`
		ResetsAt       int64   `json:"resets_at"`
	} `json:"rate_limits"`
	TS string `json:"ts"`
}

var labels = map[string]string{"five_hour": "Session, 5 hours", "seven_day": "Weekly, all models"}

func labelFor(key string) string {
	if l, ok := labels[key]; ok {
		return l
	}
	if m, ok := strings.CutPrefix(key, "seven_day_"); ok && m != "" {
		return "Weekly, " + strings.ToUpper(m[:1]) + m[1:]
	}
	return strings.TrimSpace(strings.ReplaceAll(key, "_", " "))
}

func Dir() string { return filepath.Join(store.StateDir(), "status") }

// Load reads every session's report, removes stale ones, and takes the plan
// limits from the newest report that has them (on a tie, the higher figure).
func Load() (map[string]Session, Plan, error) {
	out := map[string]Session{}
	entries, err := os.ReadDir(Dir())
	if errors.Is(err, fs.ErrNotExist) {
		return out, Plan{}, nil
	}
	if err != nil {
		return out, Plan{}, err
	}
	var best report
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		path := filepath.Join(Dir(), e.Name())
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > staleAfter {
			_ = os.Remove(path) // an old report only takes space; failing to remove it is harmless
			continue
		}
		r, ok := read(path)
		if !ok {
			continue
		}
		s := Session{ContextSize: r.ContextWindow.ContextWindowSize, CostUSD: r.Cost.TotalCostUSD, At: r.TS}
		if r.ContextWindow.UsedPercentage != nil {
			s.ContextPct = int(*r.ContextWindow.UsedPercentage)
		}
		if u := r.ContextWindow.CurrentUsage; u != nil {
			s.ContextUsed = u.InputTokens + u.CacheCreation + u.CacheRead
		}
		out[r.SessionID] = s
		if len(r.RateLimits) > 0 && newer(r, best) {
			best = r
		}
	}
	return out, planFrom(best), nil
}

func read(path string) (report, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return report{}, false
	}
	var r report
	if json.Unmarshal(data, &r) != nil || r.SessionID == "" {
		return report{}, false
	}
	return r, true
}

func newer(a, b report) bool {
	if a.TS != b.TS {
		return a.TS > b.TS
	}
	return peak(a) > peak(b)
}

func peak(r report) float64 {
	m := 0.0
	for _, l := range r.RateLimits {
		m = max(m, l.UsedPercentage)
	}
	return m
}

func planFrom(r report) Plan {
	if len(r.RateLimits) == 0 {
		return Plan{}
	}
	p := Plan{Name: planName(), AsOf: r.TS}
	for key, l := range r.RateLimits {
		p.Limits = append(p.Limits, Limit{Key: key, Label: labelFor(key), Pct: int(l.UsedPercentage), ResetsAt: l.ResetsAt})
	}
	sort.Slice(p.Limits, func(i, j int) bool { return p.Limits[i].Key < p.Limits[j].Key })
	return p
}
