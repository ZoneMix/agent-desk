package naming

import (
	"testing"

	"agentdesk/internal/transcript"
)

func TestPick(t *testing.T) {
	const prompt = "Fix the login redirect. Then run the tests."
	cases := []struct {
		name               string
		meta               transcript.Meta
		desktop, first, fb string
		want               string
	}{
		{"custom title wins", transcript.Meta{CustomTitle: "Login fix", AgentName: "worker"}, "Desktop title", prompt, "project", "Login fix"},
		{"then the agent name", transcript.Meta{AgentName: "worker"}, "Desktop title", prompt, "project", "worker"},
		{"then Claude Desktop's title", transcript.Meta{}, "Desktop title", prompt, "project", "Desktop title"},
		{"then the first prompt, shortened", transcript.Meta{}, "", prompt, "project", "Fix the login redirect"},
		{"then the folder", transcript.Meta{}, "", "", "project", "project"},
	}
	for _, c := range cases {
		if got := Pick(c.meta, c.desktop, c.first, c.fb); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
