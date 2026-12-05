package tools

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"

	"github.com/NickSpaghetti/open-crank-mcp/internal/block"
	"github.com/NickSpaghetti/open-crank-mcp/internal/daemon"
	"github.com/NickSpaghetti/open-crank-mcp/internal/harness"
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Backend is satisfied by both *daemon.Client (production) and an in-process
// *block.Manager adapter (unit/contract tests).
type Backend interface {
	Call(ctx context.Context, method string, params any, out any) error
	CallRaw(ctx context.Context, method string, params any) (json.RawMessage, error)
}

// LocalBackend wraps an in-process *block.Manager as a Backend so MCP contract
// tests need no socket or subprocess.
type LocalBackend struct {
	Mgr *block.Manager
}

func (l *LocalBackend) Call(ctx context.Context, method string, params any, out any) error {
	raw, err := l.CallRaw(ctx, method, params)
	if err != nil {
		return err
	}
	if out != nil && len(raw) > 0 {
		return json.Unmarshal(raw, out)
	}
	return nil
}

func (l *LocalBackend) CallRaw(ctx context.Context, method string, params any) (json.RawMessage, error) {
	var rawParams json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return nil, err
		}
		rawParams = b
	}

	var (
		res any
		err error
	)
	switch method {
	case "help.all":
		res = block.HelpAll()
	case "block.list":
		res = map[string]any{"blocks": l.Mgr.ListBlocks()}
	case "block.create":
		var in block.CreateBlockInput
		if len(rawParams) > 0 {
			if err = json.Unmarshal(rawParams, &in); err != nil {
				return nil, err
			}
		}
		res, err = l.Mgr.CreateBlock(ctx, in)
	case "block.describe":
		var in struct {
			BlockID string `json:"block_id,omitempty"`
		}
		if len(rawParams) > 0 {
			_ = json.Unmarshal(rawParams, &in)
		}
		res, err = l.Mgr.DescribeBlock(in.BlockID)
	case "block.close":
		var in struct {
			BlockID string `json:"block_id,omitempty"`
		}
		if len(rawParams) > 0 {
			_ = json.Unmarshal(rawParams, &in)
		}
		res, err = struct{}{}, l.Mgr.CloseBlock(in.BlockID)
	case "block.method":
		var in struct {
			BlockID string          `json:"block_id,omitempty"`
			Method  string          `json:"method"`
			Args    json.RawMessage `json:"args,omitempty"`
		}
		if err = json.Unmarshal(rawParams, &in); err != nil {
			return nil, err
		}
		res, err = l.Mgr.CallMethod(ctx, in.BlockID, in.Method, in.Args)
	case "block.event":
		var in struct {
			BlockID string             `json:"block_id,omitempty"`
			Event   block.InboundEvent `json:"event"`
		}
		if err = json.Unmarshal(rawParams, &in); err != nil {
			return nil, err
		}
		res, err = struct{}{}, l.Mgr.SendEvent(ctx, in.BlockID, in.Event)
	case "project.build":
		var in block.BuildProjectInput
		if err = json.Unmarshal(rawParams, &in); err != nil {
			return nil, err
		}
		res, err = l.Mgr.BuildProject(in)
	default:
		return nil, fmt.Errorf("%w: %s", block.ErrMethodNotFound, method)
	}
	if err != nil {
		return nil, err
	}
	return json.Marshal(res)
}

// BlockAdapter exposes the Rex-style block model over MCP tools, resources,
// and notifications.
type BlockAdapter struct {
	backend Backend
}

// NewBlockAdapter creates a BlockAdapter backed by a daemon.Client or LocalBackend.
func NewBlockAdapter(backend Backend) *BlockAdapter {
	return &BlockAdapter{backend: backend}
}

func (a *BlockAdapter) callToolErr(err error) (*mcp.CallToolResult, error) {
	if err == nil {
		return nil, nil
	}
	var rpcErr *daemon.RPCError
	if errors.As(err, &rpcErr) {
		return errorResult(rpcErr.Error()), nil
	}
	if errors.Is(err, block.ErrBlockNotFound) ||
		errors.Is(err, block.ErrNoBlocks) ||
		errors.Is(err, block.ErrAmbiguousBlock) ||
		errors.Is(err, block.ErrNotRunning) ||
		errors.Is(err, block.ErrHarness) ||
		errors.Is(err, block.ErrBadRequest) ||
		errors.Is(err, block.ErrNoSDK) {
		return errorResult(err.Error()), nil
	}
	return errorResult(err.Error()), nil
}

