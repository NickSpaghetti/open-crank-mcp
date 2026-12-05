package block

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/NickSpaghetti/open-crank-mcp/internal/harness"
)

func TestHelpAllAndLLMsTxt(t *testing.T) {
	doc := HelpAll()
	if doc.ProtocolVersion != 1 {
		t.Errorf("ProtocolVersion = %d, want 1", doc.ProtocolVersion)
	}
	if len(doc.Methods) == 0 {
		t.Fatal("HelpAll().Methods is empty")
	}
	if len(doc.BlockTypes) != 1 || doc.BlockTypes[0].Creator != CreatorSimulator {
		t.Fatalf("unexpected BlockTypes: %+v", doc.BlockTypes)
	}
	bt := doc.BlockTypes[0]
	if len(bt.Methods) != 10 {
		t.Errorf("len(Methods) = %d, want 10", len(bt.Methods))
	}
	if len(bt.InboundEvents) != 3 {
		t.Errorf("len(InboundEvents) = %d, want 3", len(bt.InboundEvents))
	}
	if len(bt.OutboundEvents) != 7 {
		t.Errorf("len(OutboundEvents) = %d, want 7", len(bt.OutboundEvents))
	}

	md := RenderLLMsTxt()
	for _, needle := range []string{"help.all", "block.event", "playdate.simulator", "game_log", "button"} {
		if !strings.Contains(md, needle) {
			t.Errorf("RenderLLMsTxt missing %q", needle)
		}
	}
}

func TestTranslateInboundEvent(t *testing.T) {
	cmd, err := translateInboundEvent(InboundEvent{
		Type:    InboundButton,
		Payload: json.RawMessage(`{"button":"a","action":"press"}`),
	})
	if err != nil {
		t.Fatalf("button press: %v", err)
	}
	if cmd.Type != harness.CmdPress || cmd.Button != "a" || cmd.DurationMs != defaultPressMs {
		t.Errorf("unexpected cmd: %+v", cmd)
	}

	cmd, err = translateInboundEvent(InboundEvent{
		Type:    InboundButton,
		Payload: json.RawMessage(`{"button":"left","action":"hold","duration_ms":500}`),
	})
	if err != nil {
		t.Fatalf("button hold: %v", err)
	}
	if cmd.Type != harness.CmdPress || cmd.DurationMs != 0 {
		t.Errorf("hold should ignore duration and send 0, got %+v", cmd)
	}

	cmd, err = translateInboundEvent(InboundEvent{
		Type:    InboundCrank,
		Payload: json.RawMessage(`{"angle":90,"dock":"undocked"}`),
	})
	if err != nil {
		t.Fatalf("crank: %v", err)
	}
	if cmd.Type != harness.CmdCrank || cmd.CrankAngle != 90 || cmd.CrankDock != "undocked" {
		t.Errorf("unexpected crank cmd: %+v", cmd)
	}

	_, err = translateInboundEvent(InboundEvent{
		Type:    InboundButton,
		Payload: json.RawMessage(`{"button":"z","action":"press"}`),
	})
	if !errors.Is(err, ErrBadRequest) {
		t.Errorf("bad button err = %v, want ErrBadRequest", err)
	}
}
