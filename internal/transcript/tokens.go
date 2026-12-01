package transcript

import (
	"bufio"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"strings"
	"sync"

	"agentdesk/internal/cache"
)

const maxLine = 64 << 20

// Tokens counts every token a Claude session has processed (input, output
// and cache reads and writes), the way Claude's apps size a conversation. It
// reads the whole file once, then only what was appended.
type Tokens struct {
	mu    sync.Mutex
	files *cache.Bounded[*tokenCount]
}

type tokenCount struct {
	offset int64
	total  int64
	seen   map[string]bool
}

type usageRecord struct {
	Type    string `json:"type"`
	Message *struct {
		ID    string `json:"id"`
		Usage *struct {
			Input         int64 `json:"input_tokens"`
			Output        int64 `json:"output_tokens"`
			CacheCreation int64 `json:"cache_creation_input_tokens"`
			CacheRead     int64 `json:"cache_read_input_tokens"`
		} `json:"usage"`
	} `json:"message"`
}

func NewTokens() *Tokens { return &Tokens{files: cache.New[*tokenCount](tokenFiles)} }

// Count returns the session's token total; a missing file counts as zero.
func (t *Tokens) Count(path string) (int64, error) {
	if path == "" {
		return 0, nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	c, _ := t.files.Get(path)
	if c == nil || info.Size() < c.offset {
		c = &tokenCount{seen: map[string]bool{}}
		t.files.Put(path, c)
	}
	if info.Size() == c.offset {
		return c.total, nil
	}
	return c.total, c.scan(path)
}

// scan adds complete lines after the offset. A message's usage repeats on
// each of its content records, so each message ID counts once.
func (c *tokenCount) scan(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Seek(c.offset, 0); err != nil {
		return err
	}
	r := bufio.NewReaderSize(f, 1<<20)
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return nil // a torn last line is read again next time
		}
		c.offset += int64(len(line))
		if len(line) > maxLine || !strings.Contains(line, `"usage"`) {
			continue
		}
		var rec usageRecord
		if json.Unmarshal([]byte(line), &rec) != nil || rec.Type != "assistant" || rec.Message == nil || rec.Message.Usage == nil {
			continue
		}
		if id := rec.Message.ID; id != "" {
			if c.seen[id] {
				continue
			}
			c.seen[id] = true
		}
		u := rec.Message.Usage
		c.total += u.Input + u.Output + u.CacheCreation + u.CacheRead
	}
}
