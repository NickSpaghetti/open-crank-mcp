package stage

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestSanitizeName(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"missile-command", "missile-command"},
		{"azAZ09", "azAZ09"},
		{"my_game_01", "my_game_01"},
		{"My Playdate Game!", "My_Playdate_Game"},
		{"...weird...name...", "weird___name"},
		{"   ", "project"},
		{"", "project"},
	}
	for _, tc := range tests {
		if got := SanitizeName(tc.in); got != tc.want {
			t.Errorf("SanitizeName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestEntryDirLayoutAndCollisionSafety(t *testing.T) {
	cacheRoot := t.TempDir()
	parentA := t.TempDir()
	parentB := t.TempDir()
	gameA := filepath.Join(parentA, "my game")
	gameB := filepath.Join(parentB, "my game")
	if err := os.MkdirAll(gameA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(gameB, 0o755); err != nil {
		t.Fatal(err)
	}

	entryA, err := EntryDir(cacheRoot, gameA)
	if err != nil {
		t.Fatalf("EntryDir(gameA): %v", err)
	}
	entryB, err := EntryDir(cacheRoot, gameB)
	if err != nil {
		t.Fatalf("EntryDir(gameB): %v", err)
	}

	if entryA.ProjectName != "my_game" {
		t.Errorf("ProjectName = %q, want %q", entryA.ProjectName, "my_game")
	}
	if len(entryA.Hash) != 16 {
		t.Errorf("len(Hash) = %d, want 16 (%q)", len(entryA.Hash), entryA.Hash)
	}
	if entryA.Hash == entryB.Hash {
		t.Errorf("distinct paths with same basename collided on hash %q", entryA.Hash)
	}

	wantRoot := filepath.Join(cacheRoot, "my_game", entryA.Hash)
	if entryA.Root != wantRoot {
		t.Errorf("Root = %q, want %q", entryA.Root, wantRoot)
	}
	if entryA.SrcDir != filepath.Join(wantRoot, "src") {
		t.Errorf("SrcDir = %q, want %q", entryA.SrcDir, filepath.Join(wantRoot, "src"))
	}
	if entryA.BuildDir != filepath.Join(wantRoot, "build") {
		t.Errorf("BuildDir = %q, want %q", entryA.BuildDir, filepath.Join(wantRoot, "build"))
	}
	if entryA.MetaPath != filepath.Join(wantRoot, "meta.json") {
		t.Errorf("MetaPath = %q, want %q", entryA.MetaPath, filepath.Join(wantRoot, "meta.json"))
	}
}

func TestDefaultCacheDirEnvOverride(t *testing.T) {
	want := filepath.Join(t.TempDir(), "custom-cache")
	t.Setenv(EnvVarCacheDir, want)

	got, err := DefaultCacheDir()
	if err != nil {
		t.Fatalf("DefaultCacheDir: %v", err)
	}
	if got != want {
		t.Errorf("DefaultCacheDir() = %q, want %q", got, want)
	}
}

func TestDefaultCacheDirXDGAndFallback(t *testing.T) {
	t.Setenv(EnvVarCacheDir, "")
	if runtime.GOOS != "windows" {
		xdg := filepath.Join(t.TempDir(), "xdg")
		t.Setenv("XDG_CACHE_HOME", xdg)

		got, err := DefaultCacheDir()
		if err != nil {
			t.Fatalf("DefaultCacheDir(XDG): %v", err)
		}
		if got != filepath.Join(xdg, "open-crank") {
			t.Errorf("DefaultCacheDir(XDG) = %q, want %q", got, filepath.Join(xdg, "open-crank"))
		}
	}

	t.Setenv("XDG_CACHE_HOME", "")
	got2, err := DefaultCacheDir()
	if err != nil {
		t.Fatalf("DefaultCacheDir(fallback): %v", err)
	}
	if filepath.Base(got2) != "open-crank" {
		t.Errorf("DefaultCacheDir(fallback) = %q, want .../open-crank", got2)
	}
}

func TestCanonicalPathAndListEdgeCases(t *testing.T) {
	if _, err := CanonicalPath("   "); err == nil {
		t.Error("CanonicalPath(blank) = nil, want error")
	}

	realDir := filepath.Join(t.TempDir(), "real-game")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(t.TempDir(), "link-game")
	if err := os.Symlink(realDir, linkDir); err == nil {
		gotReal, err1 := CanonicalPath(realDir)
		gotLink, err2 := CanonicalPath(linkDir)
		if err1 != nil || err2 != nil || gotReal != gotLink {
			t.Errorf("CanonicalPath(symlink) = %q (%v), want %q (%v)", gotLink, err2, gotReal, err1)
		}
	}

	// Nonexistent cache root returns empty non-nil slice.
	entries, err := List(filepath.Join(t.TempDir(), "missing"))
	if err != nil {
		t.Fatalf("List(missing): %v", err)
	}
	if entries == nil || len(entries) != 0 {
		t.Errorf("List(missing) = %#v, want empty slice", entries)
	}

	// Entry without meta.json falls back to directory mtime; stray files ignored.
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "stray.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	noMeta := filepath.Join(root, "proj", "abcdef0123456789")
	if err := os.MkdirAll(noMeta, 0o755); err != nil {
		t.Fatal(err)
	}
	entries, err = List(root)
	if err != nil {
		t.Fatalf("List(noMeta): %v", err)
	}
	if len(entries) != 1 || entries[0].ProjectName != "proj" || entries[0].LastUsed.IsZero() {
		t.Errorf("List(noMeta) = %+v", entries)
	}
}

func TestCleanTTLAndAll(t *testing.T) {
	cacheRoot := t.TempDir()
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

	oldEntry := filepath.Join(cacheRoot, "old-game", "1111111111111111")
	freshEntry := filepath.Join(cacheRoot, "fresh-game", "2222222222222222")

	if err := WriteMeta(filepath.Join(oldEntry, "meta.json"), Meta{
		SourceDir:   "/src/old-game",
		ProjectName: "old-game",
		Language:    "lua",
		LastUsed:    now.Add(-8 * 24 * time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	if err := WriteMeta(filepath.Join(freshEntry, "meta.json"), Meta{
		SourceDir:   "/src/fresh-game",
		ProjectName: "fresh-game",
		Language:    "c",
		LastUsed:    now.Add(1 * time.Hour),
	}); err != nil {
		t.Fatal(err)
	}

	listed, err := List(cacheRoot)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(listed) != 2 || listed[0].ProjectName != "fresh-game" || listed[1].ProjectName != "old-game" {
		t.Fatalf("List = %+v, want [fresh-game, old-game]", listed)
	}

	// Verify empty cacheRoot delegates to DefaultCacheDir.
	t.Setenv(EnvVarCacheDir, cacheRoot)
	if e, err := EntryDir("", "/tmp/demo"); err != nil || filepath.Dir(filepath.Dir(e.Root)) != cacheRoot {
		t.Fatalf("EntryDir(\"\") = %+v, %v", e, err)
	}
	if defListed, err := List(""); err != nil || len(defListed) != 2 {
		t.Fatalf("List(\"\") = %d, %v", len(defListed), err)
	}

	res, err := Clean("", DefaultTTL, now)
	if err != nil {
		t.Fatalf("Clean(DefaultTTL): %v", err)
	}
	if len(res.Removed) != 1 || res.Removed[0] != oldEntry {
		t.Errorf("Removed = %v, want [%s]", res.Removed, oldEntry)
	}
	if len(res.Kept) != 1 || res.Kept[0] != freshEntry {
		t.Errorf("Kept = %v, want [%s]", res.Kept, freshEntry)
	}
	// Empty <projectName> parent directory for old-game should be pruned too.
	if _, err := os.Stat(filepath.Join(cacheRoot, "old-game")); !os.IsNotExist(err) {
		t.Errorf("empty parent dir old-game still exists: err=%v", err)
	}
	if _, err := os.Stat(freshEntry); err != nil {
		t.Errorf("freshEntry should still exist: %v", err)
	}

	// Clean with maxAge <= 0 removes everything remaining.
	resAll, err := Clean(cacheRoot, 0, now)
	if err != nil {
		t.Fatalf("Clean(0): %v", err)
	}
	if len(resAll.Removed) != 1 || resAll.Removed[0] != freshEntry {
		t.Errorf("Clean(0) Removed = %v, want [%s]", resAll.Removed, freshEntry)
	}
	if len(resAll.Kept) != 0 {
		t.Errorf("Clean(0) Kept = %v, want empty", resAll.Kept)
	}

	// Clean with zero now uses time.Now() and removes an ancient entry.
	ancient := filepath.Join(cacheRoot, "ancient-game", "3333333333333333")
	if err := WriteMeta(filepath.Join(ancient, "meta.json"), Meta{
		SourceDir:   "/src/ancient",
		ProjectName: "ancient-game",
		Language:    "lua",
		LastUsed:    time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatal(err)
	}
	resZeroNow, err := Clean(cacheRoot, DefaultTTL, time.Time{})
	if err != nil || len(resZeroNow.Removed) != 1 || resZeroNow.Removed[0] != ancient {
		t.Fatalf("Clean(zero now) = %+v, %v; want [%s]", resZeroNow, err, ancient)
	}

	// copyFile with perm == 0 defaults to 0o644.
	srcFile := filepath.Join(t.TempDir(), "in.txt")
	dstFile := filepath.Join(t.TempDir(), "out.txt")
	if err := os.WriteFile(srcFile, []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := copyFile(srcFile, dstFile, 0); err != nil {
		t.Fatalf("copyFile(perm=0): %v", err)
	}
	if st, err := os.Stat(dstFile); err != nil || st.Mode().Perm()&0o600 != 0o600 {
		t.Fatalf("copyFile(perm=0) mode = %v, err = %v", st.Mode(), err)
	}
}
