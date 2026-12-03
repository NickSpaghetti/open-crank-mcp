package block

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	"github.com/NickSpaghetti/open-crank-mcp/internal/harness"
	"github.com/NickSpaghetti/open-crank-mcp/internal/setup"
	"github.com/google/jsonschema-go/jsonschema"
)

// MethodDoc describes one callable server or block method.
type MethodDoc struct {
	Name         string             `json:"name"`
	Description  string             `json:"description"`
	ArgsSchema   *jsonschema.Schema `json:"args_schema,omitempty"`
	OutputSchema *jsonschema.Schema `json:"output_schema,omitempty"`
}

// EventDoc describes one inbound or outbound event type.
type EventDoc struct {
	Name          string             `json:"name"`
	Direction     string             `json:"direction"` // "inbound" or "outbound"
	Description   string             `json:"description"`
	PayloadSchema *jsonschema.Schema `json:"payload_schema,omitempty"`
}

// BlockTypeDoc describes a block creator's full API surface.
type BlockTypeDoc struct {
	Creator        string      `json:"creator"`
	Description    string      `json:"description"`
	Methods        []MethodDoc `json:"methods"`
	InboundEvents  []EventDoc  `json:"inbound_events"`
	OutboundEvents []EventDoc  `json:"outbound_events"`
}

// HelpDoc is the self-describing document returned by help.all and /api/help.
type HelpDoc struct {
	ProtocolVersion int            `json:"protocol_version"`
	Methods         []MethodDoc    `json:"methods"`
	BlockTypes      []BlockTypeDoc `json:"block_types"`
}

func schemaFor[T any]() *jsonschema.Schema {
	s, err := jsonschema.For[T](&jsonschema.ForOptions{
		TypeSchemas: map[reflect.Type]*jsonschema.Schema{
			reflect.TypeFor[any]():             {Description: "arbitrary JSON value"},
			reflect.TypeFor[json.RawMessage](): {Type: "object", Description: "event-specific JSON payload object"},
		},
	})
	if err != nil {
		panic(fmt.Sprintf("inferring %T schema: %v", *new(T), err))
	}
	return s
}

func closedSetSchema[T any](enums map[string][]any) *jsonschema.Schema {
	s := schemaFor[T]()
	for propName, values := range enums {
		prop, ok := s.Properties[propName]
		if !ok {
			panic(fmt.Sprintf("closedSetSchema: %T has no property %q", *new(T), propName))
		}
		prop.Enum = values
	}
	return s
}

func asAny[T ~string](values []T) []any {
	out := make([]any, len(values))
	for i, v := range values {
		out[i] = string(v)
	}
	return out
}

