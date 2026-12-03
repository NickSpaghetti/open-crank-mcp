package contracttest

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	opencrank "github.com/NickSpaghetti/open-crank-mcp"
	"github.com/NickSpaghetti/open-crank-mcp/internal/block"
)

const blockContractLuaMain = `import "CoreLibs/object"
import "CoreLibs/graphics"

local presses = 0
local lastCrank = 0
local printedBoot = false

function _playdate_mcp_state()
    return {
        presses = presses,
        crank = lastCrank,
    }
end

function playdate.AButtonDown()
    presses = presses + 1
    print("A_PRESSED:" .. tostring(presses))
end

function playdate.update()
    if not printedBoot then
        printedBoot = true
        print("BOOT_OK")
    end
    lastCrank = playdate.getCrankPosition()
    playdate.graphics.clear()
end
`

// TestBlockContract exercises Phase 2 end-to-end against the real Playdate SDK
// and Simulator: zero-touch CreateBlock, real-time game_log & exited streaming
// events, zero-import _playdate_mcp_state, and Ack vs Queued inbound event
// latency + correctness comparison.
func TestBlockContract(t *testing.T) {
	if os.Getenv("OPEN_CRANK_SDK_CONTRACT") == "" {
		t.Skip("OPEN_CRANK_SDK_CONTRACT not set")
	}
	paths := contractSDK(t)
	startDisplay(t, ":98")

	cacheRoot := t.TempDir()
	gameDir := filepath.Join(t.TempDir(), "block-lua-game")
	writeFile(t, filepath.Join(gameDir, "Source", "pdxinfo"), "name=BlockContract\nauthor=test\ndescription=test\nbundleID=dev.blockcontract.lua\nversion=1.0\nbuildNumber=1\n")
	writeFile(t, filepath.Join(gameDir, "Source", "main.lua"), blockContractLuaMain)

	mgr := block.NewManager(block.ManagerOptions{
		SDK:       paths,
		HarnessFS: opencrank.HarnessFS,
		CacheRoot: cacheRoot,
		EventMode: block.EventModeAck,
	})
	defer mgr.CloseAll()

	sub, snapSeq, _ := mgr.SubscribeWithSnapshot(128)
	defer sub.Close()

	ctx := context.Background()
	created, err := mgr.CreateBlock(ctx, block.CreateBlockInput{SourceDir: gameDir})
	if err != nil {
		t.Fatalf("CreateBlock: %v\n%s", err, created.BuildOutput)
	}
	blockID := created.BlockID

	waitForEvent := func(name string, timeout time.Duration) block.Event {
		t.Helper()
		deadline := time.After(timeout)
		for {
			select {
			case ev, ok := <-sub.Events():
				if !ok {
					t.Fatalf("subscription closed while waiting for %q", name)
				}
				if ev.Seq <= snapSeq {
					continue
				}
				if ev.Name == name {
					return ev
				}
			case <-deadline:
				t.Fatalf("timed out waiting for event %q", name)
			}
		}
	}

	// 1. Verify started + real-time BOOT_OK game_log arrive without polling.
	waitForEvent(block.OutboundStarted, 3*time.Second)
	ev := waitForEvent(block.OutboundGameLog, 5*time.Second)
	entry, ok := ev.Payload.(block.GameLogEntry)
	if !ok || entry.Message != "BOOT_OK" {
		t.Fatalf("first game_log = %+v, want BOOT_OK", ev.Payload)
	}

	// 2. Verify zero-import _playdate_mcp_state works via block.method.
	rawState, err := mgr.CallMethod(ctx, blockID, "game_state", nil)
	if err != nil {
		t.Fatalf("game_state: %v", err)
	}
	var state struct {
		Presses int     `json:"presses"`
		Crank   float64 `json:"crank"`
	}
	if err := json.Unmarshal(rawState.(json.RawMessage), &state); err != nil {
		t.Fatalf("unmarshal game_state %s: %v", rawState, err)
	}
	if state.Presses != 0 {
		t.Errorf("initial presses = %d, want 0", state.Presses)
	}

	// 3. Benchmark EventModeAck (5 crank updates + 1 A press).
	if err := mgr.SetEventMode(block.EventModeAck); err != nil {
		t.Fatal(err)
	}
	ackStart := time.Now()
	for i := 1; i <= 5; i++ {
		if err := mgr.SendEvent(ctx, blockID, block.InboundEvent{
			Type:    block.InboundCrank,
			Payload: json.RawMessage(`{"angle":45}`),
		}); err != nil {
			t.Fatalf("ack crank %d: %v", i, err)
		}
	}
	if err := mgr.SendEvent(ctx, blockID, block.InboundEvent{
		Type:    block.InboundButton,
		Payload: json.RawMessage(`{"button":"a","action":"press","duration_ms":100}`),
	}); err != nil {
		t.Fatalf("ack press: %v", err)
	}
	ackDur := time.Since(ackStart)
	waitForEvent(block.OutboundGameLog, 3*time.Second) // A_PRESSED:1

	// 4. Benchmark EventModeQueued (5 crank updates + 1 A press).
	// Wait for the previous 100ms tap to release first so the next press triggers a fresh edge.
	time.Sleep(180 * time.Millisecond)
	if err := mgr.SetEventMode(block.EventModeQueued); err != nil {
		t.Fatal(err)
	}
	queuedStart := time.Now()
	for i := 1; i <= 5; i++ {
		if err := mgr.SendEvent(ctx, blockID, block.InboundEvent{
			Type:    block.InboundCrank,
			Payload: json.RawMessage(`{"angle":135}`),
		}); err != nil {
			t.Fatalf("queued crank %d: %v", i, err)
		}
	}
	if err := mgr.SendEvent(ctx, blockID, block.InboundEvent{
		Type:    block.InboundButton,
		Payload: json.RawMessage(`{"button":"a","action":"press","duration_ms":100}`),
	}); err != nil {
		t.Fatalf("queued press: %v", err)
	}
	queuedReturnDur := time.Since(queuedStart)
	waitForEvent(block.OutboundGameLog, 3*time.Second) // A_PRESSED:2
	queuedTotalDur := time.Since(queuedStart)

	t.Logf("BENCHMARK 6 inbound events -> Ack: %v | Queued return: %v (settled: %v)",
		ackDur, queuedReturnDur, queuedTotalDur)

	// Verify crank settled to 135 and presses == 2.
	rawState, err = mgr.CallMethod(ctx, blockID, "game_state", nil)
	if err != nil {
		t.Fatalf("game_state after queued: %v", err)
	}
	if err := json.Unmarshal(rawState.(json.RawMessage), &state); err != nil {
		t.Fatal(err)
	}
	if state.Presses != 2 || state.Crank != 135 {
		t.Errorf("final state = %+v, want presses=2 crank=135", state)
	}

	// 4b. Verify drain barrier: send queued crank=270 and IMMEDIATELY call
	// game_state with no sleep; drainInput must wait for crank=270 to apply.
	if err := mgr.SendEvent(ctx, blockID, block.InboundEvent{
		Type:    block.InboundCrank,
		Payload: json.RawMessage(`{"angle":270}`),
	}); err != nil {
		t.Fatalf("queued crank 270: %v", err)
	}
	rawState, err = mgr.CallMethod(ctx, blockID, "game_state", nil)
	if err != nil {
		t.Fatalf("game_state immediately after queued crank: %v", err)
	}
	if err := json.Unmarshal(rawState.(json.RawMessage), &state); err != nil {
		t.Fatal(err)
	}
	if state.Crank != 270 {
		t.Errorf("drain barrier failed: got crank=%v, want 270", state.Crank)
	}

	// 5. Stop block and verify stopped + block_closed events.
	if err := mgr.CloseBlock(blockID); err != nil {
		t.Fatalf("CloseBlock: %v", err)
	}
	waitForEvent(block.OutboundStopped, 3*time.Second)
	waitForEvent(block.ServerEventBlockClosed, 3*time.Second)
}
