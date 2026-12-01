// Package contextuse breaks a Claude chat's context down by what fills it
// (system prompt, tools, MCP, memory files, skills, messages), the way
// Claude's own /context command does.
//
// The fixed part comes from running `claude -p /context` in the chat's
// folder with no session: that costs nothing and never touches the chat.
// Messages are whatever the chat's latest status line reports beyond it.
package contextuse

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Item is one line of the breakdown.
type Item struct {
	Name   string `json:"name"`
	Tokens int    `json:"tokens"`
}

// Entry is one MCP tool, memory file or skill and what it costs.
type Entry struct {
	Name   string `json:"name"`
	Source string `json:"source"`
	Tokens int    `json:"tokens"`
}

// Overhead is what a fresh session in a folder starts with.
type Overhead struct {
	Model      string  `json:"model"`
	Window     int     `json:"window"`
	Categories []Item  `json:"categories"` // loaded up front, so they use context
	Deferred   []Item  `json:"deferred"`   // loaded only when needed
	Buffer     int     `json:"buffer"`     // kept free for automatic compaction
	MCP        []Entry `json:"mcp"`
	Memory     []Entry `json:"memory"`
	Skills     []Entry `json:"skills"`
}

// Fixed adds up the categories loaded up front.
func (o Overhead) Fixed() int {
	n := 0
	for _, c := range o.Categories {
		n += c.Tokens
	}
	return n
}

// Rows the report gives that aren't fixed overhead.
const (
	rowMessages = "Messages"
	rowFree     = "Free space"
	rowBuffer   = "Autocompact buffer"
)

var (
	modelLine  = regexp.MustCompile(`^\*\*Model:\*\*\s*(\S+)`)
	tokensLine = regexp.MustCompile(`^\*\*Tokens:\*\*\s*\S+\s*/\s*(\S+)`)
	tokenCount = regexp.MustCompile(`^(?:~|<\s*)?([0-9]+(?:\.[0-9]+)?)\s*([kKmM]?)$`)
)

// Tokens reads a count like "722", "18.3k" or "1m". Skills show estimates
// ("~150") and bounds ("< 20"), read as the number.
func Tokens(s string) (int, error) {
	m := tokenCount.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0, fmt.Errorf("not a token count: %q", s)
	}
	v, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0, err
	}
	switch strings.ToLower(m[2]) {
	case "k":
		v *= 1e3
	case "m":
		v *= 1e6
	}
	return int(v + 0.5), nil
}

// cells splits a markdown table row, or returns nil for anything else.
func cells(line string) []string {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "|") || !strings.HasSuffix(line, "|") {
		return nil
	}
	parts := strings.Split(strings.Trim(line, "|"), "|")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

// Parse reads the markdown /context prints in print mode.
func Parse(md string) (Overhead, error) {
	var o Overhead
	section := ""
	sc := bufio.NewScanner(strings.NewReader(md))
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if m := modelLine.FindStringSubmatch(line); m != nil {
			o.Model = m[1]
			continue
		}
		if m := tokensLine.FindStringSubmatch(line); m != nil {
			if n, err := Tokens(m[1]); err == nil {
				o.Window = n
			}
			continue
		}
		if strings.HasPrefix(line, "#") {
			section = strings.ToLower(strings.TrimSpace(strings.TrimLeft(line, "#")))
			continue
		}
		c := cells(line)
		if len(c) < 3 || strings.HasPrefix(c[0], "-") {
			continue // not a row, or the header's separator
		}
		n, err := Tokens(c[len(c)-1])
		if section == "estimated usage by category" {
			n, err = Tokens(c[1])
		}
		if err != nil {
			continue // the header row
		}
		o = addRow(o, section, c, n)
	}
	if err := sc.Err(); err != nil {
		return Overhead{}, err
	}
	if o.Window == 0 || len(o.Categories) == 0 {
		return Overhead{}, errors.New("the context report had no categories")
	}
	return o, nil
}

func addRow(o Overhead, section string, c []string, n int) Overhead {
	switch section {
	case "estimated usage by category":
		switch {
		case c[0] == rowBuffer:
			o.Buffer = n
		case c[0] == rowMessages || c[0] == rowFree:
			// these depend on the chat, not the folder
		case strings.Contains(c[0], "(deferred)"):
			o.Deferred = append(o.Deferred, Item{Name: strings.TrimSpace(strings.Replace(c[0], "(deferred)", "", 1)), Tokens: n})
		default:
			o.Categories = append(o.Categories, Item{Name: c[0], Tokens: n})
		}
	case "mcp tools":
		o.MCP = append(o.MCP, Entry{Name: c[0], Source: c[1], Tokens: n})
	case "memory files":
		o.Memory = append(o.Memory, Entry{Name: c[1], Source: c[0], Tokens: n})
	case "skills":
		o.Skills = append(o.Skills, Entry{Name: c[0], Source: c[1], Tokens: n})
	}
	return o
}

// printResult is the JSON `claude -p --output-format json` prints.
type printResult struct {
	IsError bool   `json:"is_error"`
	Result  string `json:"result"`
}

// FromJSON reads the report out of print mode's JSON.
func FromJSON(raw []byte) (Overhead, error) {
	var r printResult
	if err := json.Unmarshal(raw, &r); err != nil {
		return Overhead{}, fmt.Errorf("unreadable context report: %w", err)
	}
	if r.IsError {
		return Overhead{}, fmt.Errorf("claude could not report its context: %s", strings.TrimSpace(r.Result))
	}
	return Parse(r.Result)
}
