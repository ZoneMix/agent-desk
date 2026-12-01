package screen

import (
	"regexp"
	"strconv"
	"strings"
)

var cup = regexp.MustCompile(`\x1b\[(\d+);(\d+)H`)

// Cursor is where the terminal's cursor is (0-based, counting the same
// lines as the HTML capture) and whether the program shows it.
type Cursor struct {
	Row     int  `json:"row"`
	Col     int  `json:"col"`
	Visible bool `json:"visible"`
}

// ParseCursor reads the cursor from a vt capture made with extra_cursor and
// extra_modes: the last cursor move is its position, and ?25l hides it.
func ParseCursor(vt string) Cursor {
	all := cup.FindAllStringSubmatch(vt, -1)
	if len(all) == 0 {
		return Cursor{}
	}
	last := all[len(all)-1]
	row, _ := strconv.Atoi(last[1]) // the regexp matched digits
	col, _ := strconv.Atoi(last[2])
	return Cursor{Row: row - 1, Col: col - 1, Visible: !strings.Contains(vt, "\x1b[?25l")}
}