// Input/output types for the Rex-aligned MCP tool surface.

type BlockIDInput struct {
	BlockID string `json:"block_id,omitempty" jsonschema:"target block ID; omit when only one block is running"`
}

type BlockListInput struct{}
type BlockListOutput struct {
	Blocks []block.BlockSummary `json:"blocks"`
}

type BlockCloseOutput struct{}

type BlockEventToolInput struct {
	BlockID    string  `json:"block_id,omitempty" jsonschema:"target block ID; omit when only one block is running"`
	Type       string  `json:"type" jsonschema:"inbound event type: button, crank, or input_reset"`
	Button     string  `json:"button,omitempty" jsonschema:"for type=button: one of a, b, up, down, left, right"`
	Action     string  `json:"action,omitempty" jsonschema:"for type=button: one of press, hold, release"`
	Angle      float64 `json:"angle,omitempty" jsonschema:"for type=crank: crank angle in degrees"`
	Delta      float64 `json:"delta,omitempty" jsonschema:"for type=crank: crank change per frame in degrees"`
	Dock       string  `json:"dock,omitempty" jsonschema:"for type=crank: one of unchanged, docked, undocked"`
	DurationMs int     `json:"duration_ms,omitempty" jsonschema:"optional duration in ms (for button press/release defaults to 100ms; ignored for button hold; omit on crank to hold indefinitely)"`
}

type BlockEventToolOutput struct{}

type BlockLogsInput struct {
	BlockID string `json:"block_id,omitempty" jsonschema:"target block ID; omit when only one block is running"`
	TailN   int    `json:"tail_n,omitempty" jsonschema:"number of trailing lines/entries to return; 0 returns all"`
}

type BlockReadSaveDataInput struct {
	BlockID  string `json:"block_id,omitempty" jsonschema:"target block ID; omit when only one block is running"`
	Filename string `json:"filename,omitempty" jsonschema:"specific file to read; omit to list available files"`
}

type BlockWriteSaveDataInput struct {
	BlockID  string `json:"block_id,omitempty" jsonschema:"target block ID; omit when only one block is running"`
	Filename string `json:"filename" jsonschema:"file to write, relative to the game's data directory"`
	Data     any    `json:"data" jsonschema:"JSON value to write"`
}

type BlockWriteSaveDataOutput struct{}

func anySafeSchema[T any](enums map[string][]any) *jsonschema.Schema {
	s, err := jsonschema.For[T](&jsonschema.ForOptions{
		TypeSchemas: map[reflect.Type]*jsonschema.Schema{
			reflect.TypeFor[any](): {Description: "arbitrary JSON value"},
		},
	})
	if err != nil {
		panic(fmt.Sprintf("inferring %T schema: %v", *new(T), err))
	}
	for propName, values := range enums {
		prop, ok := s.Properties[propName]
		if !ok {
			panic(fmt.Sprintf("anySafeSchema: %T has no property %q", *new(T), propName))
		}
		prop.Enum = values
	}
	return s
}

