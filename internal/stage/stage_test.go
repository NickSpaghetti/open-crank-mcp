package stage_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	opencrank "github.com/NickSpaghetti/open-crank-mcp"
	"github.com/NickSpaghetti/open-crank-mcp/internal/sdk"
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

	// Modify main.lua in real sourceDir -> synced and re-patched with import.
	editedMain := "-- edited\nfunction playdate.update()\nend\n"
	writeFile(t, filepath.Join(gameDir, "Source", "main.lua"), editedMain)
	resEdit, err := stage.Stage(gameDir, opts)
	if err != nil {
		t.Fatalf("Stage (after edit): %v", err)
	}
	if resEdit.FilesCopied != 1 {
		t.Errorf("Stage (after edit) FilesCopied = %d, want 1", resEdit.FilesCopied)
	}
	editedStagedBytes, err := os.ReadFile(filepath.Join(resEdit.Entry.SrcDir, "Source", "main.lua"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(editedStagedBytes), "-- edited") || !strings.Contains(string(editedStagedBytes), `import "mcp_harness"`) {
		t.Errorf("edited staged main.lua missing edit or harness import: %q", string(editedStagedBytes))
	}

	// Delete helper.lua from real sourceDir -> pruned from staging, triggers re-setup.
	if err := os.Remove(filepath.Join(gameDir, "Source", "helper.lua")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(resEdit.Entry.SrcDir, "Source", "mcp_harness.lua")); err != nil {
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
		t.Errorf("mcp_harness.lua was not re-injected after file removal: %v", err)
	}

	// Simulate language change in meta.json -> triggers re-injection.
	mLang, err := stage.ReadMeta(res3.Entry.MetaPath)
	if err != nil {
		t.Fatal(err)
	}
	mLang.Language = "c"
	if err := stage.WriteMeta(res3.Entry.MetaPath, mLang); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(res3.Entry.SrcDir, "Source", "mcp_harness.lua")); err != nil {
		t.Fatal(err)
	}
	if _, err := stage.Stage(gameDir, opts); err != nil {
		t.Fatalf("Stage (language change): %v", err)
	}
	if _, err := os.Stat(filepath.Join(res3.Entry.SrcDir, "Source", "mcp_harness.lua")); err != nil {
		t.Errorf("mcp_harness.lua was not re-injected after language change: %v", err)
	}

	// Simulate harness upgrade (fingerprint changed in meta.json) -> triggers re-injection.
	m, err := stage.ReadMeta(res3.Entry.MetaPath)
	if err != nil {
		t.Fatal(err)
	}
	origFP := m.HarnessFingerprint
	m.HarnessFingerprint = "stale-fp"
	if err := stage.WriteMeta(res3.Entry.MetaPath, m); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(res3.Entry.SrcDir, "Source", "mcp_harness.lua")); err != nil {
		t.Fatal(err)
	}
	if _, err := stage.Stage(gameDir, opts); err != nil {
		t.Fatalf("Stage 4 (fingerprint drift): %v", err)
	}
	if _, err := os.Stat(filepath.Join(res3.Entry.SrcDir, "Source", "mcp_harness.lua")); err != nil {
		t.Errorf("mcp_harness.lua was not re-injected after fingerprint drift: %v", err)
	}
	m2, err := stage.ReadMeta(res3.Entry.MetaPath)
	if err != nil || m2.HarnessFingerprint != origFP {
		t.Errorf("fingerprint = %q, want %q", m2.HarnessFingerprint, origFP)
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
	if got := stage.RewriteOutput("", stageSrc, realSrc); got != "" {
		t.Errorf("RewriteOutput(empty) = %q, want empty", got)
	}
}

