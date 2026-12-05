package mcpcontract

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func callTool(t *testing.T, session *mcp.ClientSession, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      name,
		Arguments: args,
	})
	if err != nil {
		t.Fatalf("tools/call %s: %v", name, err)
	}
	return res
}

func resultText(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

func TestRecoverableFailuresAreToolResults(t *testing.T) {
	session := connect(t)

	// block_list succeeds with an empty list when no blocks are running.
	listRes := callTool(t, session, "block_list", map[string]any{})
	if listRes.IsError {
		t.Fatalf("block_list returned error with no blocks running: %s", resultText(listRes))
	}

	// Tools that target a running block must return model-visible IsError results.
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"block_describe", map[string]any{}},
		{"block_close", map[string]any{}},
		{"block_event", map[string]any{"type": "button", "button": "a", "action": "press"}},
		{"block_event", map[string]any{"type": "crank", "angle": 90}},
		{"block_event", map[string]any{"type": "input_reset"}},
		{"get_status", map[string]any{}},
		{"restart_simulator", map[string]any{}},
		{"get_screenshot", map[string]any{}},
		{"get_game_state", map[string]any{}},
		{"list_entities", map[string]any{}},
		{"get_logs", map[string]any{}},
		{"get_game_logs", map[string]any{}},
		{"read_save_data", map[string]any{}},
		{"write_save_data", map[string]any{"filename": "save.json", "data": map[string]any{"hp": 3}}},
		{"block_create", map[string]any{"source_dir": "/tmp/nope"}},
		{"build_game", map[string]any{"source_dir": "/tmp/nope"}},
	} {
		res := callTool(t, session, tc.tool, tc.args)
		if !res.IsError {
			t.Errorf("%s succeeded with no block/SDK, want a model-visible error", tc.tool)
			continue
		}
		if resultText(res) == "" {
			t.Errorf("%s returned an error result with no text", tc.tool)
		}
	}
}

func TestResourcesAreRegistered(t *testing.T) {
	session := connect(t)
	res, err := session.ListResources(context.Background(), nil)
	if err != nil {
		t.Fatalf("resources/list: %v", err)
	}
	found := map[string]bool{}
	for _, r := range res.Resources {
		found[r.URI] = true
	}
	for _, want := range []string{"playdate://blocks", "playdate://help"} {
		if !found[want] {
			t.Errorf("resource %q not registered (got %v)", want, found)
		}
	}
}

func TestSchemaViolationsAreRejected(t *testing.T) {
	session := connect(t)

	// Invalid enum value for button.
	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "block_event",
		Arguments: map[string]any{"type": "button", "button": "A", "action": "press"},
	})
	if err == nil && (res == nil || !res.IsError) {
		t.Error("block_event accepted invalid button \"A\"")
	}

	// String where integer is declared.
	res, err = session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "block_event",
		Arguments: map[string]any{"type": "button", "button": "a", "action": "press", "duration_ms": "forever"},
	})
	if err == nil && (res == nil || !res.IsError) {
		t.Error("block_event accepted string duration_ms")
	}

	// Unknown tool.
	if _, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "block_evnt",
		Arguments: map[string]any{},
	}); err == nil {
		t.Error("calling nonexistent tool succeeded")
	}
}
