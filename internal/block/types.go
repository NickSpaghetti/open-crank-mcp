package block

import (
	"encoding/json"

	"github.com/NickSpaghetti/open-crank-mcp/internal/harness"
	"github.com/NickSpaghetti/open-crank-mcp/internal/setup"
)

// CreatorSimulator is the Rex-style block creator name for Playdate Simulator blocks.
const CreatorSimulator = "playdate.simulator"

// EventMode controls how inbound block.event calls acknowledge delivery.
type EventMode string

const (
	// EventModeAck waits for the harness's response.json before returning.
	EventModeAck EventMode = "ack"
	// EventModeQueued enqueues the event onto the block's ordered FIFO worker
	// and returns as soon as it is accepted (Rex-style fire-and-deliver).
	EventModeQueued EventMode = "queued"
)

// Inbound event type names accepted by playdate.simulator blocks.
const (
	InboundButton     = "button"
	InboundCrank      = "crank"
	InboundInputReset = "input_reset"
)

// ButtonAction values for the "button" inbound event.
var ButtonActions = []string{"press", "hold", "release"}

// Outbound event names emitted by playdate.simulator blocks.
const (
	OutboundStarted             = "started"
	OutboundStopped             = "stopped"
	OutboundExited              = "exited"
	OutboundGameLog             = "game_log"
	OutboundSimOutput           = "sim_output"
	OutboundHarnessConnected    = "harness_connected"
	OutboundHarnessVersionDrift = "harness_version_drift"
)

// Server-level outbound event names.
const (
	ServerEventBlockCreated = "block_created"
	ServerEventBlockClosed  = "block_closed"
)

// InboundEvent is the envelope sent to block.event.
type InboundEvent struct {
	Type    string          `json:"type" jsonschema:"event type: button, crank, or input_reset"`
	Payload json.RawMessage `json:"payload,omitempty" jsonschema:"event-specific JSON payload"`
}

// ButtonEventPayload is the payload for InboundButton.
type ButtonEventPayload struct {
	Button     string `json:"button" jsonschema:"one of a, b, up, down, left, right"`
	Action     string `json:"action" jsonschema:"one of press, hold, release"`
	DurationMs int    `json:"duration_ms,omitempty" jsonschema:"optional duration in ms for press/release; ignored for hold"`
}

// CrankEventPayload is the payload for InboundCrank.
type CrankEventPayload struct {
	Angle      float64 `json:"angle,omitempty" jsonschema:"crank angle in degrees"`
	Delta      float64 `json:"delta,omitempty" jsonschema:"crank change per frame in degrees"`
	Dock       string  `json:"dock,omitempty" jsonschema:"one of unchanged, docked, undocked"`
	DurationMs int     `json:"duration_ms,omitempty" jsonschema:"how long to hold the crank in ms; omit to hold indefinitely"`
}

// InputResetEventPayload is the payload for InboundInputReset.
type InputResetEventPayload struct{}

// BlockSummary describes one active block in block.list / snapshots.
type BlockSummary struct {
	BlockID       string `json:"block_id"`
	Creator       string `json:"creator"`
	Running       bool   `json:"running"`
	BundleID      string `json:"bundle_id,omitempty"`
	PdxPath       string `json:"pdx_path,omitempty"`
	DataDir       string `json:"data_dir,omitempty"`
	DataDirSource string `json:"data_dir_source,omitempty"`
}

// CreateBlockInput launches a .pdx or stages+builds source_dir then launches it.
type CreateBlockInput struct {
	PdxPath   string `json:"pdx_path,omitempty" jsonschema:"path to an already-built .pdx; provide either pdx_path or source_dir"`
	SourceDir string `json:"source_dir,omitempty" jsonschema:"path to a game's source directory to stage, build, and launch"`
}

// CreateBlockOutput is returned by block.create.
type CreateBlockOutput struct {
	BlockID       string   `json:"block_id"`
	Creator       string   `json:"creator"`
	BundleID      string   `json:"bundle_id"`
	PdxPath       string   `json:"pdx_path"`
	DataDir       string   `json:"data_dir"`
	DataDirSource string   `json:"data_dir_source"`
	BuildOutput   string   `json:"build_output,omitempty"`
	Diagnostic    string   `json:"diagnostic,omitempty"`
	ManualSteps   []string `json:"manual_steps,omitempty"`
}

// StatusOutput is returned by playdate.simulator.status.
type StatusOutput struct {
	BlockID          string `json:"block_id"`
	Running          bool   `json:"running"`
	BundleID         string `json:"bundle_id,omitempty"`
	HarnessReachable bool   `json:"harness_reachable"`
	HarnessWarning   string `json:"harness_warning,omitempty"`
}