// RegisterBlockMCP registers the Rex-aligned block tools and MCP resources on server.
func RegisterBlockMCP(server *mcp.Server, a *BlockAdapter) {
	eventEnums := map[string][]any{
		"type":   {block.InboundButton, block.InboundCrank, block.InboundInputReset},
		"button": asAny(harness.ButtonNames),
		"action": asAny(block.ButtonActions),
		"dock":   asAny(harness.DockModes),
	}

	mcp.AddTool(server, &mcp.Tool{
		Name: "block_create",
		Description: "Creates a playdate.simulator block. Pass source_dir to zero-touch stage, inject the harness, " +
			"build, and launch (recommended - never modifies your repo), or pass pdx_path to launch an existing .pdx.",
	}, a.blockCreate)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "block_list",
		Description: "Lists all active simulator blocks owned by the open-crank daemon.",
	}, a.blockList)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "block_describe",
		Description: "Describes a block instance and its self-describing API (methods, inbound events, outbound events).",
	}, a.blockDescribe)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "block_close",
		Description: "Stops and removes a simulator block.",
	}, a.blockClose)

	mcp.AddTool(server, &mcp.Tool{
		Name: "block_event",
		Description: "Delivers an ordered inbound input event to a playdate.simulator block: " +
			"type=\"button\" (button + action press/hold/release + optional duration_ms), " +
			"type=\"crank\" (angle/delta/dock/duration_ms), or type=\"input_reset\".",
		InputSchema: anySafeSchema[BlockEventToolInput](eventEnums),
	}, a.blockEvent)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "build_game",
		Description: "Zero-touch stages (unless already wired) and builds a Lua, C, or Hybrid game into a .pdx.",
	}, a.buildProject)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_status",
		Description: "Reports whether a block's Simulator is running, its bundle ID, and harness reachability/drift.",
	}, a.getStatus)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "restart_simulator",
		Description: "Stops and relaunches a block's Simulator with the same .pdx.",
	}, a.restartSimulator)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_screenshot",
		Description: "Returns the block's current 400x240 Playdate screen as a PNG image.",
	}, a.getScreenshot)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_game_state",
		Description: "Returns the game's registered state inspector output as JSON (supports mcp.registerState or zero-import _playdate_mcp_state).",
	}, a.getGameState)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "list_entities",
		Description: "Lists sprites currently in the display list (complete for Lua; collision-rect sprites for C).",
	}, a.listEntities)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_logs",
		Description: "Returns the Simulator process's stdout/stderr lines.",
	}, a.getLogs)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_game_logs",
		Description: "Returns Lua print() output and runtime tracebacks captured to disk by the harness.",
	}, a.getGameLogs)

	mcp.AddTool(server, &mcp.Tool{
		Name:         "read_save_data",
		Description:  "Reads a JSON save file from the block's data directory, or lists available files when filename is omitted.",
		OutputSchema: anySafeSchema[block.ReadSaveDataOutput](nil),
	}, a.readSaveData)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "write_save_data",
		Description: "Writes a JSON value to a save file in the block's data directory.",
		InputSchema: anySafeSchema[BlockWriteSaveDataInput](nil),
	}, a.writeSaveData)

	// Subscribable MCP resources.
	server.AddResource(&mcp.Resource{
		URI:         "playdate://blocks",
		Name:        "Active Playdate Blocks",
		Description: "Live JSON list of all active playdate.simulator blocks.",
		MIMEType:    "application/json",
	}, a.readBlocksResource)

	server.AddResource(&mcp.Resource{
		URI:         "playdate://help",
		Name:        "open-crank Block API Schema",
		Description: "Self-describing help.all schema of all server methods, block methods, and events.",
		MIMEType:    "application/json",
	}, a.readHelpResource)
}

// BridgeDaemonEvents subscribes to daemon outbound events and forwards them to
// connected MCP sessions via notifications/message and notifications/resources/updated.
func BridgeDaemonEvents(ctx context.Context, server *mcp.Server, client *daemon.Client) {
	subRes, events, err := client.Subscribe(ctx, "")
	if err != nil {
		return
	}
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case ev, ok := <-events:
				if !ok {
					return
				}
				if ev.Seq <= subRes.Seq {
					continue
				}
				forwardEventToMCP(ctx, server, ev)
			}
		}
	}()
}

func forwardEventToMCP(ctx context.Context, server *mcp.Server, ev block.Event) {
	// Update playdate://blocks resource on lifecycle changes.
	switch ev.Name {
	case block.ServerEventBlockCreated, block.ServerEventBlockClosed,
		block.OutboundStarted, block.OutboundStopped, block.OutboundExited:
		_ = server.ResourceUpdated(ctx, &mcp.ResourceUpdatedNotificationParams{
			URI: "playdate://blocks",
		})
	}

	// Forward meaningful events as MCP notifications/message.
	level := mcp.LoggingLevel("info")
	switch ev.Name {
	case block.OutboundExited, block.OutboundHarnessVersionDrift:
		level = "warning"
	case block.OutboundGameLog:
		if m, ok := ev.Payload.(map[string]any); ok && m["type"] == "error" {
			level = "error"
		}
	case block.OutboundSimOutput:
		level = "debug"
	}

	for session := range server.Sessions() {
		_ = session.Log(ctx, &mcp.LoggingMessageParams{
			Level:  level,
			Logger: fmt.Sprintf("open-crank.%s.%s", ev.BlockID, ev.Name),
			Data:   ev,
		})
	}
}

func (a *BlockAdapter) readBlocksResource(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	raw, err := a.backend.CallRaw(ctx, "block.list", nil)
	if err != nil {
		return nil, err
	}
	return &mcp.ReadResourceResult{
		Contents: []*mcp.ResourceContents{{
			URI:      req.Params.URI,
			MIMEType: "application/json",
			Text:     string(raw),
		}},
	}, nil
}

