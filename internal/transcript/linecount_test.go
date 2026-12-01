package transcript

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestLineChanges(t *testing.T) {
	cases := []struct {
		name, old, neu string
		add, del       int
	}{
		{"new file", "", "a\nb\nc\n", 3, 0},
		{"deleted text", "a\nb\n", "", 0, 2},
		{"one line inside a block", "a\nb\nc\nd\ne", "a\nb\nX\nd\ne", 1, 1},
		{"insert in the middle", "a\nb\nc", "a\nb\nnew\nc", 1, 0},
		{"interleaved", "a\nx\nb\ny\nc", "a\nb\nc", 0, 2},
		{"identical", "same\n", "same\n", 0, 0},
	}
	for _, c := range cases {
		add, del := lineChanges(c.old, c.neu)
		if add != c.add || del != c.del {
			t.Errorf("%s: got +%d -%d, want +%d -%d", c.name, add, del, c.add, c.del)
		}
	}
}

// The counts must cover the whole edit, even where the diff shown is clipped.
func TestToolCountsUnclippedLines(t *testing.T) {
	content := strings.Repeat("line\n", diffMaxLines*3)
	raw, err := json.Marshal(map[string]string{"file_path": "/x/big.txt", "content": content})
	if err != nil {
		t.Fatal(err)
	}
	tool := toolOf("Write", raw)
	if tool.Added != diffMaxLines*3 || tool.Removed != 0 {
		t.Fatalf("Write counted +%d -%d, want +%d -0", tool.Added, tool.Removed, diffMaxLines*3)
	}
	if len(tool.Diff) > diffMaxLines+1 {
		t.Fatalf("diff shown has %d lines, want it clipped", len(tool.Diff))
	}
}
