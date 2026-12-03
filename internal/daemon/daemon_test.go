package daemon

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/NickSpaghetti/open-crank-mcp/internal/block"
)

func TestDaemonServerAndClientRoundTrip(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "server.sock")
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
