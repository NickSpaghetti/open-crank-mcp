package stage_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	opencrank "github.com/NickSpaghetti/open-crank-mcp"
	"github.com/NickSpaghetti/open-crank-mcp/internal/setup"
	"github.com/NickSpaghetti/open-crank-mcp/internal/stage"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestStageLuaZeroTouchAndIncremental(t *testing.T) {
	cacheRoot := t.TempDir()
	gameDir := filepath.Join(t.TempDir(), "lua-game")

	origMain := "function playdate.update()\nend\n"
	writeFile(t, filepath.Join(gameDir, "Source", "main.lua"), origMain)
	writeFile(t, filepath.Join(gameDir, "Source", "helper.lua"), "return 1\n")
	writeFile(t, filepath.Join(gameDir, ".git", "HEAD"), "ref: refs/heads/main\n")
	writeFile(t, filepath.Join(gameDir, "old.pdx", "pdxinfo"), "name=old\n")

	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	opts := stage.Options{
		CacheRoot: cacheRoot,
		HarnessFS: opencrank.HarnessFS,
		Now:       func() time.Time { return now },
	}

	res1, err := stage.Stage(gameDir, opts)
	if err != nil {
		t.Fatalf("Stage 1: %v", err)
	}
	if !res1.Injected {
		t.Fatal("Stage 1 Injected = false, want true")
	}
	if res1.Language != setup.Lua {
		t.Errorf("Language = %q, want %q", res1.Language, setup.Lua)
	}
	if res1.FilesCopied != 2 {
		t.Errorf("FilesCopied = %d, want 2", res1.FilesCopied)
	}

	// Real sourceDir must be completely untouched.
	gotRealMain, err := os.ReadFile(filepath.Join(gameDir, "Source", "main.lua"))
	if err != nil {
		t.Fatal(err)
	}
	if string(gotRealMain) != origMain {
		t.Errorf("real Source/main.lua was modified: %q", string(gotRealMain))
	}
	if _, err := os.Stat(filepath.Join(gameDir, "Source", "mcp_harness.lua")); !os.IsNotExist(err) {
		t.Errorf("mcp_harness.lua leaked into real sourceDir")
	}

	// Staged src/ must have injected harness and patched main.lua, without .git or .pdx.
	if _, err := os.Stat(filepath.Join(res1.Entry.SrcDir, "Source", "mcp_harness.lua")); err != nil {
		t.Errorf("staged mcp_harness.lua missing: %v", err)
	}
	stagedMainBytes, err := os.ReadFile(filepath.Join(res1.Entry.SrcDir, "Source", "main.lua"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(stagedMainBytes), `import "mcp_harness"`) {
		t.Errorf("staged main.lua missing import: %q", string(stagedMainBytes))
	}
	if _, err := os.Stat(filepath.Join(res1.Entry.SrcDir, ".git")); !os.IsNotExist(err) {
		t.Errorf(".git should not be synced into staging")
	}
	if _, err := os.Stat(filepath.Join(res1.Entry.SrcDir, "old.pdx")); !os.IsNotExist(err) {
		t.Errorf("*.pdx should not be synced into staging")
	}

	// Second stage with no edits: 0 files copied, patched main.lua keeps its mtime.
	stagedMainInfo1, err := os.Stat(filepath.Join(res1.Entry.SrcDir, "Source", "main.lua"))
	if err != nil {
		t.Fatal(err)
	}
	res2, err := stage.Stage(gameDir, opts)
	if err != nil {
		t.Fatalf("Stage 2: %v", err)
	}
	if res2.FilesCopied != 0 || res2.FilesRemoved != 0 {
		t.Errorf("Stage 2 copied=%d removed=%d, want 0/0", res2.FilesCopied, res2.FilesRemoved)
	}
	stagedMainInfo2, err := os.Stat(filepath.Join(res2.Entry.SrcDir, "Source", "main.lua"))
	if err != nil {
		t.Fatal(err)
	}
	if !stagedMainInfo1.ModTime().Equal(stagedMainInfo2.ModTime()) {
		t.Errorf("untouched staged main.lua mtime changed: %v -> %v", stagedMainInfo1.ModTime(), stagedMainInfo2.ModTime())
	}

	// Delete helper.lua from real sourceDir -> pruned from staging, harness kept.
	if err := os.Remove(filepath.Join(gameDir, "Source", "helper.lua")); err != nil {
		t.Fatal(err)
	}
	res3, err := stage.Stage(gameDir, opts)
	if err != nil {
		t.Fatalf("Stage 3: %v", err)
	}
	if res3.FilesRemoved != 1 {
		t.Errorf("Stage 3 FilesRemoved = %d, want 1", res3.FilesRemoved)
	}
	if _, err := os.Stat(filepath.Join(res3.Entry.SrcDir, "Source", "helper.lua")); !os.IsNotExist(err) {
		t.Errorf("deleted helper.lua still present in staging")
	}
	if _, err := os.Stat(filepath.Join(res3.Entry.SrcDir, "Source", "mcp_harness.lua")); err != nil {
		t.Errorf("injected mcp_harness.lua was wrongly pruned: %v", err)
	}
}

func TestStageCZeroTouchLeavesRealSourceUnmodified(t *testing.T) {
	cacheRoot := t.TempDir()
	gameDir := filepath.Join(t.TempDir(), "c-game")

	origCMake := `cmake_minimum_required(VERSION 3.14)
set(PLAYDATE_GAME_NAME c_game)
add_library(${PLAYDATE_GAME_NAME} SHARED src/main.c)
`
	origMainC := `#include "pd_api.h"

static PlaydateAPI* pd = NULL;

static int update(void* userdata) {
    PDButtons current;
    pd->system->getButtonState(&current, NULL, NULL);
    return 1;
}

int eventHandler(PlaydateAPI* playdate, PDSystemEvent event, uint32_t arg) {
    if (event == kEventInit) {
        pd = playdate;
        pd->system->setUpdateCallback(update, pd);
    }
    return 0;
}
`
	writeFile(t, filepath.Join(gameDir, "CMakeLists.txt"), origCMake)
	writeFile(t, filepath.Join(gameDir, "src", "main.c"), origMainC)

	res, err := stage.Stage(gameDir, stage.Options{
		CacheRoot: cacheRoot,
		HarnessFS: opencrank.HarnessFS,
	})
	if err != nil {
		t.Fatalf("Stage C: %v", err)
	}
	if !res.Injected {
		t.Fatal("Injected = false, want true")
	}
	if res.Language != setup.C {
		t.Errorf("Language = %q, want %q", res.Language, setup.C)
	}
	if len(res.ManualSteps) != 0 {
		t.Errorf("unexpected ManualSteps: %v", res.ManualSteps)
	}

	// Real src/main.c must NOT have mcp_get_button_state rewritten into it.
	realMainC, err := os.ReadFile(filepath.Join(gameDir, "src", "main.c"))
	if err != nil {
		t.Fatal(err)
	}
	if string(realMainC) != origMainC {
		t.Errorf("real src/main.c was mutated!")
	}

	// Staged src/main.c MUST have the harness rewrite.
	stagedMainC, err := os.ReadFile(filepath.Join(res.Entry.SrcDir, "src", "main.c"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(stagedMainC), "mcp_get_button_state(") {
		t.Errorf("staged src/main.c missing mcp_get_button_state rewrite:\n%s", string(stagedMainC))
	}
	if _, err := os.Stat(filepath.Join(res.Entry.SrcDir, "src", "mcp_harness.c")); err != nil {
		t.Errorf("staged src/mcp_harness.c missing: %v", err)
	}
}

func TestStageSkipsAlreadyWiredProject(t *testing.T) {
	cacheRoot := t.TempDir()
	gameDir := filepath.Join(t.TempDir(), "wired-lua")
	writeFile(t, filepath.Join(gameDir, "Source", "main.lua"), "import \"mcp_harness\"\n")
	writeFile(t, filepath.Join(gameDir, "Source", "mcp_harness.lua"), "-- manual copy\n")

	res, err := stage.Stage(gameDir, stage.Options{
		CacheRoot: cacheRoot,
		HarnessFS: opencrank.HarnessFS,
	})
	if err != nil {
		t.Fatalf("Stage: %v", err)
	}
	if res.Injected {
		t.Errorf("Injected = true for already-wired project, want false")
	}
}

func TestRewriteOutput(t *testing.T) {
	stageSrc := "/home/user/.cache/open-crank/my-game/0123456789abcdef/src"
	realSrc := "/home/user/projects/my-game"
	in := stageSrc + "/src/main.c:42:5: error: undeclared identifier\n"
	got := stage.RewriteOutput(in, stageSrc, realSrc)
	want := realSrc + "/src/main.c:42:5: error: undeclared identifier\n"
	if got != want {
		t.Errorf("RewriteOutput = %q, want %q", got, want)
	}
}
