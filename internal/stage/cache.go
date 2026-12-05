// Package stage manages zero-touch build-time staging and harness injection
// under ~/.cache/open-crank/<projectName>/<hash>.
package stage

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

// EnvVarCacheDir overrides the root directory used for staged builds.
const EnvVarCacheDir = "OPEN_CRANK_CACHE_DIR"

// DefaultTTL is how long an unused cache entry is kept before TTL cleanup
// considers it expired.
const DefaultTTL = 7 * 24 * time.Hour

// Entry describes the on-disk layout for one staged project.
type Entry struct {
	Root        string // <cacheRoot>/<projectName>/<hash>
	SrcDir      string // <Root>/src
	BuildDir    string // <Root>/build
	MetaPath    string // <Root>/meta.json
	SourceDir   string // canonical absolute path of the real project
	ProjectName string
	Hash        string
}

// FileStamp records a source file's size and modification time at last sync so
// untouched files keep their staged mtime (preserving incremental CMake builds).
type FileStamp struct {
	Size            int64 `json:"size"`
	ModTimeUnixNano int64 `json:"mod_time_unix_nano"`
}

// Meta is persisted at <entry>/meta.json for incremental sync and TTL pruning.
type Meta struct {
	SourceDir          string               `json:"source_dir"`
	ProjectName        string               `json:"project_name"`
	Language           string               `json:"language"`
	Injected           bool                 `json:"injected"`
	HarnessFingerprint string               `json:"harness_fingerprint,omitempty"`
	ManualSteps        []string             `json:"manual_steps,omitempty"`
	LastUsed           time.Time            `json:"last_used"`
	Files              map[string]FileStamp `json:"files,omitempty"`
}

// CacheEntryInfo summarizes one entry on disk for listing and cleanup.
type CacheEntryInfo struct {
	Path        string    `json:"path"`
	ProjectName string    `json:"project_name"`
	Hash        string    `json:"hash"`
	SourceDir   string    `json:"source_dir,omitempty"`
	Language    string    `json:"language,omitempty"`
	LastUsed    time.Time `json:"last_used"`
}

// CleanResult reports what Clean removed and kept.
type CleanResult struct {
	Removed []string `json:"removed,omitempty"`
	Kept    []string `json:"kept,omitempty"`
}

// DefaultCacheDir returns the cache root: OPEN_CRANK_CACHE_DIR if set,
// %LocalAppData%\open-crank on Windows, or $XDG_CACHE_HOME/open-crank
// (falling back to ~/.cache/open-crank) on Unix.
func DefaultCacheDir() (string, error) {
	if override := strings.TrimSpace(os.Getenv(EnvVarCacheDir)); override != "" {
		return filepath.Clean(override), nil
	}
	if runtime.GOOS == "windows" {
		if base, err := os.UserCacheDir(); err == nil && base != "" {
			return filepath.Join(base, "open-crank"), nil
		}
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_CACHE_HOME")); xdg != "" {
		return filepath.Join(xdg, "open-crank"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolving home directory for cache: %w", err)
	}
	return filepath.Join(home, ".cache", "open-crank"), nil
}

// SanitizeName converts a directory basename into a path-safe identifier for
// cmake and pdc (ASCII letters, digits, '-' and '_').
func SanitizeName(name string) string {
	var b strings.Builder
	b.Grow(len(name))
	for i := 0; i < len(name); i++ {
		c := name[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			b.WriteByte(c)
		} else {
			b.WriteByte('_')
		}
	}
	cleaned := strings.Trim(b.String(), "_")
	if cleaned == "" {
		return "project"
	}
	return cleaned
}

// CanonicalPath returns an absolute, cleaned, symlink-resolved path when
// possible so two spellings of the same project share one cache entry.
func CanonicalPath(dir string) (string, error) {
	if strings.TrimSpace(dir) == "" {
		return "", errors.New("source_dir must not be empty")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("resolving %s: %w", dir, err)
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	return filepath.Clean(abs), nil
}

// PathHash returns a 16-hex-character SHA-256 prefix of canonicalPath.
func PathHash(canonicalPath string) string {
	sum := sha256.Sum256([]byte(canonicalPath))
	return hex.EncodeToString(sum[:8])
}

// EntryDir computes the cache layout for sourceDir without creating it.
func EntryDir(cacheRoot, sourceDir string) (Entry, error) {
	if cacheRoot == "" {
		var err error
		cacheRoot, err = DefaultCacheDir()
		if err != nil {
			return Entry{}, err
		}
	}
	canonical, err := CanonicalPath(sourceDir)
	if err != nil {
		return Entry{}, err
	}
	projectName := SanitizeName(filepath.Base(canonical))
	hash := PathHash(canonical)
	root := filepath.Join(cacheRoot, projectName, hash)
	return Entry{
		Root:        root,
		SrcDir:      filepath.Join(root, "src"),
		BuildDir:    filepath.Join(root, "build"),
		MetaPath:    filepath.Join(root, "meta.json"),
		SourceDir:   canonical,
		ProjectName: projectName,
		Hash:        hash,
	}, nil
}

// ReadMeta reads a cache entry's meta.json.
func ReadMeta(path string) (Meta, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Meta{}, err
	}
	var m Meta
	if err := json.Unmarshal(b, &m); err != nil {
		return Meta{}, fmt.Errorf("parsing %s: %w", path, err)
	}
	return m, nil
}

// WriteMeta writes a cache entry's meta.json.
func WriteMeta(path string, meta Meta) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("creating meta directory: %w", err)
	}
	b, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling meta: %w", err)
	}
	b = append(b, '\n')
	if err := os.WriteFile(path, b, 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}

