package rexstream

import (
	"context"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	// writeTimeout bounds one terminal.write call.
	writeTimeout = 5 * time.Second
	// maxWrite keeps each write well under the control connection's 1 MiB.
	maxWrite = 32 << 10
)

// InputQueue types into one terminal in order. Rex runs terminal.write calls
// concurrently, so two in flight could swap; the queue keeps one in flight
// and gathers keys typed meanwhile into the next. The first key goes at once:
// there is no batching delay.
type InputQueue struct {
	c       *Client
	session string
	block   string
	onErr   func(error)

	mu      sync.Mutex
	pending []byte
	busy    bool
	idle    *sync.Cond
}

// NewInputQueue types into block. onErr (which may be nil) hears failures.
func NewInputQueue(c *Client, session, block string, onErr func(error)) *InputQueue {
	q := &InputQueue{c: c, session: session, block: block, onErr: onErr}
	q.idle = sync.NewCond(&q.mu)
	return q
}

// Send queues data to type and returns at once.
func (q *InputQueue) Send(data string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.pending = append(q.pending, data...)
	if !q.busy {
		q.busy = true
		go q.drain()
	}
}

// Wait blocks until everything queued so far has been written.
func (q *InputQueue) Wait() {
	q.mu.Lock()
	for q.busy {
		q.idle.Wait()
	}
	q.mu.Unlock()
}

func (q *InputQueue) drain() {
	for {
		data, more := q.take()
		if !more {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
		err := q.c.Write(ctx, q.session, q.block, data)
		cancel()
		if err != nil && q.onErr != nil {
			q.onErr(err)
		}
	}
}

// take removes up to maxWrite bytes, cut on a character boundary.
func (q *InputQueue) take() (string, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.pending) == 0 {
		q.busy = false
		q.idle.Broadcast()
		return "", false
	}
	n := len(q.pending)
	if n > maxWrite {
		n = maxWrite
		for n > 0 && !utf8.RuneStart(q.pending[n]) {
			n--
		}
	}
	data := string(q.pending[:n])
	q.pending = append(q.pending[:0], q.pending[n:]...)
	return data, true
}
