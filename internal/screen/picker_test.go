package screen

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// The fixtures are real Claude Code 2.1.332 screens, trimmed to the bottom,
// with the middle dots it prints between hints written as |.
func fixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestParseModelPicker(t *testing.T) {
	cases := []struct {
		file string
		want *ModelPicker
	}{
		{"picker-scrolled.txt", &ModelPicker{
			Rows:   []PickerRow{{2, "Opus 5.5", false}, {3, "Fable 5.2", false}, {4, "Sonnet 5.5", true}},
			Cursor: 2, Effort: "high", SessionOnly: true,
		}},
		{"picker-top.txt", &ModelPicker{
			Rows:   []PickerRow{{1, "Default (recommended)", false}, {2, "Opus 5.5", false}, {3, "Fable 5.2", false}},
			Cursor: 0, Effort: "high", SessionOnly: true,
		}},
		{"picker-bottom.txt", &ModelPicker{
			Rows:   []PickerRow{{4, "Sonnet 5.5", true}, {5, "Haiku 5.5", false}},
			Cursor: -1, OnMore: true, Expandable: true,
		}},
		{"picker-expanded.txt", &ModelPicker{
			Rows:   []PickerRow{{5, "Haiku 5.5", false}, {6, "Fable 5.1", false}},
			Cursor: -1, OnMore: true, MoreOpen: true,
		}},
		{"picker-cancelled.txt", nil},
		{"switch-confirm.txt", nil},
	}
	for _, c := range cases {
		if got := ParseModelPicker(fixture(t, c.file)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s:\n got %+v\nwant %+v", c.file, got, c.want)
		}
	}
}

// Text in the conversation that quotes the picker is not an open picker:
// only a title with its footer below it counts.
func TestParseModelPickerNeedsFooter(t *testing.T) {
	text := "  Select model\n  ❯ 1.  Default  x\n\n⏺ That was the model picker.\n❯ \n"
	if p := ParseModelPicker(text); p != nil {
		t.Fatalf("a quoted picker parsed as open: %+v", p)
	}
}

func TestSwitchConfirm(t *testing.T) {
	for file, want := range map[string]bool{
		"switch-confirm.txt": true, "picker-scrolled.txt": false, "picker-cancelled.txt": false,
	} {
		if got := SwitchConfirm(fixture(t, file)); got != want {
			t.Errorf("%s: %v, want %v", file, got, want)
		}
	}
}

func TestModelResults(t *testing.T) {
	got := ModelResults(fixture(t, "picker-cancelled.txt") + fixture(t, "picker-scrolled.txt"))
	want := []string{"Kept model as Sonnet 5.5", "Set model to Sonnet 5.5 for this session only with high effort"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
