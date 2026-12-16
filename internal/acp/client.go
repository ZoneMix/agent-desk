package acp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const (
	readBufSize   = 64 * 1024
	stderrCap     = 8 * 1024
	eofGrace      = 500 * time.Millisecond
	termGrace     = 500 * time.Millisecond
	rpcMethodNotF = -32601
)

var ErrClosed = errors.New("acp client is closed")

// ClientHandlers receive server-initiated notifications, bidirectional RPC
// requests, and process exit events from a running ACP subprocess.
type ClientHandlers struct {
	OnNotify  func(method string, params json.RawMessage)
	OnRequest func(ctx context.Context, method string, params json.RawMessage) (any, *RPCError)
	OnExit    func(err error)
}

type rpcOutcome struct {
	raw json.RawMessage
	err error
}

// Client owns one ACP stdio child process and speaks line-delimited JSON-RPC 2.0.
type Client struct {
	cmd      *exec.Cmd
	stdin    io.WriteCloser
	stderr   *cappedBuffer
	handlers ClientHandlers
	ctx      context.Context
	cancel   context.CancelFunc

	writeMu sync.Mutex
	nextID  atomic.Int64

	mu      sync.Mutex
	pending map[int64]chan rpcOutcome
	closed  bool
	exitErr error

	done      chan struct{}
	exited    chan struct{}
	reqWG     sync.WaitGroup
	closeOnce sync.Once
}

// resolveCommand finds bin on PATH, falling back to standard user install dirs
// when the server was started from a GUI app with a minimal macOS PATH.
func resolveCommand(bin string) string {
	if strings.ContainsRune(bin, filepath.Separator) {
		return bin
	}
	if found, err := exec.LookPath(bin); err == nil && found != "" {
		return found
	}
	dirs := []string{"/opt/homebrew/bin", "/usr/local/bin"}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		dirs = append([]string{
			filepath.Join(home, ".local", "bin"),
			filepath.Join(home, ".grok", "bin"),
			filepath.Join(home, ".claude", "bin"),
		}, dirs...)
	}
	for _, dir := range dirs {
		cand := filepath.Join(dir, bin)
		if st, err := os.Stat(cand); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return cand
		}
	}
	return bin
}

// StartClient launches an ACP subprocess with REX_BLOCK stripped from its env.
func StartClient(dir string, argv []string, handlers ClientHandlers) (*Client, error) {
	if len(argv) == 0 || strings.TrimSpace(argv[0]) == "" {
		return nil, errors.New("acp command argv is empty")
	}
	cmd := exec.Command(resolveCommand(argv[0]), argv[1:]...)
	cmd.Dir = dir
	cmd.Env = envWithoutRexBlock(os.Environ())
	errBuf := &cappedBuffer{max: stderrCap}
	cmd.Stderr = errBuf

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("acp stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("acp stdout pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("start acp process %q: %w", argv[0], err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	c := &Client{
		cmd: cmd, stdin: stdin, stderr: errBuf, handlers: handlers,
		ctx: ctx, cancel: cancel, pending: map[int64]chan rpcOutcome{},
		done: make(chan struct{}), exited: make(chan struct{}),
	}
	go c.readLoop(stdout)
	return c, nil
}

// Call sends a JSON-RPC request and waits for its response, ctx cancellation,
// or subprocess exit.
func (c *Client) Call(ctx context.Context, method string, params, out any) error {
	id, ch, err := c.sendRequest(method, params)
	if err != nil {
		return err
	}
	return c.waitResponse(ctx, method, id, ch, out)
}

func (c *Client) sendRequest(method string, params any) (int64, chan rpcOutcome, error) {
	id := c.nextID.Add(1)
	ch := make(chan rpcOutcome, 1)
	c.mu.Lock()
	if c.closed {
		err := c.closedErrLocked()
		c.mu.Unlock()
		return 0, nil, err
	}
	c.pending[id] = ch
	c.mu.Unlock()

	if err := c.writeJSON(rpcRequest{JSONRPC: JSONRPCVersion, ID: id, Method: method, Params: params}); err != nil {
		c.deletePending(id)
		return 0, nil, err
	}
	return id, ch, nil
}

func (c *Client) waitResponse(ctx context.Context, method string, id int64, ch chan rpcOutcome, out any) error {
	select {
	case res := <-ch:
		if res.err != nil {
			return res.err
		}
		if out != nil && len(res.raw) > 0 {
			if err := json.Unmarshal(res.raw, out); err != nil {
				return fmt.Errorf("decode %s result: %w", method, err)
			}
		}
		return nil
	case <-ctx.Done():
		c.deletePending(id)
		return ctx.Err()
	case <-c.done:
		return c.closeErr()
	}
}

// Notify sends a JSON-RPC notification (no id field).
func (c *Client) Notify(method string, params any) error {
	return c.writeJSON(rpcNotification{JSONRPC: JSONRPCVersion, Method: method, Params: params})
}

// Close shuts down the subprocess cleanly (stdin EOF, then SIGTERM, then SIGKILL)
// and waits for all client goroutines to exit.
func (c *Client) Close() error {
	c.closeOnce.Do(func() {
		c.cancel()
		c.writeMu.Lock()
		_ = c.stdin.Close()
		c.writeMu.Unlock()

		if !waitChan(c.done, eofGrace) {
			if c.cmd.Process != nil {
				_ = c.cmd.Process.Signal(syscall.SIGTERM)
			}
			if !waitChan(c.done, termGrace) && c.cmd.Process != nil {
				_ = c.cmd.Process.Kill()
			}
		}
		<-c.exited
	})
	return nil
}

// Done is closed when the subprocess has exited.
func (c *Client) Done() <-chan struct{} { return c.done }

func (c *Client) writeJSON(v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.isClosed() {
		return c.closeErr()
	}
	if _, err := c.stdin.Write(data); err != nil {
		return fmt.Errorf("acp stdin write: %w", err)
	}
	return nil
}

func (c *Client) readLoop(r io.Reader) {
	defer close(c.exited)
	br := bufio.NewReaderSize(r, readBufSize)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			c.dispatchLine(line)
		}
		if err != nil {
			break
		}
	}
	waitErr := c.cmd.Wait()
	c.cancel()
	exitErr := c.finish(waitErr)
	c.reqWG.Wait()
	if c.handlers.OnExit != nil {
		c.handlers.OnExit(exitErr)
	}
}

