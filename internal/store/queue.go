package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// The message queue: what each chat has waiting for its agent. It is kept
// in queue.json (mode 600, written atomically). Before each write the file
// as it was is kept as queue.json.bak, and every text queued is appended to
// queue.log first, so a queued message can always be found again, even
// after a bug in the code that sends them.

// Item states.
const (
	ItemWaiting = "waiting"
	ItemSending = "sending" // marked before the send begins
	ItemSent    = "sent"    // typed in; kept until the agent picks it up
)

const (
	queueName      = "queue.json"
	queueLogName   = "queue.log"
	maxQueueLog    = 4 << 20 // bytes; past this the log moves to queue.log.1
	maxImportedIDs = 2000    // page item ids remembered, so an import is never taken twice
)

// QueueItem is one message waiting for its agent. Text is the message as it
// will be typed, image lines included.
type QueueItem struct {
	ID     string `json:"id"`
	Text   string `json:"text"`
	Added  string `json:"added"`
	State  string `json:"state"`
	Seen   int    `json:"seen,omitempty"`   // times the transcript had this text when the send began
	SentAt string `json:"sentAt,omitempty"` // when the send went through
	Error  string `json:"error,omitempty"`  // why the last send was refused
}

// Queues maps a chat key to its waiting messages, oldest first.
type Queues map[string][]QueueItem

// QueueState is everything queue.json holds.
type QueueState struct {
	Version  int               `json:"version"`
	Chats    Queues            `json:"chats"`
	Imported map[string]string `json:"imported,omitempty"` // "<chat key> <page item id>" -> when it was taken in
}

// QueueEvent is one line of queue.log.
type QueueEvent struct {
	At    string `json:"at"`
	Event string `json:"event"`
	Key   string `json:"key"`
	ID    string `json:"id,omitempty"`
	Text  string `json:"text,omitempty"`
	Note  string `json:"note,omitempty"`
}

// QueueStore reads and writes queue.json, its backup and its log.
type QueueStore struct {
	dir     string
	logCap  int64
	last    []byte // the file as last read or written: the next backup
	blocked error  // set when the file exists but could not be read: never write over it
}

// NewQueueStore keeps the queue in dir (StateDir() in the engine).
func NewQueueStore(dir string) *QueueStore {
	return &QueueStore{dir: dir, logCap: maxQueueLog}
}

func (s *QueueStore) path() string    { return filepath.Join(s.dir, queueName) }
func (s *QueueStore) backup() string  { return s.path() + ".bak" }
func (s *QueueStore) logPath() string { return filepath.Join(s.dir, queueLogName) }

func emptyQueueState() QueueState {
	return QueueState{Version: 1, Chats: Queues{}, Imported: map[string]string{}}
}

func parseQueue(data []byte) (QueueState, error) {
	st := emptyQueueState()
	if err := json.Unmarshal(data, &st); err != nil {
		return emptyQueueState(), err
	}
	if st.Chats == nil {
		st.Chats = Queues{}
	}
	if st.Imported == nil {
		st.Imported = map[string]string{}
	}
	return st, nil
}

// Load returns the saved queues. A file that is not valid JSON is moved
// aside (never written over) and the backup is used instead; the error
// then says what happened, alongside the state that could be recovered. A
// file that exists but cannot be read blocks every later save, so nothing
// is lost by writing an empty queue over it.
func (s *QueueStore) Load() (QueueState, error) {
	data, err := os.ReadFile(s.path())
	if errors.Is(err, fs.ErrNotExist) {
		return s.loadBackup(nil)
	}
	if err != nil {
		s.blocked = fmt.Errorf("reading %s: %w", s.path(), err)
		return emptyQueueState(), s.blocked
	}
	st, perr := parseQueue(data)
	if perr == nil {
		s.last = data
		return st, nil
	}
	aside := s.path() + ".corrupt-" + time.Now().Format("20060102-150405")
	if rerr := os.Rename(s.path(), aside); rerr != nil {
		s.blocked = fmt.Errorf("%s is not valid JSON (%v) and could not be moved aside: %w", s.path(), perr, rerr)
		return emptyQueueState(), s.blocked
	}
	return s.loadBackup(fmt.Errorf("%s was not valid JSON (%v); kept it as %s", s.path(), perr, aside))
}

// loadBackup reads queue.json.bak when queue.json is missing or damaged.
// problem is what went wrong with queue.json (nil when it was missing).
func (s *QueueStore) loadBackup(problem error) (QueueState, error) {
	data, err := os.ReadFile(s.backup())
	if errors.Is(err, fs.ErrNotExist) {
		return emptyQueueState(), problem
	}
	if err != nil {
		return emptyQueueState(), errors.Join(problem, fmt.Errorf("reading %s: %w", s.backup(), err))
	}
	st, perr := parseQueue(data)
	if perr != nil {
		return emptyQueueState(), errors.Join(problem, fmt.Errorf("%s is not valid JSON either: %w", s.backup(), perr))
	}
	s.last = data
	if problem == nil {
		return st, fmt.Errorf("%s was missing; restored the queue from %s", s.path(), s.backup())
	}
	return st, errors.Join(problem, fmt.Errorf("restored the queue from %s", s.backup()))
}

// Save writes st, keeping the file it replaces as queue.json.bak.
func (s *QueueStore) Save(st QueueState) error {
	if s.blocked != nil {
		return s.blocked
	}
	st.Version = 1
	st.Imported = trimImported(st.Imported)
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	if bytes.Equal(data, s.last) {
		return nil
	}
	if s.last != nil {
		if err := writeAtomic(s.backup(), s.last); err != nil {
			return fmt.Errorf("saving %s: %w", s.backup(), err)
		}
	}
	if err := writeAtomic(s.path(), data); err != nil {
		return fmt.Errorf("saving %s: %w", s.path(), err)
	}
	s.last = data
	return nil
}

// trimImported keeps the newest ids when there are too many to remember.
func trimImported(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	for len(out) > maxImportedIDs {
		oldest := ""
		for k, v := range out {
			if oldest == "" || v < out[oldest] || (v == out[oldest] && k < oldest) {
				oldest = k
			}
		}
		delete(out, oldest)
	}
	return out
}

// Log appends ev to queue.log (mode 600). When the log would pass its cap
// it moves to queue.log.1 (replacing the one before) and a new log starts.
func (s *QueueStore) Log(ev QueueEvent) error {
	if ev.At == "" {
		ev.At = time.Now().UTC().Format(time.RFC3339Nano)
	}
	line, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	line = append(line, '\n')
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	if st, err := os.Stat(s.logPath()); err == nil && st.Size()+int64(len(line)) > s.logCap {
		if err := os.Rename(s.logPath(), s.logPath()+".1"); err != nil {
			return fmt.Errorf("rotating %s: %w", s.logPath(), err)
		}
	}
	f, err := os.OpenFile(s.logPath(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(line); err != nil {
		_ = f.Close() // the write error is the one to report
		return err
	}
	return f.Close()
}

// writeAtomic writes data to path through a temp file (mode 600).
func writeAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%d.tmp", path, os.Getpid())
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp) // best effort; the rename error is what matters
		return err
	}
	return nil
}
