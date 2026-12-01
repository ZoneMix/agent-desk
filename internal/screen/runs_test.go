package screen

import "testing"

func TestHTMLRuns(t *testing.T) {
	capture := `<div style="font-family: monospace; white-space: pre;">  6. <div style="display: inline;font-weight: bold;">Calories:</div> walk` + "\n" +
		`<div style="display: inline;color: rgb(153, 153, 153);">dim &amp; grey</div><div style="display: inline;color: url(evil);">x</div></div>`
	lines := HTMLRuns(capture, nil)
	if len(lines) != 2 {
		t.Fatalf("got %d lines, want 2: %+v", len(lines), lines)
	}
	first := lines[0]
	if len(first) != 3 || first[1].Text != "Calories:" || !first[1].Bold || first[2].Bold {
		t.Errorf("first line wrong: %+v", first)
	}
	second := lines[1]
	if second[0].Text != "dim & grey" || second[0].FG != "rgb(153, 153, 153)" {
		t.Errorf("colour run wrong: %+v", second[0])
	}
	if second[1].FG != "" {
		t.Errorf("a colour that isn't rgb() must be dropped, got %q", second[1].FG)
	}
}

func TestHTMLRunsMultiContainer(t *testing.T) {
	capture := `<div style="font-family: monospace; white-space: pre;">old line` + "\n" +
		`<div style="display: inline;font-weight: bold;">break</div></div>` +
		`<div style="font-family: monospace; white-space: pre;">` + "\n" +
		`<div style="display: inline;color: rgb(100, 100, 100);">live footer</div></div>`
	lines := HTMLRuns(capture, nil)
	if len(lines) != 3 {
		t.Fatalf("got %d lines, want 3: %+v", len(lines), lines)
	}
	last := lines[len(lines)-1]
	if len(last) != 1 || last[0].Text != "live footer" || last[0].FG != "rgb(100, 100, 100)" || last[0].Bold {
		t.Errorf("last line wrong: %+v", last)
	}
}
