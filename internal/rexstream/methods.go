package rexstream

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// maxPart is the most a format or blob_read reply may carry (Rex lowers
// larger values to this).
const maxPart = 983040

// Terminal block methods and the data source they stream.
const (
	terminalCreator  = "com.superlogical.terminal"
	terminalDataRef  = "terminal"
	TerminalProtocol = "rex.data.terminal.v1"
	shellFlavor      = terminalCreator + ".shell"

	OwnTake    = "take"    // become the owner now
	OwnRequest = "request" // own it only if nobody does, else wait in line
)

// Size is a terminal's size and who decides it.
type Size struct {
	Columns int    `json:"columns"`
	Rows    int    `json:"rows"`
	CellW   int    `json:"cell_width_px"`
	CellH   int    `json:"cell_height_px"`
	Owner   string `json:"owner"`
	Desired []struct {
		ClientID string `json:"client_id"`
		Columns  int    `json:"columns"`
		Rows     int    `json:"rows"`
	} `json:"desired"`
}

// BlockOwner is one block's owner after an own or disown call.
type BlockOwner struct {
	BlockID string `json:"block_id"`
	Owner   string `json:"owner"`
}

// Attach attaches this connection to a session, which data connections and
// ownership need. It returns the session's view revision.
func (c *Client) Attach(ctx context.Context, sessionID string) (int64, error) {
	var r struct {
		View struct {
			Revision int64 `json:"revision"`
		} `json:"view"`
	}
	err := c.Call(ctx, "session.attach", map[string]string{"session_id": sessionID}, &r)
	return r.View.Revision, err
}

// Detach ends this connection's attachment to a session.
func (c *Client) Detach(ctx context.Context, sessionID string) error {
	return c.Call(ctx, "session.detach", map[string]string{"session_id": sessionID}, nil)
}

// Ticket asks for a one-time ticket to stream a terminal block's output.
func (c *Client) Ticket(ctx context.Context, sessionID, blockID string) (string, error) {
	var r struct {
		Ticket string `json:"ticket"`
	}
	err := c.Call(ctx, "data.connect", map[string]string{
		"session_id": sessionID, "block_id": blockID,
		"data_ref_id": terminalDataRef, "subprotocol": TerminalProtocol,
	}, &r)
	return r.Ticket, err
}

func (c *Client) blockCall(ctx context.Context, method, sessionID, blockID string, args, out any) error {
	payload := map[string]any{"session_id": sessionID, "block_id": blockID}
	if args != nil {
		payload["args"] = args
	}
	return c.Call(ctx, terminalCreator+"."+method, payload, out)
}

// Write types data into a terminal. Writes are not ordered by the server:
// use an InputQueue to keep keystrokes in order.
func (c *Client) Write(ctx context.Context, sessionID, blockID, data string) error {
	return c.blockCall(ctx, "write", sessionID, blockID, map[string]string{"data": data}, nil)
}

// Resize requests a terminal size. It applies at once only if this client
// owns the block or nobody does.
func (c *Client) Resize(ctx context.Context, sessionID, blockID string, cols, rows int) error {
	return c.blockCall(ctx, "resize", sessionID, blockID, map[string]int{"columns": cols, "rows": rows}, nil)
}

// TermSize reads a terminal's size, its owner, and each client's request.
func (c *Client) TermSize(ctx context.Context, sessionID, blockID string) (Size, error) {
	var s Size
	err := c.blockCall(ctx, "size", sessionID, blockID, map[string]any{}, &s)
	return s, err
}

// Format reads the screen as text or VT, like the polling path does.
func (c *Client) Format(ctx context.Context, sessionID, blockID string, args map[string]any) (string, error) {
	var r struct {
		Content string `json:"content"`
	}
	err := c.blockCall(ctx, "format", sessionID, blockID, args, &r)
	return r.Content, err
}