// List enumerates cache entries under cacheRoot (<projectName>/<hash>).
func List(cacheRoot string) ([]CacheEntryInfo, error) {
	if cacheRoot == "" {
		var err error
		cacheRoot, err = DefaultCacheDir()
		if err != nil {
			return nil, err
		}
	}
	projects, err := os.ReadDir(cacheRoot)
	if os.IsNotExist(err) {
		return []CacheEntryInfo{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading cache dir %s: %w", cacheRoot, err)
	}

	out := []CacheEntryInfo{}
	for _, proj := range projects {
		if !proj.IsDir() {
			continue
		}
		projDir := filepath.Join(cacheRoot, proj.Name())
		hashes, err := os.ReadDir(projDir)
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", projDir, err)
		}
		for _, h := range hashes {
			if !h.IsDir() {
				continue
			}
			entryPath := filepath.Join(projDir, h.Name())
			info := CacheEntryInfo{
				Path:        entryPath,
				ProjectName: proj.Name(),
				Hash:        h.Name(),
			}
			if meta, err := ReadMeta(filepath.Join(entryPath, "meta.json")); err == nil {
				info.SourceDir = meta.SourceDir
				info.Language = meta.Language
				info.LastUsed = meta.LastUsed
			} else if st, statErr := os.Stat(entryPath); statErr == nil {
				info.LastUsed = st.ModTime().UTC()
			}
			out = append(out, info)
		}
	}

	sort.Slice(out, func(i, j int) bool {
		return out[i].Path < out[j].Path
	})
	return out, nil
}

// Clean removes staged cache entries under cacheRoot. When maxAge <= 0, all
// entries are removed. When maxAge > 0, entries whose LastUsed is older than
// now.Add(-maxAge) are removed. Empty <projectName> parent directories are
// removed afterward.
func Clean(cacheRoot string, maxAge time.Duration, now time.Time) (CleanResult, error) {
	if cacheRoot == "" {
		var err error
		cacheRoot, err = DefaultCacheDir()
		if err != nil {
			return CleanResult{}, err
		}
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}

	entries, err := List(cacheRoot)
	if err != nil {
		return CleanResult{}, err
	}

	var res CleanResult
	cutoff := now.Add(-maxAge)
	touchedParents := make(map[string]struct{})

	for _, entry := range entries {
		expired := maxAge <= 0 || entry.LastUsed.Before(cutoff)
		if !expired {
			res.Kept = append(res.Kept, entry.Path)
			continue
		}
		if err := os.RemoveAll(entry.Path); err != nil {
			return res, fmt.Errorf("removing %s: %w", entry.Path, err)
		}
		res.Removed = append(res.Removed, entry.Path)
		touchedParents[filepath.Dir(entry.Path)] = struct{}{}
	}

	for parent := range touchedParents {
		remaining, err := os.ReadDir(parent)
		if err == nil && len(remaining) == 0 {
			_ = os.Remove(parent)
		}
	}

	return res, nil
}
