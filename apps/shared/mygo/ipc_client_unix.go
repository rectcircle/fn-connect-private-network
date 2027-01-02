//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"runtime"
)

func defaultPlatformSocketPath() string {
	home, _ := os.UserHomeDir()
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Application Support", "FnCPN", "run", "client.sock")
	}
	if runtimeDir := os.Getenv("XDG_RUNTIME_DIR"); runtimeDir != "" {
		return filepath.Join(runtimeDir, "fncpn", "client.sock")
	}
	return filepath.Join(os.TempDir(), "fncpn-client.sock")
}