// RestartOutput is returned by playdate.simulator.restart.
type RestartOutput struct {
	BlockID  string `json:"block_id"`
	BundleID string `json:"bundle_id"`
	DataDir  string `json:"data_dir"`
}

// ScreenshotOutput is returned by playdate.simulator.screenshot.
type ScreenshotOutput struct {
	MIMEType   string `json:"mime_type"`
	DataBase64 string `json:"data_base64"`
	PNGBytes   []byte `json:"-"`
}

// ListEntitiesOutput is returned by playdate.simulator.list_entities.
type ListEntitiesOutput struct {
	Entities []harness.Entity `json:"entities"`
	Complete bool             `json:"complete" jsonschema:"true for Lua games; false for C games where only sprites with a collision rect are discoverable"`
}

// LogsInput is passed to playdate.simulator.logs.
type LogsInput struct {
	TailN int `json:"tail_n,omitempty" jsonschema:"number of trailing lines to return; 0 or omitted returns everything"`
}

// LogsOutput is returned by playdate.simulator.logs.
type LogsOutput struct {
	Lines []string `json:"lines"`
}

// GameLogEntry is one entry from mcp/game_logs.jsonl.
type GameLogEntry struct {
	Type    string `json:"type"`
	Message string `json:"message"`
	Ms      int64  `json:"ms"`
}

// GameLogsInput is passed to playdate.simulator.game_logs.
type GameLogsInput struct {
	TailN int `json:"tail_n,omitempty" jsonschema:"number of trailing entries to return; 0 or omitted returns everything"`
}

// GameLogsOutput is returned by playdate.simulator.game_logs.
type GameLogsOutput struct {
	Entries []GameLogEntry `json:"entries"`
}

// ReadSaveDataInput is passed to playdate.simulator.read_save_data.
type ReadSaveDataInput struct {
	Filename string `json:"filename,omitempty" jsonschema:"specific file to read; omit to list available files instead"`
}

// ReadSaveDataOutput is returned by playdate.simulator.read_save_data.
type ReadSaveDataOutput struct {
	Files []string `json:"files,omitempty"`
	Data  any      `json:"data,omitempty"`
}

// WriteSaveDataInput is passed to playdate.simulator.write_save_data.
type WriteSaveDataInput struct {
	Filename string `json:"filename" jsonschema:"file to write, relative to the game's data directory"`
	Data     any    `json:"data" jsonschema:"JSON value to write"`
}

// BuildProjectInput is passed to project.build.
type BuildProjectInput struct {
	SourceDir string `json:"source_dir" jsonschema:"path to the game's source directory"`
}

// BuildProjectOutput is returned by project.build.
type BuildProjectOutput struct {
	ProjectType string   `json:"project_type"`
	PdxPath     string   `json:"pdx_path"`
	Output      string   `json:"output"`
	Staged      bool     `json:"staged"`
	ManualSteps []string `json:"manual_steps,omitempty"`
}

// SetupProjectInput is passed to project.setup / project.teardown.
type SetupProjectInput struct {
	SourceDir string `json:"source_dir" jsonschema:"path to the game's source directory"`
	Language  string `json:"language,omitempty" jsonschema:"one of lua, c, hybrid; omit to auto-detect"`
}

// SetupProjectOutput is returned by project.setup.
type SetupProjectOutput struct {
	Language     string             `json:"language"`
	FilesCopied  []string           `json:"files_copied,omitempty"`
	FilesPatched []setup.FileChange `json:"files_patched,omitempty"`
	ManualSteps  []string           `json:"manual_steps,omitempty"`
}

// TeardownProjectOutput is returned by project.teardown.
type TeardownProjectOutput struct {
	FilesRemoved []string           `json:"files_removed,omitempty"`
	FilesPatched []setup.FileChange `json:"files_patched,omitempty"`
}

// ExitedPayload is emitted with OutboundExited.
type ExitedPayload struct {
	ExitCode   int    `json:"exit_code"`
	OutputTail string `json:"output_tail,omitempty"`
}

// SimOutputPayload is emitted with OutboundSimOutput.
type SimOutputPayload struct {
	Line string `json:"line"`
}

// HarnessConnectedPayload is emitted with OutboundHarnessConnected.
type HarnessConnectedPayload struct {
	Version string `json:"version"`
}

// HarnessDriftPayload is emitted with OutboundHarnessVersionDrift.
type HarnessDriftPayload struct {
	Reported string `json:"reported"`
	Warning  string `json:"warning"`
}
