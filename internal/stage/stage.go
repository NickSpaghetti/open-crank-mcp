package stage

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/NickSpaghetti/open-crank-mcp/internal/build"
	"github.com/NickSpaghetti/open-crank-mcp/internal/harness"
	"github.com/NickSpaghetti/open-crank-mcp/internal/sdk"
	"github.com/NickSpaghetti/open-crank-mcp/internal/setup"
)

// Options configures Stage and Build.
type Options struct {
	// CacheRoot overrides DefaultCacheDir when non-empty.
	CacheRoot string
	// HarnessFS holds the embedded harness sources (normally opencrank.HarnessFS).
	HarnessFS fs.FS
	// Now overrides time.Now for deterministic tests.
	Now func() time.Time
}

// Result describes the outcome of staging a project.
type Result struct {
	Entry        Entry
	Language     setup.Language
	Injected     bool
	ManualSteps  []string
	FilesCopied  int
	FilesRemoved int
}

// BuildResult pairs the compiled build output with its staging metadata.
type BuildResult struct {
	build.BuildResult
	Stage Result
}

// AlreadyWired reports whether sourceDir already carries an explicit in-place
// harness, in which case staging skips injection and builds directly.
func AlreadyWired(sourceDir string, lang setup.Language) bool {
	switch lang {
	case setup.Lua, setup.Hybrid:
		_, err := os.Stat(filepath.Join(sourceDir, "Source", "mcp_harness.lua"))
		return err == nil
	case setup.C:
		if _, err := os.Stat(filepath.Join(sourceDir, "src", "mcp_harness.c")); err == nil {
			return true
		}
		b, err := os.ReadFile(filepath.Join(sourceDir, "CMakeLists.txt"))
		return err == nil && strings.Contains(string(b), "mcp_harness.c")
	default:
		return false
	}
}

func shouldSkipDir(name string) bool {
	switch name {
	case ".git", "build", ".open-crank", "node_modules":
		return true
	}
	return strings.HasSuffix(name, ".pdx")
}

func shouldSkipFile(name string) bool {
	return name == ".DS_Store"
}

func harnessFingerprint(harnessFS fs.FS, lang setup.Language) (string, error) {
	if harnessFS == nil {
		return "", fmt.Errorf("no harness sources available: server was built without them")
	}
	var name string
	switch lang {
	case setup.Lua, setup.Hybrid:
		name = path.Join("lua", "mcp_harness.lua")
	case setup.C:
		name = path.Join("c-harness", "mcp_harness.c")
	default:
		return "", fmt.Errorf("unknown language %q", lang)
	}
	return harness.FingerprintFor(harnessFS, name)
}