// FormatAll is Format for output of any size: a long scrollback is past the
// 1 MiB message limit, so it reads the result in parts with blob_read.
// It fails rather than read more than maxBytes.
func (c *Client) FormatAll(ctx context.Context, sessionID, blockID string, args map[string]any, maxBytes int) (string, error) {
	paged := map[string]any{"max_bytes": maxPart}
	for k, v := range args {
		paged[k] = v
	}
	var first struct {
		Content string `json:"content"`
		ID      *int64 `json:"id"`
		Total   int    `json:"total"`
	}
	if err := c.blockCall(ctx, "format", sessionID, blockID, paged, &first); err != nil {
		return "", err
	}
	if first.ID == nil {
		return first.Content, nil
	}
	if first.Total > maxBytes {
		return "", fmt.Errorf("terminal output is %d bytes, over the %d byte limit", first.Total, maxBytes)
	}
	var out strings.Builder
	out.Grow(first.Total)
	out.WriteString(first.Content)
	for out.Len() < first.Total {
		var part struct {
			Data string `json:"data"`
			EOF  bool   `json:"eof"`
		}
		args := map[string]any{"id": *first.ID, "offset": out.Len(), "max_bytes": maxPart}
		if err := c.blockCall(ctx, "blob_read", sessionID, blockID, args, &part); err != nil {
			return "", err
		}
		out.WriteString(part.Data)
		if part.EOF || part.Data == "" {
			break
		}
	}
	return out.String(), nil
}

// Own claims the named blocks. blockIDs must not be empty: an empty list
// would claim every block in the session.
func (c *Client) Own(ctx context.Context, sessionID string, blockIDs []string, mode string) ([]BlockOwner, error) {
	if len(blockIDs) == 0 {
		return nil, errNoBlocks
	}
	var r struct {
		Blocks []BlockOwner `json:"blocks"`
	}
	err := c.Call(ctx, "session.own_block", map[string]any{"session_id": sessionID, "block_ids": blockIDs, "mode": mode}, &r)
	return r.Blocks, err
}

// Disown gives up the named blocks (never an empty list, which means all).
func (c *Client) Disown(ctx context.Context, sessionID string, blockIDs []string) ([]BlockOwner, error) {
	if len(blockIDs) == 0 {
		return nil, errNoBlocks
	}
	var r struct {
		Blocks []BlockOwner `json:"blocks"`
	}
	err := c.Call(ctx, "session.disown_block", map[string]any{"session_id": sessionID, "block_ids": blockIDs}, &r)
	return r.Blocks, err
}

// NewSession creates a session with one terminal and returns its session and
// block IDs. options follow the shell flavor's schema (cwd, command, shell,
// size). Rex.app is not asked to show the session.
func (c *Client) NewSession(ctx context.Context, label string, options map[string]any) (string, string, error) {
	block := map[string]any{"flavor": shellFlavor}
	if len(options) > 0 {
		block["options"] = options
	}
	var r struct {
		SessionID      string `json:"session_id"`
		InitialWindows []struct {
			BlockIDs []string `json:"block_ids"`
		} `json:"initial_windows"`
	}
	payload := map[string]any{"label": label, "initial_windows": []any{map[string]any{"layout": map[string]any{"block": block}}}}
	if err := c.Call(ctx, "session.create", payload, &r); err != nil {
		return "", "", err
	}
	if len(r.InitialWindows) == 0 || len(r.InitialWindows[0].BlockIDs) == 0 {
		return r.SessionID, "", errors.New("session.create returned no block")
	}
	return r.SessionID, r.InitialWindows[0].BlockIDs[0], nil
}

// NewDetachedBlock starts a terminal that no Rex window shows. Created on an
// attached connection, it is this client's from the start, so its size is
// ours; session.move_block can still put it in a window later.
func (c *Client) NewDetachedBlock(ctx context.Context, sessionID, label string, options map[string]any) (string, error) {
	payload := map[string]any{"session_id": sessionID, "flavor": shellFlavor}
	if label != "" {
		payload["label"] = label
	}
	if len(options) > 0 {
		payload["options"] = options
	}
	var r struct {
		BlockID string `json:"block_id"`
	}
	err := c.Call(ctx, "session.new_block", payload, &r)
	return r.BlockID, err
}

// DestroySession ends a session and every program in it.
func (c *Client) DestroySession(ctx context.Context, sessionID string) error {
	return c.Call(ctx, "session.destroy", map[string]string{"session_id": sessionID}, nil)
}