func (c *Client) dispatchLine(raw []byte) {
	line := bytes.TrimSpace(raw)
	if len(line) == 0 || line[0] != '{' {
		return
	}
	var msg rpcMessage
	if json.Unmarshal(line, &msg) != nil {
		return
	}
	hasID := hasRPCID(msg.ID)
	switch {
	case msg.Method == "" && hasID:
		c.deliverResponse(msg)
	case msg.Method != "" && !hasID:
		if c.handlers.OnNotify != nil {
			c.handlers.OnNotify(msg.Method, msg.Params)
		}
	case msg.Method != "" && hasID:
		idCopy := append(json.RawMessage(nil), msg.ID...)
		paramsCopy := append(json.RawMessage(nil), msg.Params...)
		c.reqWG.Add(1)
		go func() {
			defer c.reqWG.Done()
			c.handleRequest(idCopy, msg.Method, paramsCopy)
		}()
	}
}

func (c *Client) deliverResponse(msg rpcMessage) {
	var id int64
	if json.Unmarshal(msg.ID, &id) != nil {
		return
	}
	c.mu.Lock()
	ch, ok := c.pending[id]
	if ok {
		delete(c.pending, id)
	}
	c.mu.Unlock()
	if !ok {
		return
	}
	out := rpcOutcome{raw: msg.Result}
	if msg.Error != nil {
		out.err = msg.Error
	}
	ch <- out
}

func (c *Client) handleRequest(id json.RawMessage, method string, params json.RawMessage) {
	var res any
	var rpcErr *RPCError
	if c.handlers.OnRequest == nil {
		rpcErr = &RPCError{Code: rpcMethodNotF, Message: "method not found: " + method}
	} else {
		res, rpcErr = c.handlers.OnRequest(c.ctx, method, params)
	}
	_ = c.writeJSON(rpcResponse{JSONRPC: JSONRPCVersion, ID: id, Result: res, Error: rpcErr})
}

func (c *Client) finish(waitErr error) error {
	var exitErr error
	if waitErr != nil {
		if tail := strings.TrimSpace(c.stderr.String()); tail != "" {
			exitErr = fmt.Errorf("acp process exited: %w (%s)", waitErr, tail)
		} else {
			exitErr = fmt.Errorf("acp process exited: %w", waitErr)
		}
	}
	c.mu.Lock()
	c.closed, c.exitErr = true, exitErr
	failErr := c.closedErrLocked()
	for id, ch := range c.pending {
		ch <- rpcOutcome{err: failErr}
		delete(c.pending, id)
	}
	close(c.done)
	c.mu.Unlock()
	return exitErr
}

func (c *Client) deletePending(id int64) { c.mu.Lock(); delete(c.pending, id); c.mu.Unlock() }
func (c *Client) isClosed() bool         { c.mu.Lock(); defer c.mu.Unlock(); return c.closed }
func (c *Client) closeErr() error        { c.mu.Lock(); defer c.mu.Unlock(); return c.closedErrLocked() }

func (c *Client) closedErrLocked() error {
	if c.exitErr != nil {
		return c.exitErr
	}
	return ErrClosed
}

func waitChan(ch <-chan struct{}, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ch:
		return true
	case <-timer.C:
		return false
	}
}

// envWithoutRexBlock strips REX_BLOCK= so ACP children never collide with
// parent Rex pane hooks.
func envWithoutRexBlock(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if !strings.HasPrefix(kv, "REX_BLOCK=") {
			out = append(out, kv)
		}
	}
	return out
}

type cappedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(p) >= b.max {
		b.buf.Reset()
		_, _ = b.buf.Write(p[len(p)-b.max:])
		return len(p), nil
	}
	if overflow := b.buf.Len() + len(p) - b.max; overflow > 0 {
		b.buf.Next(overflow)
	}
	_, _ = b.buf.Write(p)
	return len(p), nil
}

func (b *cappedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
