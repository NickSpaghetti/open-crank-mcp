package tools

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"testing/fstest"

	"github.com/NickSpaghetti/open-crank-mcp/internal/block"
	"github.com/NickSpaghetti/open-crank-mcp/internal/daemon"
	"github.com/NickSpaghetti/open-crank-mcp/internal/sdk"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestBlockAdapterMCPToolsResourcesAndEvents(t *testing.T) {
	ctx := context.Background()
	mgr := block.NewManager(block.ManagerOptions{
		SDK:       sdk.Paths{Root: "/fake/sdk"},
		SDKErr:    errors.New("no sdk for test"),
		HarnessFS: fstest.MapFS{},
	})
	defer mgr.CloseAll()

	server := mcp.NewServer(&mcp.Implementation{Name: "open-crank-mcp", Version: "test"}, &mcp.ServerOptions{
		HasResources: true,
	})
	RegisterBlockMCP(server, NewBlockAdapter(&LocalBackend{Mgr: mgr}))

	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatalf("server.Connect: %v", err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "v0"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("client.Connect: %v", err)
	}
	t.Cleanup(func() {
		_ = session.Close()
		_ = serverSession.Wait()
	})

	// Read both MCP resources.
	for _, uri := range []string{"playdate://blocks", "playdate://help"} {
		res, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: uri})
		if err != nil {
			t.Fatalf("ReadResource(%s): %v", uri, err)
		}
		if len(res.Contents) != 1 || res.Contents[0].Text == "" {
			t.Errorf("ReadResource(%s) returned empty content", uri)
		}
	}

	// Exercise block_list (success) and block_event (all 3 types + invalid type).
	listRes, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "block_list", Arguments: map[string]any{}})
	if err != nil || listRes.IsError {
		t.Fatalf("block_list: err=%v isError=%v", err, listRes.IsError)
	}

	for _, args := range []map[string]any{
		{"type": "button", "button": "a", "action": "press"},
		{"type": "crank", "angle": 90, "dock": "undocked"},
		{"type": "input_reset"},
	} {
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "block_event", Arguments: args})
		if err != nil || !res.IsError {
			t.Errorf("block_event(%v): err=%v isError=%v, want IsError (no blocks)", args, err, res.IsError)
		}
	}

	// Exercise forwardEventToMCP across all severity branches without panic.
	forwardEventToMCP(ctx, server, block.Event{
		Seq: 1, Type: block.EventTypeServer, Name: block.ServerEventBlockCreated, BlockID: "blk_01",
	})
	forwardEventToMCP(ctx, server, block.Event{
		Seq: 2, Type: block.EventTypeBlock, Name: block.OutboundExited, BlockID: "blk_01",
	})
	forwardEventToMCP(ctx, server, block.Event{
		Seq: 3, Type: block.EventTypeBlock, Name: block.OutboundGameLog, BlockID: "blk_01",
		Payload: map[string]any{"type": "error", "message": "boom"},
	})
	forwardEventToMCP(ctx, server, block.Event{
		Seq: 4, Type: block.EventTypeBlock, Name: block.OutboundSimOutput, BlockID: "blk_01",
		Payload: map[string]any{"line": "hello"},
	})

	// Exercise callToolErr with RPCError.
	adapter := NewBlockAdapter(&LocalBackend{Mgr: mgr})
	if res, err := adapter.callToolErr(&daemon.RPCError{Code: "not_found", Message: "missing"}); err != nil || !res.IsError {
		t.Errorf("callToolErr(RPCError) = %v, %v; want IsError", res, err)
	}

	// Exercise LocalBackend unknown method.
	lb := &LocalBackend{Mgr: mgr}
	if _, err := lb.CallRaw(ctx, "unknown.method", json.RawMessage(`{}`)); !errors.Is(err, block.ErrMethodNotFound) {
		t.Errorf("LocalBackend unknown method = %v, want ErrMethodNotFound", err)
	}
}
