package projects

import (
	"os"
	"testing"
)

// A project ID that cannot name a file is refused before any path is built,
// so a hand-edited projects.json cannot write a brief outside BriefDir.
func TestSaveBriefRefusesBadID(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, id := range []string{"../x", "a/b", "", "..", "a b", "../../.ssh/config"} {
		if path, err := SaveBrief(id, "text"); err == nil {
			t.Errorf("SaveBrief(%q) wrote %s", id, path)
		}
	}
	if entries, err := os.ReadDir(BriefDir()); err == nil && len(entries) > 0 {
		t.Errorf("briefs were written: %v", entries)
	}
}