// HelpAll returns the live self-describing schema for all server methods,
// block methods, inbound events, and outbound events.
func HelpAll() HelpDoc {
	langEnum := map[string][]any{"language": asAny(setup.Languages)}
	buttonEnum := map[string][]any{
		"button": asAny(harness.ButtonNames),
		"action": asAny(ButtonActions),
	}
	crankEnum := map[string][]any{
		"dock": asAny(harness.DockModes),
	}

	type empty struct{}
	type blockIDOnly struct {
		BlockID string `json:"block_id" jsonschema:"target block ID"`
	}
	type blockMethodCall struct {
		BlockID string `json:"block_id" jsonschema:"target block ID"`
		Method  string `json:"method" jsonschema:"block method short name (e.g. screenshot, status)"`
		Args    any    `json:"args,omitempty" jsonschema:"method-specific arguments object"`
	}
	type blockEventCall struct {
		BlockID string       `json:"block_id" jsonschema:"target block ID"`
		Event   InboundEvent `json:"event" jsonschema:"ordered input event to deliver to the block"`
	}
	type subscribeInput struct {
		BlockID string `json:"block_id,omitempty" jsonschema:"optional block ID filter; omit for all blocks and server events"`
	}
	type eventModeInput struct {
		Mode string `json:"mode,omitempty" jsonschema:"set inbound block.event delivery mode: ack or queued; omit to query current mode"`
	}
	type cacheCleanInput struct {
		All bool `json:"all,omitempty" jsonschema:"remove all staged cache entries instead of only entries older than 7 days"`
	}

	simBlock := BlockTypeDoc{
		Creator:     CreatorSimulator,
		Description: "A running Playdate Simulator instance with harness IPC, input events, and live log/exit streaming.",
		Methods: []MethodDoc{
			{Name: "status", Description: "Report running state, bundle ID, and harness reachability/drift.", ArgsSchema: schemaFor[empty](), OutputSchema: schemaFor[StatusOutput]()},
			{Name: "stop", Description: "Stop the Simulator process and clean up its scratch dir.", ArgsSchema: schemaFor[empty](), OutputSchema: schemaFor[empty]()},
			{Name: "restart", Description: "Stop and relaunch the Simulator with the same .pdx.", ArgsSchema: schemaFor[empty](), OutputSchema: schemaFor[RestartOutput]()},
			{Name: "screenshot", Description: "Capture the current 400x240 screen as PNG.", ArgsSchema: schemaFor[empty](), OutputSchema: schemaFor[ScreenshotOutput]()},
			{Name: "game_state", Description: "Call the game's registered state inspector and return its JSON.", ArgsSchema: schemaFor[empty]()},
			{Name: "list_entities", Description: "List sprites currently in the display list.", ArgsSchema: schemaFor[empty](), OutputSchema: schemaFor[ListEntitiesOutput]()},
			{Name: "logs", Description: "Return the Simulator process's stdout/stderr lines.", ArgsSchema: schemaFor[LogsInput](), OutputSchema: schemaFor[LogsOutput]()},
			{Name: "game_logs", Description: "Return Lua game print() and traceback entries captured to disk.", ArgsSchema: schemaFor[GameLogsInput](), OutputSchema: schemaFor[GameLogsOutput]()},
			{Name: "read_save_data", Description: "List or read JSON save files from the game's data directory.", ArgsSchema: schemaFor[ReadSaveDataInput](), OutputSchema: schemaFor[ReadSaveDataOutput]()},
			{Name: "write_save_data", Description: "Write a JSON value to a save file in the game's data directory.", ArgsSchema: schemaFor[WriteSaveDataInput](), OutputSchema: schemaFor[empty]()},
		},
		InboundEvents: []EventDoc{
			{Name: InboundButton, Direction: "inbound", Description: "Press, hold, or release a Playdate button.", PayloadSchema: closedSetSchema[ButtonEventPayload](buttonEnum)},
			{Name: InboundCrank, Direction: "inbound", Description: "Override crank angle, delta, and optional dock state.", PayloadSchema: closedSetSchema[CrankEventPayload](crankEnum)},
			{Name: InboundInputReset, Direction: "inbound", Description: "Drop all active button and crank overrides.", PayloadSchema: schemaFor[InputResetEventPayload]()},
		},
		OutboundEvents: []EventDoc{
			{Name: OutboundStarted, Direction: "outbound", Description: "Emitted once the Simulator launches and survives startup grace.", PayloadSchema: schemaFor[BlockSummary]()},
			{Name: OutboundStopped, Direction: "outbound", Description: "Emitted when the block is stopped explicitly.", PayloadSchema: schemaFor[empty]()},
			{Name: OutboundExited, Direction: "outbound", Description: "Emitted when the Simulator process exits or crashes.", PayloadSchema: schemaFor[ExitedPayload]()},
			{Name: OutboundGameLog, Direction: "outbound", Description: "Emitted for each Lua print() or runtime error line written to game_logs.jsonl.", PayloadSchema: schemaFor[GameLogEntry]()},
			{Name: OutboundSimOutput, Direction: "outbound", Description: "Emitted for each line written to Simulator stdout/stderr.", PayloadSchema: schemaFor[SimOutputPayload]()},
			{Name: OutboundHarnessConnected, Direction: "outbound", Description: "Emitted on the first successful harness response.", PayloadSchema: schemaFor[HarnessConnectedPayload]()},
			{Name: OutboundHarnessVersionDrift, Direction: "outbound", Description: "Emitted when the game's harness fingerprint differs from this server.", PayloadSchema: schemaFor[HarnessDriftPayload]()},
		},
	}

	return HelpDoc{
		ProtocolVersion: 1,
		Methods: []MethodDoc{
			{Name: "help.all", Description: "Describe every server method, block method, and event with JSON Schemas.", ArgsSchema: schemaFor[empty]()},
			{Name: "server.version", Description: "Return server version, platform, and protocol revision.", ArgsSchema: schemaFor[empty]()},
			{Name: "server.doctor", Description: "Run environment diagnostics for Playdate SDK and Simulator.", ArgsSchema: schemaFor[empty]()},
			{Name: "server.event_mode", Description: "Query or switch inbound block.event delivery mode (ack vs queued).", ArgsSchema: closedSetSchema[eventModeInput](map[string][]any{"mode": {string(EventModeAck), string(EventModeQueued)}})},
			{Name: "block.create", Description: "Create a playdate.simulator block from a .pdx or by staging+building a source_dir.", ArgsSchema: schemaFor[CreateBlockInput](), OutputSchema: schemaFor[CreateBlockOutput]()},
			{Name: "block.list", Description: "List all active blocks.", ArgsSchema: schemaFor[empty]()},
			{Name: "block.describe", Description: "Describe one block instance and its creator's methods/events.", ArgsSchema: schemaFor[blockIDOnly]()},
			{Name: "block.close", Description: "Stop and remove a block.", ArgsSchema: schemaFor[blockIDOnly](), OutputSchema: schemaFor[empty]()},
			{Name: "block.method", Description: "Invoke a typed method on a block.", ArgsSchema: schemaFor[blockMethodCall]()},
			{Name: "block.event", Description: "Deliver an ordered inbound input event to a block.", ArgsSchema: schemaFor[blockEventCall](), OutputSchema: schemaFor[empty]()},
			{Name: "events.subscribe", Description: "Subscribe to seq-ordered server and block events, receiving a snapshot first.", ArgsSchema: schemaFor[subscribeInput]()},
			{Name: "project.build", Description: "Stage (unless already wired) and build a game project into a .pdx.", ArgsSchema: schemaFor[BuildProjectInput](), OutputSchema: schemaFor[BuildProjectOutput]()},
			{Name: "project.setup", Description: "Explicitly wire the harness in-place (fallback for non-standard C projects).", ArgsSchema: closedSetSchema[SetupProjectInput](langEnum), OutputSchema: schemaFor[SetupProjectOutput]()},
			{Name: "project.teardown", Description: "Reverse explicit in-place harness wiring.", ArgsSchema: closedSetSchema[SetupProjectInput](langEnum), OutputSchema: schemaFor[TeardownProjectOutput]()},
			{Name: "cache.list", Description: "List staged build cache entries under ~/.cache/open-crank.", ArgsSchema: schemaFor[empty]()},
			{Name: "cache.clean", Description: "Prune staged build cache entries older than 7 days, or all entries when all=true.", ArgsSchema: schemaFor[cacheCleanInput]()},
		},
		BlockTypes: []BlockTypeDoc{simBlock},
	}
}

