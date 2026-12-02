package client

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

var windowsConnectionCost struct {
	sync.Mutex
	expires time.Time
	metered bool
}

func systemCellularNetwork() bool {
	windowsConnectionCost.Lock()
	defer windowsConnectionCost.Unlock()
	if time.Now().Before(windowsConnectionCost.expires) {
		return windowsConnectionCost.metered
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	powershell := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	const script = `
$profile = [Windows.Networking.Connectivity.NetworkInformation,Windows.Networking.Connectivity,ContentType=WindowsRuntime]::GetInternetConnectionProfile()
if ($null -ne $profile) {
    $cost = $profile.GetConnectionCost()
    if ($cost.NetworkCostType -in @('Fixed', 'Variable') -or $cost.Roaming -or $cost.OverDataLimit -or $cost.ApproachingDataLimit -or $cost.BackgroundDataUsageRestricted) {
        'metered'
    }
}`
	cmd := exec.CommandContext(ctx, powershell, "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	output, err := cmd.Output()
	windowsConnectionCost.metered = err == nil && strings.TrimSpace(string(output)) == "metered"
	windowsConnectionCost.expires = time.Now().Add(10 * time.Second)
	return windowsConnectionCost.metered
}
