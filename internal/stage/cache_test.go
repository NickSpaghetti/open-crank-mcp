package stage

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSanitizeName(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"missile-command", "missile-command"},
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
		LastUsed:    now.Add(-2 * 24 * time.Hour),
	}); err != nil {
		t.Fatal(err)
	}

	listed, err := List(cacheRoot)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(listed) != 2 {
		t.Fatalf("len(List) = %d, want 2", len(listed))
	}

	res, err := Clean(cacheRoot, DefaultTTL, now)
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
}
