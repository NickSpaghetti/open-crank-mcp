package block

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	opencrank "github.com/NickSpaghetti/open-crank-mcp"
	"github.com/NickSpaghetti/open-crank-mcp/internal/harness"
	"github.com/NickSpaghetti/open-crank-mcp/internal/sdk"
	"github.com/NickSpaghetti/open-crank-mcp/internal/simulator"
)

// startFakeHarness watches dataDir/mcp/command.json and writes response.json
// using handler until stop is closed.
func startFakeHarness(t *testing.T, dataDir string, handler func(harness.Command) harness.Response) {
	t.Helper()
	mcpDir := filepath.Join(dataDir, "mcp")
	if err := os.MkdirAll(mcpDir, 0o755); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	t.Cleanup(func() {
		close(stop)
		<-done
	})

	cmdPath := filepath.Join(mcpDir, "command.json")
	respPath := filepath.Join(mcpDir, "response.json")
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			b, err := os.ReadFile(cmdPath)
			if err != nil {
				time.Sleep(5 * time.Millisecond)
				continue
			}
			_ = os.Remove(cmdPath)
			var cmd harness.Command
			if err := json.Unmarshal(b, &cmd); err != nil {
				continue
			}
			resp := handler(cmd)
			resp.ID = cmd.ID
			out, _ := json.Marshal(resp)
			_ = os.WriteFile(respPath, out, 0o644)
		}
	}()
}

func attachFakeBlock(t *testing.T, mgr *Manager, id string, shellCmd string) (*SimulatorBlock, string, string) {
	t.Helper()
	dataDir := t.TempDir()
	scratchDir, err := newScratchDir("com.test." + id)
	if err != nil {
		t.Fatal(err)
	}
	sim, err := simulator.Launch("/bin/sh", "-c", shellCmd)
	if err != nil {
		t.Fatalf("Launch fake sim: %v", err)
	}
	b := newSimulatorBlock(mgr, id, sim, "/fake/game.pdx", dataDir, "observed", "com.test."+id, scratchDir)
	mgr.mu.Lock()
	mgr.blocks[id] = b
	mgr.mu.Unlock()
	b.startWatchers(sim, dataDir)
	return b, dataDir, scratchDir
}

func TestManagerResolveEventModeAndErrors(t *testing.T) {
	mgr := NewManager(ManagerOptions{
		SDKErr:    errors.New("sdk missing"),
		HarnessFS: opencrank.HarnessFS,
	})
	defer mgr.CloseAll()

	if mgr.EventMode() != EventModeAck {
		t.Fatalf("default EventMode = %q, want ack", mgr.EventMode())
	}
	if err := mgr.SetEventMode(EventModeQueued); err != nil {
		t.Fatalf("SetEventMode(queued): %v", err)
	}
	if mgr.EventMode() != EventModeQueued {
		t.Fatalf("EventMode = %q, want queued", mgr.EventMode())
	}
	if err := mgr.SetEventMode("bogus"); !errors.Is(err, ErrBadRequest) {
		t.Errorf("SetEventMode(bogus) = %v, want ErrBadRequest", err)
	}

	if _, err := mgr.ResolveBlock(""); !errors.Is(err, ErrNoBlocks) {
		t.Errorf("ResolveBlock(empty, 0 blocks) = %v, want ErrNoBlocks", err)
	}
	if _, err := mgr.ResolveBlock("blk_missing"); !errors.Is(err, ErrBlockNotFound) {
		t.Errorf("ResolveBlock(missing) = %v, want ErrBlockNotFound", err)
	}
	if _, err := mgr.BuildProject(BuildProjectInput{SourceDir: "/tmp/x"}); !errors.Is(err, ErrNoSDK) {
		t.Errorf("BuildProject without SDK = %v, want ErrNoSDK", err)
	}
	if _, err := mgr.CreateBlock(context.Background(), CreateBlockInput{}); !errors.Is(err, ErrNoSDK) {
		t.Errorf("CreateBlock without SDK = %v, want ErrNoSDK", err)
	}
	if _, err := mgr.SetupProject(SetupProjectInput{SourceDir: t.TempDir(), Language: "rust"}); !errors.Is(err, ErrBadRequest) {
		t.Errorf("SetupProject(bad lang) = %v, want ErrBadRequest", err)
	}
	if _, err := mgr.TeardownProject(SetupProjectInput{SourceDir: t.TempDir(), Language: "rust"}); !errors.Is(err, ErrBadRequest) {
		t.Errorf("TeardownProject(bad lang) = %v, want ErrBadRequest", err)
	}

	// Attach two blocks -> empty ResolveBlock is ambiguous.
	attachFakeBlock(t, mgr, "blk_01", "sleep 5")
	attachFakeBlock(t, mgr, "blk_02", "sleep 5")
	if _, err := mgr.ResolveBlock(""); !errors.Is(err, ErrAmbiguousBlock) {
		t.Errorf("ResolveBlock(empty, 2 blocks) = %v, want ErrAmbiguousBlock", err)
	}
	if list := mgr.ListBlocks(); len(list) != 2 || list[0].BlockID != "blk_01" || list[1].BlockID != "blk_02" {
		t.Errorf("ListBlocks = %+v", list)
	}
}

