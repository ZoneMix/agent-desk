package screen

import "testing"

func TestParseSuggestion(t *testing.T) {
	const line = `<div style="font-family: monospace;">&#10095;&#160;`
	cases := []struct {
		name, capture, want string
	}{
		{"suggestion", line + `<div style="display: inline;opacity: 0.5;">give me the grok prompt when it&#39;s ready</div>` + "\n<div>───</div>", "give me the grok prompt when it's ready"},
		{"generic placeholder", line + `<div style="display: inline;opacity: 0.5;">Try &quot;edit &lt;filepath&gt; to…&quot;</div>` + "\n", ""},
		{"typed text", line + `<div style="display: inline;color: rgb(255, 255, 255);">run the tests</div>` + "\n", ""},
		{"typed after dim", line + `<div style="display: inline;opacity: 0.5;">show me the diff</div><div style="display: inline;">x</div>` + "\n", ""},
		{"no prompt", `<div>nothing here</div>`, ""},
	}
	for _, c := range cases {
		if got := ParseSuggestion(c.capture); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
