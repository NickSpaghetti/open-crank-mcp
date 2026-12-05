package contracttest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	opencrank "github.com/NickSpaghetti/open-crank-mcp"
	"github.com/NickSpaghetti/open-crank-mcp/internal/setup"
	"github.com/NickSpaghetti/open-crank-mcp/internal/stage"
)

// TestStageContract verifies Phase 1 end-to-end against the real Playdate SDK
// and Simulator: zero-touch Lua, C, and Hybrid builds, incremental rebuilds,
// and compiler error path rewriting.
func TestStageContract(t *testing.T) {
	if os.Getenv("OPEN_CRANK_SDK_CONTRACT") == "" {
		t.Skip("OPEN_CRANK_SDK_CONTRACT not set - run `make sdk-contract-check` (container) or `make sdk-contract-check-native` (host SDK)")
	}
	paths := contractSDK(t)
	startDisplay(t, ":98")

	t.Run("LuaZeroTouch", func(t *testing.T) {
		cacheRoot := t.TempDir()
		dir := filepath.Join(t.TempDir(), "stage-lua")
		writeFile(t, filepath.Join(dir, "Source", "pdxinfo"), luaSetupFixturePdxinfo)
		writeFile(t, filepath.Join(dir, "Source", "main.lua"), luaSetupFixtureMain)

		res, err := stage.Build(dir, paths, stage.Options{
			CacheRoot: cacheRoot,
			HarnessFS: opencrank.HarnessFS,
		})
		if err != nil {
			t.Fatalf("stage.Build(Lua): %v\n%s", err, res.Output)
		}
		if !res.Stage.Injected {
			t.Fatal("Stage.Injected = false, want true")
		}
		if res.Stage.Language != setup.Lua {
			t.Errorf("Language = %q, want %q", res.Stage.Language, setup.Lua)
		}

		// Real sourceDir must stay untouched.
		gotMain, err := os.ReadFile(filepath.Join(dir, "Source", "main.lua"))
		if err != nil {
			t.Fatal(err)
		}
		if string(gotMain) != luaSetupFixtureMain {
			t.Fatalf("real Source/main.lua was modified")
		}
		if _, err := os.Stat(filepath.Join(dir, "Source", "mcp_harness.lua")); !os.IsNotExist(err) {
			t.Fatalf("mcp_harness.lua leaked into real sourceDir")
		}

		runAndConfirmHarnessReachable(t, paths, res.PdxPath, "dev.setupcontract.lua")
	})

	t.Run("CZeroTouchAndIncremental", func(t *testing.T) {
		cacheRoot := t.TempDir()
		dir := filepath.Join(t.TempDir(), "stage-c")
		writeFile(t, filepath.Join(dir, "CMakeLists.txt"), cSetupFixtureCMakeLists)
		writeFile(t, filepath.Join(dir, "Source", "pdxinfo"), cSetupFixturePdxinfo)
		writeFile(t, filepath.Join(dir, "src", "main.c"), cSetupFixtureMain)

		opts := stage.Options{
			CacheRoot: cacheRoot,
			HarnessFS: opencrank.HarnessFS,
		}
		res1, err := stage.Build(dir, paths, opts)
		if err != nil {
			t.Fatalf("stage.Build(C) #1: %v\n%s", err, res1.Output)
		}
		if !res1.Stage.Injected {
			t.Fatal("Stage.Injected = false, want true")
		}
		if len(res1.Stage.ManualSteps) != 0 {
			t.Fatalf("unexpected ManualSteps: %v", res1.Stage.ManualSteps)
		}

		// Real sourceDir must stay completely untouched.
		gotMain, err := os.ReadFile(filepath.Join(dir, "src", "main.c"))
		if err != nil {
			t.Fatal(err)
		}
		if string(gotMain) != cSetupFixtureMain {
			t.Fatalf("real src/main.c was modified")
		}
		if _, err := os.Stat(filepath.Join(dir, "src", "mcp_harness.c")); !os.IsNotExist(err) {
			t.Fatalf("mcp_harness.c leaked into real sourceDir")
		}
		if _, err := os.Stat(filepath.Join(dir, "build")); !os.IsNotExist(err) {
			t.Fatalf("build/ leaked into real sourceDir")
		}

		runAndConfirmHarnessReachable(t, paths, res1.PdxPath, "dev.setupcontract.c")

		// Second build with no edits should copy 0 files and reuse warm CMake cache.
		res2, err := stage.Build(dir, paths, opts)
		if err != nil {
			t.Fatalf("stage.Build(C) #2: %v\n%s", err, res2.Output)
		}
		if res2.Stage.FilesCopied != 0 {
			t.Errorf("second C build copied %d files, want 0", res2.Stage.FilesCopied)
		}
	})

	t.Run("HybridZeroTouch", func(t *testing.T) {
		cacheRoot := t.TempDir()
		dir := filepath.Join(t.TempDir(), "stage-hybrid")
		writeFile(t, filepath.Join(dir, "CMakeLists.txt"), cSetupFixtureCMakeLists)
		writeFile(t, filepath.Join(dir, "Source", "pdxinfo"), "name=StageHybrid\nauthor=test\ndescription=test\nbundleID=dev.stagecontract.hybrid\nversion=1.0\nbuildNumber=1\n")
		writeFile(t, filepath.Join(dir, "Source", "main.lua"), luaSetupFixtureMain)
		writeFile(t, filepath.Join(dir, "src", "main.c"), "#include \"pd_api.h\"\nint eventHandler(PlaydateAPI* pd, PDSystemEvent event, uint32_t arg) { (void)pd; (void)event; (void)arg; return 0; }\n")

		res, err := stage.Build(dir, paths, stage.Options{
			CacheRoot: cacheRoot,
			HarnessFS: opencrank.HarnessFS,
		})
		if err != nil {
			t.Fatalf("stage.Build(Hybrid): %v\n%s", err, res.Output)
		}
		if !res.Stage.Injected {
			t.Fatal("Stage.Injected = false, want true")
		}
		if res.Stage.Language != setup.Hybrid {
			t.Errorf("Language = %q, want %q", res.Stage.Language, setup.Hybrid)
		}
		if _, err := os.Stat(filepath.Join(dir, "Source", "mcp_harness.lua")); !os.IsNotExist(err) {
			t.Fatalf("mcp_harness.lua leaked into real hybrid sourceDir")
		}

		runAndConfirmHarnessReachable(t, paths, res.PdxPath, "dev.stagecontract.hybrid")
	})

	t.Run("CompilerErrorRewritesPath", func(t *testing.T) {
		cacheRoot := t.TempDir()
		dir := filepath.Join(t.TempDir(), "stage-c-err")
		writeFile(t, filepath.Join(dir, "CMakeLists.txt"), cSetupFixtureCMakeLists)
		writeFile(t, filepath.Join(dir, "Source", "pdxinfo"), cSetupFixturePdxinfo)
		writeFile(t, filepath.Join(dir, "src", "main.c"), cSetupFixtureMain+"\nint broken = undeclared_symbol_xyz;\n")

		res, err := stage.Build(dir, paths, stage.Options{
			CacheRoot: cacheRoot,
			HarnessFS: opencrank.HarnessFS,
		})
		if err == nil {
			t.Fatalf("expected compile error, got nil")
		}
		if strings.Contains(res.Output, res.Stage.Entry.SrcDir) {
			t.Errorf("compiler output still leaks staged path %s:\n%s", res.Stage.Entry.SrcDir, res.Output)
		}
		if !strings.Contains(res.Output, res.Stage.Entry.SourceDir) {
			t.Errorf("compiler output does not mention real sourceDir %s:\n%s", res.Stage.Entry.SourceDir, res.Output)
		}
	})
}
