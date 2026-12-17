package main

import (
	"context"
	"os"
	"strconv"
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
// unmodified IPC protocol (Unix domain socket on macOS/Linux, Named Pipe on Windows).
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
	return defaultPlatformSocketPath()
}

// windowsClientPipePath formats the per-session Windows Named Pipe endpoint
// matching apps/windows/main.cpp and internal/command/defaults_windows.go.
func windowsClientPipePath(session uint32) string {
	return `\\.\pipe\FnCPN.Client.v1.` + strconv.FormatUint(uint64(session), 10)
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
