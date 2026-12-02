//go:build linux && !android && !harmonyos

package client

import (
	"context"
	"os/exec"
	"time"
)

// systemd is already a platform prerequisite. This optional, read-only query
// does not start NetworkManager or change networking. Non-NM hosts retain the
// explicit performance/saving modes when automatic detection is unavailable.
func systemCellularNetwork() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	output, err := exec.CommandContext(ctx, "busctl", "--system", "get-property", "org.freedesktop.NetworkManager", "/org/freedesktop/NetworkManager", "org.freedesktop.NetworkManager", "Metered").Output()
	return err == nil && networkManagerMetered(string(output))
}