// RenderLLMsTxt renders HelpAll() as compact Markdown for agents (/llms.txt).
func RenderLLMsTxt() string {
	doc := HelpAll()
	var b strings.Builder
	fmt.Fprintf(&b, "# open-crank Server API (protocol v%d)\n\n", doc.ProtocolVersion)
	b.WriteString("## Server Methods\n\n")
	for _, m := range doc.Methods {
		fmt.Fprintf(&b, "- `%s`: %s\n", m.Name, m.Description)
	}
	for _, bt := range doc.BlockTypes {
		fmt.Fprintf(&b, "\n## Block Type: `%s`\n\n%s\n", bt.Creator, bt.Description)
		b.WriteString("\n### Methods (`block.method`)\n\n")
		for _, m := range bt.Methods {
			fmt.Fprintf(&b, "- `%s`: %s\n", m.Name, m.Description)
		}
		b.WriteString("\n### Inbound Events (`block.event`)\n\n")
		for _, e := range bt.InboundEvents {
			fmt.Fprintf(&b, "- `%s`: %s\n", e.Name, e.Description)
		}
		b.WriteString("\n### Outbound Events (`block_event`)\n\n")
		for _, e := range bt.OutboundEvents {
			fmt.Fprintf(&b, "- `%s`: %s\n", e.Name, e.Description)
		}
	}
	return b.String()
}
