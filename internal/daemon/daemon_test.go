package daemon

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/NickSpaghetti/open-crank-mcp/internal/block"
)

// shortSocketPath keeps Unix socket paths well below macOS's 104-byte sun_path limit.
func shortSocketPath(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "ocm-")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return filepath.Join(dir, "s.sock")
}

func TestDaemonServerAndClientRoundTrip(t *testing.T) {
	sock := shortSocketPath(t)
	mgr := block.NewManager(block.ManagerOptions{})

	srv, err := NewServer(ServerOptions{
		Manager:    mgr,
		Version:    "test-1.0",
		SocketPath: sock,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- srv.Serve(ctx) }()

	// Wait for socket to accept connections.
	var client *Client
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		c, dialErr := Dial(sock)
		if dialErr == nil {
			client = c
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if client == nil {
		cancel()
		t.Fatal("timed out connecting to daemon")
	}
	defer client.Close()

	// 1. server.version
	var ver map[string]any
	if err := client.Call(ctx, "server.version", nil, &ver); err != nil {
		t.Fatalf("server.version: %v", err)
	}
	if ver["version"] != "test-1.0" {
		t.Errorf("version = %v, want test-1.0", ver["version"])
	}

	// 2. help.all
	var help block.HelpDoc
	if err := client.Call(ctx, "help.all", nil, &help); err != nil {
		t.Fatalf("help.all: %v", err)
	}
	if len(help.BlockTypes) != 1 || help.BlockTypes[0].Creator != block.CreatorSimulator {
		t.Fatalf("unexpected help.all BlockTypes: %+v", help.BlockTypes)
	}

	// 3. Error mapping: unknown method -> method_not_found
	if err := client.Call(ctx, "does.not.exist", nil, nil); err == nil {
		t.Fatal("expected error for unknown method")
	} else if rpcErr, ok := err.(*RPCError); !ok || rpcErr.Code != "method_not_found" {
		t.Errorf("err = %v, want method_not_found", err)
	}

	// 4. events.subscribe + live event push
	subRes, events, err := client.Subscribe(ctx, "")
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	if len(subRes.Blocks) != 0 {
		t.Errorf("initial blocks = %v, want empty", subRes.Blocks)
	}

	mgr.Bus().Publish(block.Event{
		Type:    block.EventTypeBlock,
		BlockID: "blk_99",
		Creator: block.CreatorSimulator,
		Name:    block.OutboundGameLog,
		Payload: block.GameLogEntry{Type: "print", Message: "hi from daemon", Ms: 42},
	})

	select {
	case ev := <-events:
		if ev.Seq <= subRes.Seq || ev.Name != block.OutboundGameLog || ev.BlockID != "blk_99" {
			t.Fatalf("unexpected event: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for pushed event")
	}

	cancel()
	if err := <-errCh; err != nil {
		t.Fatalf("Serve returned error: %v", err)
	}
}

func TestMapErrorAndSocketPath(t *testing.T) {
	cases := []struct {
		err  error
		code string
	}{
		{block.ErrBlockNotFound, "not_found"},
		{block.ErrMethodNotFound, "method_not_found"},
		{block.ErrBadRequest, "bad_request"},
		{block.ErrNoBlocks, "conflict"},
		{block.ErrAmbiguousBlock, "conflict"},
		{block.ErrNotRunning, "conflict"},
		{block.ErrHarness, "harness_error"},
		{block.ErrNoSDK, "no_sdk"},
		{errors.New("other"), "internal_error"},
	}
	for _, tc := range cases {
		got := mapError(fmt.Errorf("wrap: %w", tc.err))
		if got == nil || got.Code != tc.code {
			t.Errorf("mapError(%v) = %+v, want code %q", tc.err, got, tc.code)
		}
		if got.Error() == "" {
			t.Errorf("RPCError.Error() is empty")
		}
	}
	if mapError(nil) != nil {
		t.Error("mapError(nil) != nil")
	}

	custom := filepath.Join(t.TempDir(), "custom.sock")
	t.Setenv(EnvVarSocket, custom)
	gotSock, err := DefaultSocketPath()
	if err != nil || gotSock != custom {
		t.Errorf("DefaultSocketPath(override) = %q, %v; want %q", gotSock, err, custom)
	}

	t.Setenv(EnvVarSocket, "")
	xdg := filepath.Join(t.TempDir(), "xdg-run")
	t.Setenv("XDG_RUNTIME_DIR", xdg)
	gotXDG, err := DefaultSocketPath()
	if err != nil || gotXDG == "" {
		t.Errorf("DefaultSocketPath(XDG) = %q, %v", gotXDG, err)
	}
}

func TestDaemonDispatchAllEndpoints(t *testing.T) {
	sock := shortSocketPath(t)
	t.Setenv("OPEN_CRANK_CACHE_DIR", t.TempDir())

	mgr := block.NewManager(block.ManagerOptions{
		SDKErr: errors.New("no sdk"),
	})
	srv, err := NewServer(ServerOptions{
		Manager:    mgr,
		Version:    "test-dispatch",
		SocketPath: sock,
	})
	if err != nil {
		t.Fatal(err)
	}
	if srv.SocketPath() != sock {
		t.Errorf("SocketPath() = %q, want %q", srv.SocketPath(), sock)
	}

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- srv.Serve(ctx) }()

	var client *Client
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
		if c, err := Dial(sock); err == nil {
			client = c
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if client == nil {
		cancel()
		t.Fatal("failed to dial daemon")
	}
	defer client.Close()

	// server.event_mode query & set
	var modeRes map[string]string
	if err := client.Call(ctx, "server.event_mode", map[string]string{"mode": "queued"}, &modeRes); err != nil {
		t.Fatalf("server.event_mode: %v", err)
	}
	if modeRes["mode"] != "queued" {
		t.Errorf("mode = %q, want queued", modeRes["mode"])
	}

	// server.doctor
	var docRes map[string]string
	if err := client.Call(ctx, "server.doctor", nil, &docRes); err != nil {
		t.Fatalf("server.doctor: %v", err)
	}
	if docRes["report"] == "" {
		t.Error("server.doctor returned empty report")
	}

	// block.list, cache.list, cache.clean
	var listRes map[string]any
	if err := client.Call(ctx, "block.list", nil, &listRes); err != nil {
		t.Fatalf("block.list: %v", err)
	}
	if err := client.Call(ctx, "cache.list", nil, &listRes); err != nil {
		t.Fatalf("cache.list: %v", err)
	}
	if err := client.Call(ctx, "cache.clean", map[string]bool{"all": true}, &listRes); err != nil {
		t.Fatalf("cache.clean: %v", err)
	}

	// Error paths for block.* and project.*
	for _, tc := range []struct {
		method string
		params any
		code   string
	}{
		{"block.describe", map[string]string{"block_id": "blk_99"}, "not_found"},
		{"block.close", map[string]string{"block_id": "blk_99"}, "not_found"},
		{"block.method", map[string]any{"block_id": "blk_99", "method": "status"}, "not_found"},
		{"block.method", map[string]any{"block_id": "blk_99"}, "bad_request"},
		{"block.event", map[string]any{"block_id": "blk_99", "event": map[string]string{"type": "input_reset"}}, "not_found"},
		{"block.create", map[string]string{"source_dir": "/tmp/x"}, "no_sdk"},
		{"project.build", map[string]string{"source_dir": "/tmp/x"}, "no_sdk"},
		{"project.setup", map[string]string{"source_dir": t.TempDir(), "language": "invalid"}, "bad_request"},
		{"project.teardown", map[string]string{"source_dir": t.TempDir(), "language": "invalid"}, "bad_request"},
	} {
		err := client.Call(ctx, tc.method, tc.params, nil)
		var rpcErr *RPCError
		if !errors.As(err, &rpcErr) || rpcErr.Code != tc.code {
			t.Errorf("%s -> err=%v, want code %q", tc.method, err, tc.code)
		}
	}

	cancel()
	if err := <-errCh; err != nil {
		t.Fatalf("Serve: %v", err)
	}
}