func TestSimulatorBlockMethodsEventsAndSaveData(t *testing.T) {
	mgr := NewManager(ManagerOptions{
		SDK:       sdk.Paths{Root: t.TempDir()},
		HarnessFS: opencrank.HarnessFS,
		EventMode: EventModeAck,
	})
	defer mgr.CloseAll()

	sub, snapSeq, snap := mgr.SubscribeWithSnapshot(64)
	defer sub.Close()
	if len(snap) != 0 {
		t.Fatalf("initial snap = %+v, want empty", snap)
	}

	b, dataDir, scratchDir := attachFakeBlock(t, mgr, "blk_01", "echo line1; echo line2; sleep 5")

	// Prepare PNG screenshot in scratchDir.
	pngFixture := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	if err := os.WriteFile(filepath.Join(scratchDir, "mcp", "screenshot.png"), pngFixture, 0o644); err != nil {
		t.Fatal(err)
	}

	var receivedCmds []harness.Command
	startFakeHarness(t, dataDir, func(cmd harness.Command) harness.Response {
		receivedCmds = append(receivedCmds, cmd)
		switch cmd.Type {
		case harness.CmdState:
			return harness.Response{Status: "ok", HarnessVersion: "old-fp", State: json.RawMessage(`{"hp":10}`)}
		case harness.CmdEntities:
			return harness.Response{
				Status:           "ok",
				HarnessVersion:   "old-fp",
				Entities:         []harness.Entity{{Tag: 1, X: 10, Y: 20}},
				EntitiesComplete: true,
			}
		case harness.CmdScreenshot:
			return harness.Response{Status: "ok", HarnessVersion: "old-fp", Format: harness.FormatPNG, Path: "mcp/screenshot.png"}
		default:
			return harness.Response{Status: "ok", HarnessVersion: "old-fp"}
		}
	})

	ctx := context.Background()

	// DescribeBlock works with empty blockID when 1 block exists.
	desc, err := mgr.DescribeBlock("")
	if err != nil {
		t.Fatalf("DescribeBlock: %v", err)
	}
	if desc["block"] == nil || desc["api"] == nil {
		t.Errorf("DescribeBlock missing block/api: %+v", desc)
	}

	// SendEvent in Ack mode + Queued mode.
	if err := mgr.SendEvent(ctx, "", InboundEvent{
		Type:    InboundButton,
		Payload: json.RawMessage(`{"button":"a","action":"press"}`),
	}); err != nil {
		t.Fatalf("SendEvent(ack button): %v", err)
	}
	if err := mgr.SetEventMode(EventModeQueued); err != nil {
		t.Fatal(err)
	}
	if err := mgr.SendEvent(ctx, "", InboundEvent{
		Type:    InboundCrank,
		Payload: json.RawMessage(`{"angle":45,"dock":"undocked"}`),
	}); err != nil {
		t.Fatalf("SendEvent(queued crank): %v", err)
	}
	if err := mgr.SendEvent(ctx, "", InboundEvent{Type: InboundInputReset}); err != nil {
		t.Fatalf("SendEvent(queued reset): %v", err)
	}

	// CallMethod for game_state, list_entities, screenshot (all drain queued inputs!).
	stRes, err := mgr.CallMethod(ctx, "blk_01", "playdate.simulator.game_state", nil)
	if err != nil {
		t.Fatalf("CallMethod(game_state): %v", err)
	}
	if string(stRes.(json.RawMessage)) != `{"hp":10}` {
		t.Errorf("game_state = %s, want {\"hp\":10}", stRes)
	}

	entRes, err := mgr.CallMethod(ctx, "", "list_entities", nil)
	if err != nil {
		t.Fatalf("CallMethod(list_entities): %v", err)
	}
	if le := entRes.(ListEntitiesOutput); len(le.Entities) != 1 || !le.Complete {
		t.Errorf("list_entities = %+v", le)
	}

	shotRes, err := mgr.CallMethod(ctx, "", "screenshot", nil)
	if err != nil {
		t.Fatalf("CallMethod(screenshot): %v", err)
	}
	if shot := shotRes.(ScreenshotOutput); shot.MIMEType != "image/png" || len(shot.PNGBytes) != len(pngFixture) {
		t.Errorf("screenshot = %+v", shot)
	}

	// Status should report harness_reachable and harness_warning (old-fp != current).
	statusRes, err := mgr.CallMethod(ctx, "", "status", nil)
	if err != nil {
		t.Fatalf("CallMethod(status): %v", err)
	}
	if st := statusRes.(StatusOutput); !st.Running || !st.HarnessReachable || st.HarnessWarning == "" {
		t.Errorf("status = %+v, want running+reachable+drift warning", st)
	}

	// Save data write + list + read.
	if _, err := mgr.CallMethod(ctx, "", "write_save_data", json.RawMessage(`{"filename":"slot1.json","data":{"level":3}}`)); err != nil {
		t.Fatalf("write_save_data: %v", err)
	}
	listSave, err := mgr.CallMethod(ctx, "", "read_save_data", nil)
	if err != nil {
		t.Fatalf("read_save_data(list): %v", err)
	}
	if files := listSave.(ReadSaveDataOutput).Files; len(files) != 1 || files[0] != "slot1.json" {
		t.Errorf("save files = %v, want [slot1.json]", files)
	}
	readSave, err := mgr.CallMethod(ctx, "", "read_save_data", json.RawMessage(`{"filename":"slot1.json"}`))
	if err != nil {
		t.Fatalf("read_save_data(slot1): %v", err)
	}
	if readSave.(ReadSaveDataOutput).Data == nil {
		t.Error("read_save_data returned nil Data")
	}

	// Logs & GameLogs.
	if err := os.WriteFile(filepath.Join(dataDir, "mcp", gameLogsPrevFile), []byte(`{"type":"print","message":"old","ms":1}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "mcp", gameLogsFile), []byte(`{"type":"error","message":"new","ms":2}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	glRes, err := mgr.CallMethod(ctx, "", "game_logs", json.RawMessage(`{"tail_n":1}`))
	if err != nil {
		t.Fatalf("game_logs: %v", err)
	}
	if entries := glRes.(GameLogsOutput).Entries; len(entries) != 1 || entries[0].Message != "new" {
		t.Errorf("game_logs(tail_n=1) = %+v", entries)
	}
	if _, err := mgr.CallMethod(ctx, "", "logs", json.RawMessage(`{"tail_n":1}`)); err != nil {
		t.Fatalf("logs: %v", err)
	}

	// Unknown method & bad JSON.
	if _, err := mgr.CallMethod(ctx, "", "nope", nil); !errors.Is(err, ErrMethodNotFound) {
		t.Errorf("CallMethod(nope) = %v, want ErrMethodNotFound", err)
	}
	if _, err := mgr.CallMethod(ctx, "", "logs", json.RawMessage(`{bad`)); !errors.Is(err, ErrBadRequest) {
		t.Errorf("CallMethod(bad json) = %v, want ErrBadRequest", err)
	}

	// Check that harness_connected and harness_version_drift events arrived on the bus.
	seen := map[string]bool{}
	deadline := time.After(2 * time.Second)
	for !seen[OutboundHarnessConnected] || !seen[OutboundHarnessVersionDrift] {
		select {
		case ev := <-sub.Events():
			if ev.Seq > snapSeq {
				seen[ev.Name] = true
			}
		case <-deadline:
			t.Fatalf("timed out waiting for harness events; seen=%v", seen)
		}
	}

	// CloseBlock stops cleanly.
	if err := mgr.CloseBlock(b.ID()); err != nil {
		t.Fatalf("CloseBlock: %v", err)
	}
}

func TestUnexpectedExitEmitsExitedEvent(t *testing.T) {
	mgr := NewManager(ManagerOptions{HarnessFS: fstest.MapFS{}})
	defer mgr.CloseAll()

	sub, snapSeq, _ := mgr.SubscribeWithSnapshot(32)
	defer sub.Close()

	attachFakeBlock(t, mgr, "blk_crash", "echo fatal error; exit 3")

	deadline := time.After(3 * time.Second)
	for {
		select {
		case ev := <-sub.Events():
			if ev.Seq <= snapSeq {
				continue
			}
			if ev.Name == OutboundExited {
				p := ev.Payload.(ExitedPayload)
				if p.ExitCode != 3 {
					t.Errorf("ExitCode = %d, want 3", p.ExitCode)
				}
				return
			}
		case <-deadline:
			t.Fatal("timed out waiting for OutboundExited")
		}
	}
}
