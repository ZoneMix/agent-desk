package acp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"agentdesk/internal/store"
	"agentdesk/internal/transcript"
)

// HistoryFile persists an ACP session's accumulated messages across restarts.
type HistoryFile struct {
	SessionID string               `json:"sessionId"`
	Revision  int64                `json:"revision"`
	Messages  []transcript.Message `json:"messages"`
}

func safeHistoryName(key string) string {
	s := strings.TrimPrefix(strings.TrimSpace(key), "acp:")
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	clean := strings.TrimLeft(b.String(), ".")
	if clean == "" {
		return "session"
	}
	return clean
}

func (m *Manager) historyPath(key string) string {
	return filepath.Join(m.historyDir, safeHistoryName(key)+".json")
}

func loadHistory(path string) (HistoryFile, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return HistoryFile{}, false
	}
	var hf HistoryFile
	if json.Unmarshal(data, &hf) != nil {
		return HistoryFile{}, false
	}
	return hf, true
}

func saveHistory(path string, hf HistoryFile) error {
	return store.WriteJSON(path, hf)
}

func removeHistory(path string) {
	_ = os.Remove(path)
}
