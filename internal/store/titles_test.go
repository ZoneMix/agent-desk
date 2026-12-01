package store

import (
	"strings"
	"testing"
)

func TestCleanTitle(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"spaces collapse", "  Fix\tthe\n parser  ", "Fix the parser"},
		{"control characters dropped", "red\x1b[0m\x00name", "red [0m name"},
		{"blank means automatic", " \n\t ", ""},
		{"capped at 80 and still trimmed", strings.Repeat("a", MaxTitle-1) + " tail", strings.Repeat("a", MaxTitle-1)},
	}
	for _, c := range cases {
		if got := CleanTitle(c.in); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// Saved names and archive marks survive a reload; a missing file is empty.
func TestSaveLoad(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	titles, err := LoadTitles()
	if err != nil || len(titles) != 0 {
		t.Fatalf("no file yet: got %v, %v", titles, err)
	}
	if err := titles.With("agent:s1", "Parser").Save(); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadTitles(); err != nil || got["agent:s1"] != "Parser" || len(titles) != 0 {
		t.Errorf("titles: got %v, %v; the original must stay unchanged, got %v", got, err, titles)
	}
	if err := (Archive{}).Toggled("desktop:d1").Save(); err != nil {
		t.Fatal(err)
	}
	archive, err := LoadArchive()
	if err != nil || archive["desktop:d1"] == "" {
		t.Fatalf("archive: got %v, %v", archive, err)
	}
	if _, still := archive.Toggled("desktop:d1")["desktop:d1"]; still {
		t.Error("toggling an archived chat did not restore it")
	}
}
