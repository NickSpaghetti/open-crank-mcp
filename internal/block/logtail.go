package block

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/fsnotify/fsnotify"
)

const (
	gameLogsFile       = "game_logs.jsonl"
	gameLogsPrevFile   = "game_logs.1.jsonl"
	legacyGameLogsFile = "game_logs.json"

	tailBootstrapInterval = 25 * time.Millisecond
	tailBackstopInterval  = 100 * time.Millisecond
)

// ParseGameLogs decodes newline-delimited JSON log entries, tolerating a torn
// final line while the game appends unlocked.
func ParseGameLogs(b []byte) ([]GameLogEntry, error) {
	var lines [][]byte
	scanner := bufio.NewScanner(bytes.NewReader(b))
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		if line := bytes.TrimSpace(scanner.Bytes()); len(line) > 0 {
			lines = append(lines, bytes.Clone(line))
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}

	entries := make([]GameLogEntry, 0, len(lines))
	for i, line := range lines {
		var entry GameLogEntry
		if err := json.Unmarshal(line, &entry); err != nil {
			if i == len(lines)-1 {
				break
			}
			return nil, fmt.Errorf("line %d: %w", i+1, err)
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

// TailGameLogs watches <dataDir>/mcp/game_logs.jsonl using fsnotify (with a
// periodic backstop for kqueue/rotation) and invokes onEntry for every complete
// JSONL entry appended until ctx is cancelled.
func TailGameLogs(ctx context.Context, dataDir string, onEntry func(GameLogEntry)) {
	mcpDir := filepath.Join(dataDir, "mcp")
	logPath := filepath.Join(mcpDir, gameLogsFile)

	var offset int64
	readNew := func() {
		b, err := os.ReadFile(logPath)
		if err != nil {
			return
		}
		// File was rotated or truncated; restart from offset 0.
		if int64(len(b)) < offset {
			offset = 0
		}
		chunk := b[offset:]
		if len(chunk) == 0 {
			return
		}

		// Only consume through the last newline so a torn final line is retried
		// on the next write rather than skipped forever.
		lastNL := bytes.LastIndexByte(chunk, '\n')
		if lastNL < 0 {
			return
		}
		complete := chunk[:lastNL+1]
		offset += int64(len(complete))

		entries, err := ParseGameLogs(complete)
		if err != nil {
			return
		}
		for _, e := range entries {
			onEntry(e)
		}
	}

	// Wait for mcpDir to exist before arming fsnotify.
	var watcher *fsnotify.Watcher
	for {
		if ctx.Err() != nil {
			return
		}
		if w, err := fsnotify.NewWatcher(); err == nil {
			if err := w.Add(mcpDir); err == nil {
				watcher = w
				break
			}
			_ = w.Close()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(tailBootstrapInterval):
		}
	}
	defer watcher.Close()

	// Drain anything written before the watch was armed.
	readNew()

	ticker := time.NewTicker(tailBackstopInterval)
	defer ticker.Stop()

	cleanLogPath := filepath.Clean(logPath)
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-watcher.Events:
			if !ok {
				return
			}
			if filepath.Clean(ev.Name) == cleanLogPath {
				readNew()
			}
		case <-ticker.C:
			readNew()
		case _, ok := <-watcher.Errors:
			if !ok {
				return
			}
		}
	}
}