func (a *BlockAdapter) readHelpResource(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	raw, err := a.backend.CallRaw(ctx, "help.all", nil)
	if err != nil {
		return nil, err
	}
	return &mcp.ReadResourceResult{
		Contents: []*mcp.ResourceContents{{
			URI:      req.Params.URI,
			MIMEType: "application/json",
			Text:     string(raw),
		}},
	}, nil
}

func (a *BlockAdapter) blockCreate(ctx context.Context, _ *mcp.CallToolRequest, in block.CreateBlockInput) (*mcp.CallToolResult, block.CreateBlockOutput, error) {
	var out block.CreateBlockOutput
	if err := a.backend.Call(ctx, "block.create", in, &out); err != nil {
		res, wrapErr := a.callToolErr(err)
		return res, out, wrapErr
	}
	return nil, out, nil
}

func (a *BlockAdapter) blockList(ctx context.Context, _ *mcp.CallToolRequest, _ BlockListInput) (*mcp.CallToolResult, BlockListOutput, error) {
	var out BlockListOutput
	if err := a.backend.Call(ctx, "block.list", nil, &out); err != nil {
		res, wrapErr := a.callToolErr(err)
		return res, out, wrapErr
	}
	if out.Blocks == nil {
		out.Blocks = []block.BlockSummary{}
	}
	return nil, out, nil
}

func (a *BlockAdapter) blockDescribe(ctx context.Context, _ *mcp.CallToolRequest, in BlockIDInput) (*mcp.CallToolResult, any, error) {
	raw, err := a.backend.CallRaw(ctx, "block.describe", in)
	if err != nil {
		res, wrapErr := a.callToolErr(err)
		return res, nil, wrapErr
	}
	return nil, raw, nil
}

func (a *BlockAdapter) blockClose(ctx context.Context, _ *mcp.CallToolRequest, in BlockIDInput) (*mcp.CallToolResult, BlockCloseOutput, error) {
	if err := a.backend.Call(ctx, "block.close", in, nil); err != nil {
		res, wrapErr := a.callToolErr(err)
		return res, BlockCloseOutput{}, wrapErr
	}
	return nil, BlockCloseOutput{}, nil
}

func (a *BlockAdapter) blockEvent(ctx context.Context, _ *mcp.CallToolRequest, in BlockEventToolInput) (*mcp.CallToolResult, BlockEventToolOutput, error) {
	var payload any
	switch in.Type {
	case block.InboundButton:
		payload = block.ButtonEventPayload{
			Button:     in.Button,
			Action:     in.Action,
			DurationMs: in.DurationMs,
		}
	case block.InboundCrank:
		payload = block.CrankEventPayload{
			Angle:      in.Angle,
			Delta:      in.Delta,
			Dock:       in.Dock,
			DurationMs: in.DurationMs,
		}
	case block.InboundInputReset:
		payload = block.InputResetEventPayload{}
	default:
		return errorResult(fmt.Sprintf("unknown event type %q, want button, crank, or input_reset", in.Type)), BlockEventToolOutput{}, nil
	}

	rawPayload, err := json.Marshal(payload)
	if err != nil {
		return nil, BlockEventToolOutput{}, err
	}
	err = a.backend.Call(ctx, "block.event", map[string]any{
		"block_id": in.BlockID,
		"event": block.InboundEvent{
			Type:    in.Type,
			Payload: rawPayload,
		},
	}, nil)
	if err != nil {
		res, wrapErr := a.callToolErr(err)
		return res, BlockEventToolOutput{}, wrapErr
	}
	return nil, BlockEventToolOutput{}, nil
}

func (a *BlockAdapter) buildProject(ctx context.Context, _ *mcp.CallToolRequest, in block.BuildProjectInput) (*mcp.CallToolResult, block.BuildProjectOutput, error) {
	var out block.BuildProjectOutput
	if err := a.backend.Call(ctx, "project.build", in, &out); err != nil {
		res, wrapErr := a.callToolErr(err)
		return res, out, wrapErr
	}
	return nil, out, nil
}

func (a *BlockAdapter) callBlockMethod(ctx context.Context, blockID, method string, args any, out any) error {
	return a.backend.Call(ctx, "block.method", map[string]any{
		"block_id": blockID,
		"method":   method,
		"args":     args,
	}, out)
}

func (a *BlockAdapter) getStatus(ctx context.Context, _ *mcp.CallToolRequest, in BlockIDInput) (*mcp.CallToolResult, block.StatusOutput, error) {
	var out block.StatusOutput
	if err := a.callBlockMethod(ctx, in.BlockID, "status", nil, &out); err != nil {
		res, wrapErr := a.callToolErr(err)
		return res, out, wrapErr
	}
	return nil, out, nil
}

