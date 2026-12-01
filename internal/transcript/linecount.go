package transcript

import "strings"

// lcsCells caps the table for the exact count; larger edits fall back to
// counting every differing line, which only overstates.
const lcsCells = 1 << 20

// lineChanges counts the lines an edit adds and removes, ignoring lines it
// keeps, so a one-line change inside a large block counts as +1 -1.
func lineChanges(old, neu string) (added, removed int) {
	a, b := splitLines(old), splitLines(neu)
	for len(a) > 0 && len(b) > 0 && a[0] == b[0] {
		a, b = a[1:], b[1:]
	}
	for len(a) > 0 && len(b) > 0 && a[len(a)-1] == b[len(b)-1] {
		a, b = a[:len(a)-1], b[:len(b)-1]
	}
	kept := 0
	if len(a)*len(b) <= lcsCells {
		kept = commonLines(a, b)
	}
	return len(b) - kept, len(a) - kept
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

// commonLines is the length of the longest common subsequence of a and b.
func commonLines(a, b []string) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for i := range a {
		for j := range b {
			switch {
			case a[i] == b[j]:
				cur[j+1] = prev[j] + 1
			case prev[j+1] >= cur[j]:
				cur[j+1] = prev[j+1]
			default:
				cur[j+1] = cur[j]
			}
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}
