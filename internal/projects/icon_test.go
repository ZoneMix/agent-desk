package projects

import (
	"strings"
	"testing"
)

func TestCheckIcon(t *testing.T) {
	good := []string{"", "folder", "flag", "leaf", "A", "CN", "7", "é9", "日本", "🚀", "\u2764\ufe0f", "👍🏽", "👩\u200d💻", "🇳🇿", "1\ufe0f\u20e3"}
	bad := []string{"ABC", "a b", "<b>", "flag2", "Folder", "🚀x", "x🚀", "\u200d", "\ufe0f", "🚀🚀🚀🚀🚀🚀🚀🚀🚀", "12\u20e3", "1\ufe0f", strings.Repeat("é", 3), "\x00", "\xff"}
	for _, s := range good {
		if err := CheckIcon(s); err != nil {
			t.Errorf("%q refused: %v", s, err)
		}
	}
	for _, s := range bad {
		if err := CheckIcon(s); err == nil {
			t.Errorf("%q accepted", s)
		}
	}
}

// The icon saves with the rest of a patch, and a bad one changes nothing.
func TestPatchIcon(t *testing.T) {
	p := Project{ID: "a1b2c3d4", Name: "Demo"}
	next, changed := Patch{Icon: ptr("flag")}.Apply(p)
	if next.Icon != "flag" || strings.Join(changed, ",") != "icon" || p.Icon != "" {
		t.Fatalf("got %q, changed %v, input %q", next.Icon, changed, p.Icon)
	}
	if _, changed := (Patch{Icon: ptr("flag")}).Apply(next); len(changed) != 0 {
		t.Errorf("the same icon counts as a change: %v", changed)
	}
	if back, _ := (Patch{Icon: ptr("")}).Apply(next); back.Icon != "" {
		t.Errorf("clearing left %q", back.Icon)
	}
	if err := (Patch{Icon: ptr("<script>"), Name: ptr("Fine")}).Check(); err == nil {
		t.Error("a bad icon passed the check")
	}
}