func TestAlreadyWiredCAndUnknown(t *testing.T) {
	dir := t.TempDir()
	if stage.AlreadyWired(dir, setup.C) {
		t.Error("empty dir reported AlreadyWired(C) = true")
	}
	writeFile(t, filepath.Join(dir, "CMakeLists.txt"), "add_library(g SHARED src/mcp_harness.c)\n")
	if !stage.AlreadyWired(dir, setup.C) {
		t.Error("CMakeLists with mcp_harness.c reported AlreadyWired(C) = false")
	}

	dir2 := t.TempDir()
	writeFile(t, filepath.Join(dir2, "src", "mcp_harness.c"), "// harness\n")
	if !stage.AlreadyWired(dir2, setup.C) {
		t.Error("dir with src/mcp_harness.c reported AlreadyWired(C) = false")
	}
	if stage.AlreadyWired(dir2, setup.Language("unknown")) {
		t.Error("unknown language reported AlreadyWired = true")
	}
}

func TestStageManualStepsRewrittenAndNilHarnessErrors(t *testing.T) {
	cacheRoot := t.TempDir()
	gameDir := filepath.Join(t.TempDir(), "custom-c")
	writeFile(t, filepath.Join(gameDir, "CMakeLists.txt"), "project(custom)\n")
	writeFile(t, filepath.Join(gameDir, ".DS_Store"), "junk")

	if _, err := stage.Stage(gameDir, stage.Options{CacheRoot: cacheRoot}); err == nil {
		t.Fatal("Stage with nil HarnessFS succeeded, want error")
	}

	res, err := stage.Stage(gameDir, stage.Options{
		CacheRoot: cacheRoot,
		HarnessFS: opencrank.HarnessFS,
	})
	if err != nil {
		t.Fatalf("Stage(custom-c): %v", err)
	}
	if len(res.ManualSteps) == 0 {
		t.Fatal("expected ManualSteps for custom CMakeLists with no eventHandler")
	}
	for _, step := range res.ManualSteps {
		if strings.Contains(step, res.Entry.SrcDir) {
			t.Errorf("manual step leaked staged path: %s", step)
		}
		if !strings.Contains(step, res.Entry.SourceDir) {
			t.Errorf("manual step missing real source path: %s", step)
		}
	}
}

func TestStageBuildWithFakePDC(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh-backed fake pdc fixture runs on Unix only")
	}
	fakePDC := filepath.Join(t.TempDir(), "pdc")
	script := "#!/bin/sh\necho \"$3:1: warning: test\" >&2\nmkdir -p \"$4\"\n"
	if err := os.WriteFile(fakePDC, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	paths := sdk.Paths{Root: t.TempDir(), PDC: fakePDC}

	// Unwired Lua game -> staged build + rewritten output.
	cacheRoot := t.TempDir()
	gameDir := filepath.Join(t.TempDir(), "fake-lua")
	writeFile(t, filepath.Join(gameDir, "Source", "main.lua"), "function playdate.update() end\n")

	res, err := stage.Build(gameDir, paths, stage.Options{
		CacheRoot: cacheRoot,
		HarnessFS: opencrank.HarnessFS,
	})
	if err != nil {
		t.Fatalf("stage.Build(unwired): %v\n%s", err, res.Output)
	}
	if !res.Stage.Injected {
		t.Error("expected Stage.Injected = true")
	}
	if strings.Contains(res.Output, res.Stage.Entry.SrcDir) {
		t.Errorf("output leaked staged path: %s", res.Output)
	}
	if !strings.Contains(res.Output, res.Stage.Entry.SourceDir) {
		t.Errorf("output missing real path: %s", res.Output)
	}

	// Already-wired Lua game -> builds directly without injection.
	wiredDir := filepath.Join(t.TempDir(), "wired-lua")
	writeFile(t, filepath.Join(wiredDir, "Source", "main.lua"), "import \"mcp_harness\"\n")
	writeFile(t, filepath.Join(wiredDir, "Source", "mcp_harness.lua"), "-- wired\n")

	res2, err := stage.Build(wiredDir, paths, stage.Options{
		CacheRoot: cacheRoot,
		HarnessFS: opencrank.HarnessFS,
	})
	if err != nil {
		t.Fatalf("stage.Build(wired): %v\n%s", err, res2.Output)
	}
	if res2.Stage.Injected {
		t.Error("expected Stage.Injected = false for wired project")
	}
}