// Stage incrementally syncs sourceDir into ~/.cache/open-crank/<projectName>/<hash>/src
// and injects the embedded harness into the staged copy without modifying sourceDir.
//
// If sourceDir is already wired in-place, Stage returns Injected: false and
// leaves the cache untouched so Build can build sourceDir directly.
func Stage(sourceDir string, opts Options) (Result, error) {
	entry, err := EntryDir(opts.CacheRoot, sourceDir)
	if err != nil {
		return Result{}, err
	}

	lang, err := setup.DetectLanguage(entry.SourceDir)
	if err != nil {
		return Result{}, err
	}

	if AlreadyWired(entry.SourceDir, lang) {
		return Result{
			Entry:    entry,
			Language: lang,
			Injected: false,
		}, nil
	}

	fp, err := harnessFingerprint(opts.HarnessFS, lang)
	if err != nil {
		return Result{}, err
	}

	nowFn := opts.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	now := nowFn().UTC()

	prevMeta, prevErr := ReadMeta(entry.MetaPath)
	hasPrev := prevErr == nil && prevMeta.SourceDir == entry.SourceDir

	if err := os.MkdirAll(entry.SrcDir, 0o755); err != nil {
		return Result{}, fmt.Errorf("creating staging src dir %s: %w", entry.SrcDir, err)
	}

	currentFiles := make(map[string]FileStamp)
	filesCopied := 0

	err = filepath.WalkDir(entry.SourceDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if p == entry.SourceDir {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if shouldSkipDir(name) {
				return filepath.SkipDir
			}
			return nil
		}
		if shouldSkipFile(name) {
			return nil
		}

		// Stat follows file symlinks; skip non-regular targets (e.g. sockets/dirs).
		info, err := os.Stat(p)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}

		rel, err := filepath.Rel(entry.SourceDir, p)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		stamp := FileStamp{
			Size:            info.Size(),
			ModTimeUnixNano: info.ModTime().UnixNano(),
		}
		currentFiles[relSlash] = stamp

		dst := filepath.Join(entry.SrcDir, rel)
		if hasPrev {
			if prevStamp, ok := prevMeta.Files[relSlash]; ok && prevStamp == stamp {
				if _, statErr := os.Stat(dst); statErr == nil {
					return nil
				}
			}
		}

		if err := copyFile(p, dst, info.Mode().Perm()); err != nil {
			return err
		}
		filesCopied++
		return nil
	})
	if err != nil {
		return Result{}, fmt.Errorf("syncing %s into %s: %w", entry.SourceDir, entry.SrcDir, err)
	}

	filesRemoved := 0
	if hasPrev {
		for prevRel := range prevMeta.Files {
			if _, stillPresent := currentFiles[prevRel]; stillPresent {
				continue
			}
			dst := filepath.Join(entry.SrcDir, filepath.FromSlash(prevRel))
			if err := os.Remove(dst); err != nil && !os.IsNotExist(err) {
				return Result{}, fmt.Errorf("pruning %s: %w", dst, err)
			}
			filesRemoved++
		}
	}

	needsSetup := filesCopied > 0 ||
		filesRemoved > 0 ||
		!hasPrev ||
		!prevMeta.Injected ||
		prevMeta.Language != string(lang) ||
		prevMeta.HarnessFingerprint != fp

	manualSteps := prevMeta.ManualSteps
	if needsSetup {
		setupRes, err := setup.Setup(entry.SrcDir, lang, opts.HarnessFS)
		if err != nil {
			return Result{}, fmt.Errorf("injecting harness into staging dir: %w", err)
		}
		manualSteps = rewriteManualSteps(setupRes.ManualSteps, entry.SrcDir, entry.SourceDir)
	}

	meta := Meta{
		SourceDir:          entry.SourceDir,
		ProjectName:        entry.ProjectName,
		Language:           string(lang),
		Injected:           true,
		HarnessFingerprint: fp,
		ManualSteps:        manualSteps,
		LastUsed:           now,
		Files:              currentFiles,
	}
	if err := WriteMeta(entry.MetaPath, meta); err != nil {
		return Result{}, err
	}

	return Result{
		Entry:        entry,
		Language:     lang,
		Injected:     true,
		ManualSteps:  manualSteps,
		FilesCopied:  filesCopied,
		FilesRemoved: filesRemoved,
	}, nil
}

// Build stages sourceDir (unless already manually wired), builds it into a
// .pdx, and rewrites compiler/pdc paths in the output back to sourceDir.
func Build(sourceDir string, paths sdk.Paths, opts Options) (BuildResult, error) {
	staged, err := Stage(sourceDir, opts)
	if err != nil {
		return BuildResult{Stage: staged}, err
	}

	if !staged.Injected {
		res, buildErr := build.Build(staged.Entry.SourceDir, paths)
		return BuildResult{BuildResult: res, Stage: staged}, buildErr
	}

	res, buildErr := build.BuildWithOptions(staged.Entry.SrcDir, paths, build.BuildOptions{
		BuildDir: staged.Entry.BuildDir,
		PdxName:  staged.Entry.ProjectName,
	})
	res.Output = RewriteOutput(res.Output, staged.Entry.SrcDir, staged.Entry.SourceDir)
	return BuildResult{BuildResult: res, Stage: staged}, buildErr
}

// RewriteOutput replaces staged source paths in compiler/pdc output with the
// user's real source directory so diagnostics point to real files.
func RewriteOutput(output, stageSrcDir, realSourceDir string) string {
	if output == "" || stageSrcDir == "" || realSourceDir == "" {
		return output
	}
	out := strings.ReplaceAll(output, stageSrcDir, realSourceDir)
	slashStage := filepath.ToSlash(stageSrcDir)
	if slashStage != stageSrcDir {
		out = strings.ReplaceAll(out, slashStage, filepath.ToSlash(realSourceDir))
	}
	return out
}

func rewriteManualSteps(steps []string, stageSrcDir, realSourceDir string) []string {
	if len(steps) == 0 {
		return nil
	}
	out := make([]string, len(steps))
	for i, s := range steps {
		out[i] = RewriteOutput(s, stageSrcDir, realSourceDir)
	}
	return out
}

func copyFile(src, dst string, perm fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	if perm == 0 {
		perm = 0o644
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
