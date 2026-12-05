package block

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestTailGameLogsStreamsAndHandlesTornLineAndRotation(t *testing.T) {
	dataDir := t.TempDir()
	mcpDir := filepath.Join(dataDir, "mcp")
	logPath := filepath.Join(mcpDir, gameLogsFile)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan GameLogEntry, 16)
	go TailGameLogs(ctx, dataDir, func(e GameLogEntry) {
		got <- e
	})

	// Create mcp/ and write a partial line with NO trailing newline first (must wait).
	if err := os.MkdirAll(mcpDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(logPath, []byte(`{"type":"print","message":"hello","ms":10}`), 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-got:
		t.Fatalf("unexpected entry before newline: %+v", e)
	case <-time.After(150 * time.Millisecond):
	}
	// Now complete line 1 with newline + start a torn second line.
	part1 := `{"type":"print","message":"hello","ms":10}` + "\n" + `{"type":"error","mes`
	if err := os.WriteFile(logPath, []byte(part1), 0o644); err != nil {
		t.Fatal(err)
	}

	select {
	case e := <-got:
		if e.Type != "print" || e.Message != "hello" || e.Ms != 10 {
			t.Fatalf("unexpected first entry: %+v", e)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for first log entry")
	}

	// Finish the torn second line.
	f, err := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`sage":"boom","ms":20}` + "\n"); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()

	select {
	case e := <-got:
		if e.Type != "error" || e.Message != "boom" || e.Ms != 20 {
			t.Fatalf("unexpected second entry: %+v", e)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for completed torn line")
	}

	// Simulate rotation (truncate to a smaller file).
	rotated := `{"type":"print","message":"after","ms":30}` + "\n"
	if err := os.WriteFile(logPath, []byte(rotated), 0o644); err != nil {
		t.Fatal(err)
	}

	select {
	case e := <-got:
		if e.Message != "after" || e.Ms != 30 {
			t.Fatalf("unexpected post-rotation entry: %+v", e)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for post-rotation entry")
	}
}

func TestParseGameLogsTornAndMalformed(t *testing.T) {
	// Malformed non-final line must return an error.
	bad := []byte("not-json\n" + `{"type":"print","message":"ok","ms":1}` + "\n")
	if _, err := ParseGameLogs(bad); err == nil {
		t.Fatal("ParseGameLogs(malformed non-final) = nil, want error")
	}

	// Malformed final line is tolerated (torn write).
	torn := []byte("\n" + `{"type":"print","message":"ok","ms":1}` + "\n" + `{"type":"print","mes`)
	entries, err := ParseGameLogs(torn)
	if err != nil {
		t.Fatalf("ParseGameLogs(torn): %v", err)
	}
	if len(entries) != 1 || entries[0].Message != "ok" {
		t.Fatalf("entries = %+v, want 1 ok entry", entries)
	}
}
