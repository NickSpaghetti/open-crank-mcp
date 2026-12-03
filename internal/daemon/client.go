package daemon

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"time"

	"github.com/NickSpaghetti/open-crank-mcp/internal/block"
)

// Client is an NDJSON IPC client connected to a running open-crank daemon.
type Client struct {
	conn net.Conn

	writeMu sync.Mutex
	mu      sync.Mutex
	nextID  uint64
	pending map[string]chan WireMessage
	events  chan block.Event
	closed  bool
	readErr error
}

// Dial connects to a running daemon at socketPath (or DefaultSocketPath if empty).
func Dial(socketPath string) (*Client, error) {
	if socketPath == "" {
		var err error
		socketPath, err = DefaultSocketPath()
		if err != nil {
			return nil, err
		}
	}
	conn, err := net.DialTimeout("unix", socketPath, 2*time.Second)
	if err != nil {
		return nil, err
	}
	c := &Client{
		conn:    conn,
		pending: make(map[string]chan WireMessage),
		events:  make(chan block.Event, 256),
	}
	go c.readLoop()
	return c, nil
}

// EnsureRunning connects to the daemon at socketPath, auto-starting this binary
// with `-daemon -daemon-idle 10s` if no daemon is listening yet.
func EnsureRunning(socketPath string) (*Client, error) {
	if socketPath == "" {
		var err error
		socketPath, err = DefaultSocketPath()
		if err != nil {
			return nil, err
		}
	}
	if c, err := Dial(socketPath); err == nil {
		return c, nil
	}

	exe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("locating executable to auto-start daemon: %w", err)
	}
	cmd := exec.Command(exe, "-daemon", "-daemon-idle", "10s")
	cmd.Env = append(os.Environ(), EnvVarSocket+"="+socketPath)
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("auto-starting daemon: %w", err)
	}
	_ = cmd.Process.Release()

	deadline := time.Now().Add(3 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		c, err := Dial(socketPath)
		if err == nil {
			return c, nil
		}
		lastErr = err
		time.Sleep(50 * time.Millisecond)
	}
	return nil, fmt.Errorf("daemon failed to start on %s: %w", socketPath, lastErr)
}

func (c *Client) readLoop() {
	scanner := bufio.NewScanner(c.conn)
	scanner.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)

	for scanner.Scan() {
		var msg WireMessage
		if err := json.Unmarshal(scanner.Bytes(), &msg); err != nil {
			continue
		}
		if msg.Event != nil {
			select {
			case c.events <- *msg.Event:
			default:
			}
			continue
		}
		if msg.ID != "" {
			c.mu.Lock()
			ch, ok := c.pending[msg.ID]
			if ok {
				delete(c.pending, msg.ID)
			}
			c.mu.Unlock()
			if ok {
				ch <- msg
			}
		}
	}

	err := scanner.Err()
	if err == nil {
		err = errors.New("daemon connection closed")
	}

	c.mu.Lock()
	c.closed = true
	c.readErr = err
	for id, ch := range c.pending {
		ch <- WireMessage{Error: &RPCError{Code: "disconnected", Message: err.Error()}}
		delete(c.pending, id)
	}
	c.mu.Unlock()
	close(c.events)
}

// Call invokes method with params and unmarshals the JSON result into out (if non-nil).
func (c *Client) Call(ctx context.Context, method string, params any, out any) error {
	raw, err := c.CallRaw(ctx, method, params)
	if err != nil {
		return err
	}
	if out != nil && len(raw) > 0 {
		return json.Unmarshal(raw, out)
	}
	return nil
}

// CallRaw invokes method with params and returns the raw JSON result.
func (c *Client) CallRaw(ctx context.Context, method string, params any) (json.RawMessage, error) {
	var rawParams json.RawMessage
	if params != nil {
		switch v := params.(type) {
		case json.RawMessage:
			rawParams = v
		default:
			b, err := json.Marshal(v)
			if err != nil {
				return nil, fmt.Errorf("marshaling params: %w", err)
			}
			rawParams = b
		}
	}

	c.mu.Lock()
	if c.closed {
		err := c.readErr
		c.mu.Unlock()
		return nil, err
	}
	c.nextID++
	id := strconv.FormatUint(c.nextID, 10)
	ch := make(chan WireMessage, 1)
	c.pending[id] = ch
	c.mu.Unlock()

	line, err := json.Marshal(Request{ID: id, Method: method, Params: rawParams})
	if err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, err
	}
	line = append(line, '\n')

	c.writeMu.Lock()
	_, writeErr := c.conn.Write(line)
	c.writeMu.Unlock()
	if writeErr != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, writeErr
	}

	select {
	case msg := <-ch:
		if msg.Error != nil {
			return nil, msg.Error
		}
		return msg.Result, nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, ctx.Err()
	}
}

// Subscribe calls events.subscribe and returns the initial snapshot plus the
// live event channel.
func (c *Client) Subscribe(ctx context.Context, blockID string) (SubscribeResult, <-chan block.Event, error) {
	var res SubscribeResult
	var params any
	if blockID != "" {
		params = map[string]string{"block_id": blockID}
	}
	if err := c.Call(ctx, "events.subscribe", params, &res); err != nil {
		return SubscribeResult{}, nil, err
	}
	return res, c.events, nil
}

// Events returns the channel of pushed events received on this connection.
func (c *Client) Events() <-chan block.Event {
	return c.events
}

// Close closes the underlying socket connection.
func (c *Client) Close() error {
	return c.conn.Close()
}
