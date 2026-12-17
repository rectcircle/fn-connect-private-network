//go:build windows

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/rectcircle/fn-connect-private-network/internal/client"
	"github.com/rectcircle/fn-connect-private-network/internal/ipc"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

type daemonLifecycle interface {
	EnsureStarted(ctx context.Context) (startedByUs bool, err error)
	StopIfStarted(ctx context.Context, backend daemonClient) error
}

type windowsDaemonLifecycle struct {
	socketPath string
}

func newPlatformDaemonLifecycle(socketPath string) daemonLifecycle {
	if socketPath == "" {
		socketPath = defaultSocketPath()
	}
	return &windowsDaemonLifecycle{socketPath: socketPath}
}

// EnsureStarted probes the per-session Windows Named Pipe via internal/ipc
// (which uses go-winio). If the daemon is not yet running and the bundled
// fncpn.exe sits beside or one level above the UI executable (matching
// apps/windows/main.cpp), it invokes `fncpn.exe status --json` hidden to
// trigger daemon startup.
func (l *windowsDaemonLifecycle) EnsureStarted(ctx context.Context) (bool, error) {
	probeCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	var st model.ClientStatus
	rpc := ipc.Client{SocketPath: l.socketPath, Timeout: time.Second}
	if err := rpc.Call(probeCtx, client.MethodStatus, nil, &st); err == nil {
		return false, nil
	}

	clientPath := findWindowsClientBinary()
	if clientPath == "" {
		return false, nil
	}
	cmdCtx, cmdCancel := context.WithTimeout(ctx, 60*time.Second)
	defer cmdCancel()
	cmd := exec.CommandContext(cmdCtx, clientPath, "status", "--json")
	cmd.Dir = filepath.Dir(clientPath)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Run(); err != nil {
		return false, err
	}
	return false, nil
}

func (l *windowsDaemonLifecycle) StopIfStarted(context.Context, daemonClient) error {
	// On Windows, daemon lifecycle is managed by the per-session daemon / MSI
	// installer maintenance protocol rather than stopped by closing the UI.
	return nil
}

func findWindowsClientBinary() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	dir := filepath.Dir(exe)
	for _, candidate := range []string{
		filepath.Join(dir, "fncpn.exe"),
		filepath.Join(filepath.Dir(dir), "fncpn.exe"),
	} {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}
	return ""
}
