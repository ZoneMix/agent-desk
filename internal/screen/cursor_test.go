package screen

import "testing"

func TestParseCursor(t *testing.T) {
	if c := ParseCursor("text\x1b[0m\x1b[5;12H"); c.Row != 4 || c.Col != 11 || !c.Visible {
		t.Errorf("got %+v", c)
	}
	if c := ParseCursor("\x1b[?25l\x1b[2;1H"); c.Visible {
		t.Errorf("hidden cursor read as visible: %+v", c)
	}
}
