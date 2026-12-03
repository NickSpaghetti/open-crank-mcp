// Package daemon implements the persistent open-crank background server,
// NDJSON IPC protocol, and thin client with auto-start.
package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// EnvVarSocket overrides the IPC socket path for both daemon and clients.
const EnvVarSocket = "OPEN_CRANK_SOCKET"

// DefaultSocketPath returns the platform-appropriate Unix domain socket path.
func DefaultSocketPath() (string, error) {
	if override := strings.TrimSpace(os.Getenv(EnvVarSocket)); override != "" {
		return filepath.Clean(override), nil
	}

	switch runtime.GOOS {
	case "darwin":
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolving home directory: %w", err)
		}
		return filepath.Join(home, "Library", "Application Support", "open-crank", "server.sock"), nil
	case "windows":
		return filepath.Join(os.TempDir(), "open-crank-server.sock"), nil
	default:
		if xdg := strings.TrimSpace(os.Getenv("XDG_RUNTIME_DIR")); xdg != "" {
			return filepath.Join(xdg, "open-crank", "server.sock"), nil
		}
		return filepath.Join(os.TempDir(), "open-crank-"+strconv.Itoa(os.Getuid()), "server.sock"), nil
	}
}
