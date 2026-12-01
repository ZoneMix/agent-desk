package desktop

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Titles maps Claude Code session IDs to the titles Claude Desktop wrote for
// them (it names each session, e.g. "Fix the login redirect"). The records
// live in claude-code-sessions/*/*/local_*.json.
func Titles() map[string]string {
	h, _ := os.UserHomeDir()
	root := filepath.Join(h, "Library/Application Support/Claude/claude-code-sessions")
	out := map[string]string{}
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // a missing or unreadable folder only means fewer titles
		}
		if d.IsDir() || !strings.HasPrefix(d.Name(), "local_") || !strings.HasSuffix(d.Name(), ".json") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil // as above
		}
		var rec struct {
			Title                     string `json:"title"`
			CliSessionID              string `json:"cliSessionId"`
			LastAssistantCliSessionID string `json:"lastAssistantCliSessionId"`
		}
		if json.Unmarshal(data, &rec) != nil || strings.TrimSpace(rec.Title) == "" {
			return nil
		}
		for _, id := range []string{rec.CliSessionID, rec.LastAssistantCliSessionID} {
			if id != "" {
				out[id] = strings.TrimSpace(rec.Title)
			}
		}
		return nil
	})
	return out
}
