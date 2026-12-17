package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/rectcircle/fn-connect-private-network/internal/client"
	"github.com/rectcircle/fn-connect-private-network/internal/ipc"
)

// daemonClient abstracts the local FnCPN daemon IPC transport so the UI and
// state machine can be tested headlessly without a live daemon socket.
type daemonClient interface {
	Call(ctx context.Context, method string, params, result any) error
}

// ipcDaemonClient connects to the existing local FnCPN client daemon over the
// unmodified Unix Socket IPC protocol.
type ipcDaemonClient struct {
	socketPath string
}

func newIPCDaemonClient(socketPath string) *ipcDaemonClient {
	if socketPath == "" {
		socketPath = defaultSocketPath()
	}
	return &ipcDaemonClient{socketPath: socketPath}
}

func defaultSocketPath() string {
	if env := os.Getenv("FNCPN_CLIENT_SOCKET"); env != "" {
		return env
	}
	home, _ := os.UserHomeDir()
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Application Support", "FnCPN", "run", "client.sock")
	}
	if runtimeDir := os.Getenv("XDG_RUNTIME_DIR"); runtimeDir != "" {
		return filepath.Join(runtimeDir, "fncpn", "client.sock")
	}
	return filepath.Join(os.TempDir(), "fncpn-client.sock")
}

func (c *ipcDaemonClient) Call(ctx context.Context, method string, params, result any) error {
	timeout := client.LocalOperationTimeout(method)
	if method == client.MethodWatchStatus {
		// Align long-poll watch budget with apps/shared/wails/app.go.
		timeout = 310 * time.Second
	}
	rpc := ipc.Client{
		SocketPath: c.socketPath,
		Timeout:    timeout,
	}
	return rpc.Call(ctx, method, params, result)
}