func (a *BlockAdapter) restartSimulator(ctx context.Context, _ *mcp.CallToolRequest, in BlockIDInput) (*mcp.CallToolResult, block.RestartOutput, error) {
	var out block.RestartOutput
	if err := a.callBlockMethod(ctx, in.BlockID, "restart", nil, &out); err != nil {
		res, wrapErr := a.callToolErr(err)
		return res, out, wrapErr
	}
	return nil, out, nil
}

func (a *BlockAdapter) getScreenshot(ctx context.Context, _ *mcp.CallToolRequest, in BlockIDInput) (*mcp.CallToolResult, any, error) {
	var out block.ScreenshotOutput
	if err := a.callBlockMethod(ctx, in.BlockID, "screenshot", nil, &out); err != nil {
		res, wrapErr := a.callToolErr(err)
		return res, nil, wrapErr
	}
	pngBytes := out.PNGBytes
	if len(pngBytes) == 0 && out.DataBase64 != "" {
		var err error
		pngBytes, err = base64.StdEncoding.DecodeString(out.DataBase64)
		if err != nil {
			return nil, nil, err
		}
	}
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.ImageContent{Data: pngBytes, MIMEType: "image/png"}},
	}, nil, nil
}

func (a *BlockAdapter) getGameState(ctx context.Context, _ *mcp.CallToolRequest, in BlockIDInput) (*mcp.CallToolResult, any, error) {
	raw, err := a.backend.CallRaw(ctx, "block.method", map[string]any{
		"block_id": in.BlockID,
		"method":   "game_state",
	})
	if err != nil {
		res, wrapErr := a.callToolErr(err)
		return res, nil, wrapErr
	}
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil, nil
	}
	return nil, raw, nil
}

func (a *BlockAdapter) listEntities(ctx context.Context, _ *mcp.CallToolRequest, in BlockIDInput) (*mcp.CallToolResult, block.ListEntitiesOutput, error) {
	var out block.ListEntitiesOutput
	if err := a.callBlockMethod(ctx, in.BlockID, "list_entities", nil, &out); err != nil {
		res, wrapErr := a.callToolErr(err)
		return res, out, wrapErr
	}
	if out.Entities == nil {
		out.Entities = []harness.Entity{}
	}
	return nil, out, nil
}

func (a *BlockAdapter) getLogs(ctx context.Context, _ *mcp.CallToolRequest, in BlockLogsInput) (*mcp.CallToolResult, block.LogsOutput, error) {
	var out block.LogsOutput
	if err := a.callBlockMethod(ctx, in.BlockID, "logs", block.LogsInput{TailN: in.TailN}, &out); err != nil {
		res, wrapErr := a.callToolErr(err)
		return res, out, wrapErr
	}
	return nil, out, nil
}

func (a *BlockAdapter) getGameLogs(ctx context.Context, _ *mcp.CallToolRequest, in BlockLogsInput) (*mcp.CallToolResult, block.GameLogsOutput, error) {
	var out block.GameLogsOutput
	if err := a.callBlockMethod(ctx, in.BlockID, "game_logs", block.GameLogsInput{TailN: in.TailN}, &out); err != nil {
		res, wrapErr := a.callToolErr(err)
		return res, out, wrapErr
	}
	return nil, out, nil
}

func (a *BlockAdapter) readSaveData(ctx context.Context, _ *mcp.CallToolRequest, in BlockReadSaveDataInput) (*mcp.CallToolResult, block.ReadSaveDataOutput, error) {
	var out block.ReadSaveDataOutput
	if err := a.callBlockMethod(ctx, in.BlockID, "read_save_data", block.ReadSaveDataInput{Filename: in.Filename}, &out); err != nil {
		res, wrapErr := a.callToolErr(err)
		return res, out, wrapErr
	}
	return nil, out, nil
}

func (a *BlockAdapter) writeSaveData(ctx context.Context, _ *mcp.CallToolRequest, in BlockWriteSaveDataInput) (*mcp.CallToolResult, BlockWriteSaveDataOutput, error) {
	err := a.callBlockMethod(ctx, in.BlockID, "write_save_data", block.WriteSaveDataInput{
		Filename: in.Filename,
		Data:     in.Data,
	}, nil)
	if err != nil {
		res, wrapErr := a.callToolErr(err)
		return res, BlockWriteSaveDataOutput{}, wrapErr
	}
	return nil, BlockWriteSaveDataOutput{}, nil
}
