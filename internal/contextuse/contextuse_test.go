package contextuse

import (
	"testing"
	"time"
)

// A report in the shape `claude -p /context` prints, with made-up entries.
const sample = `## Context Usage

**Model:** claude-example-1-0
**Tokens:** 18.3k / 700k (3%)

### Estimated usage by category

| Category | Tokens | Percentage |
|----------|--------|------------|
| System prompt | 4.1k | 0.6% |
| System tools | 1k | 0.1% |
| MCP tools | 722 | 0.1% |
| MCP server instructions | 1.1k | 0.2% |
| MCP tools (deferred) | 9.4k | 1.3% |
| System tools (deferred) | 14.6k | 2.1% |
| Memory files | 998 | 0.1% |
| Skills | 9.9k | 1.4% |
| Messages | 418 | 0.1% |
| Free space | 648.7k | 92.7% |
| Autocompact buffer | 33k | 4.7% |

### MCP Tools

| Tool | Server | Tokens |
|------|--------|--------|
| mcp__docs__search | docs | 164 |
| mcp__music__play | music | 1.4k |

### Memory Files

| Type | Path | Tokens |
|------|------|--------|
| User | /home/someone/.claude/CLAUDE.md | 998 |

### Skills

| Skill | Source | Tokens |
|-------|--------|--------|
| diagrams | user | ~120 |
| tiny | plugin | < 20 |
`

func TestParse(t *testing.T) {
	o, err := Parse(sample)
	if err != nil {
		t.Fatal(err)
	}
	if o.Model != "claude-example-1-0" || o.Window != 700000 || o.Buffer != 33000 {
		t.Fatalf("header: model %q window %d buffer %d", o.Model, o.Window, o.Buffer)
	}
	want := []Item{{"System prompt", 4100}, {"System tools", 1000}, {"MCP tools", 722}, {"MCP server instructions", 1100}, {"Memory files", 998}, {"Skills", 9900}}
	if len(o.Categories) != len(want) {
		t.Fatalf("categories: got %+v", o.Categories)
	}
	for i, w := range want {
		if o.Categories[i] != w {
			t.Errorf("category %d: got %+v, want %+v", i, o.Categories[i], w)
		}
	}
	if o.Fixed() != 17820 {
		t.Errorf("fixed: got %d, want 17820", o.Fixed())
	}
	if len(o.Deferred) != 2 || o.Deferred[0] != (Item{"MCP tools", 9400}) {
		t.Errorf("deferred: got %+v", o.Deferred)
	}
	if len(o.MCP) != 2 || o.MCP[1] != (Entry{"mcp__music__play", "music", 1400}) {
		t.Errorf("mcp: got %+v", o.MCP)
	}
	if len(o.Memory) != 1 || o.Memory[0].Source != "User" || o.Memory[0].Tokens != 998 {
		t.Errorf("memory: got %+v", o.Memory)
	}
	if len(o.Skills) != 2 || o.Skills[0] != (Entry{"diagrams", "user", 120}) || o.Skills[1].Tokens != 20 {
		t.Errorf("skills: got %+v", o.Skills)
	}
}

func TestParseRejectsOtherOutput(t *testing.T) {
	for _, s := range []string{"", "Unknown command: /context", "## Context Usage\n\nnothing here"} {
		if _, err := Parse(s); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
}

func TestFromJSONReportsErrors(t *testing.T) {
	if _, err := FromJSON([]byte(`{"is_error":true,"result":"not signed in"}`)); err == nil {
		t.Error("accepted an error result")
	}
	if _, err := FromJSON([]byte(`not json`)); err == nil {
		t.Error("accepted text that isn't JSON")
	}
}

func TestTokens(t *testing.T) {
	cases := map[string]int{"722": 722, "18.3k": 18300, "1m": 1000000, "648.7k": 648700, " 33k ": 33000, "~150": 150, "< 20": 20}
	for in, want := range cases {
		if got, err := Tokens(in); err != nil || got != want {
			t.Errorf("Tokens(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "Tokens", "1.2.3k", "12%"} {
		if _, err := Tokens(bad); err == nil {
			t.Errorf("Tokens(%q) should fail", bad)
		}
	}
}

func TestCacheMeasuresOncePerFolder(t *testing.T) {
	calls := 0
	c := NewCache()
	c.measure = func(dir, model string) (Overhead, error) {
		calls++
		return Overhead{Model: model, Window: 100}, nil
	}
	for i := 0; i < 3; i++ {
		if o, err := c.Get("/a", "m"); err != nil || o.Model != "m" {
			t.Fatalf("get: %+v %v", o, err)
		}
	}
	if _, err := c.Get("/b", "m"); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("measured %d times, want once per folder (2)", calls)
	}
}

// Readings past keepFor are measured again anyway; they are dropped, so a
// folder visited once does not stay in the cache.
func TestCacheForgetsOldReadings(t *testing.T) {
	c := NewCache()
	c.measure = func(dir, model string) (Overhead, error) { return Overhead{}, nil }
	c.entries["old\x00m"] = cached{at: time.Now().Add(-2 * keepFor)}
	if _, err := c.Get("/new", "m"); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.entries["old\x00m"]; ok || len(c.entries) != 1 {
		t.Errorf("entries after a new reading: %v", c.entries)
	}
}
