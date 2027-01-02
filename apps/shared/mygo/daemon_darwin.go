//go:build darwin

package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rectcircle/fn-connect-private-network/internal/client"
)

const macOSClientAgentLabel = "cn.rectcircle.fncpn.client"

// daemonLifecycle coordinates with the local FnCPN user daemon without
// modifying internal/ or the daemon itself.
type daemonLifecycle interface {
	EnsureStarted(ctx context.Context) (startedByUs bool, err error)
	StopIfStarted(ctx context.Context, backend daemonClient) error
}

type macOSDaemonLifecycle struct {
	socketPath string

	mu          sync.Mutex
	startedByUs bool
}

func newPlatformDaemonLifecycle(socketPath string) daemonLifecycle {
	if socketPath == "" {
		socketPath = defaultSocketPath()
	}
	return &macOSDaemonLifecycle{socketPath: socketPath}
}

func (l *macOSDaemonLifecycle) serviceTarget() string {
	return "gui/" + strconv.Itoa(os.Getuid()) + "/" + macOSClientAgentLabel
}

// EnsureStarted attaches to an already-running FnCPN client daemon when its
// Unix socket is reachable. Otherwise it installs and kickstarts the bundled
// LaunchAgent plist (mirroring apps/shared/wails/lifecycle_darwin.go), unless
// FNCPN_CLIENT_SOCKET explicitly targets an isolated socket.
func (l *macOSDaemonLifecycle) EnsureStarted(ctx context.Context) (bool, error) {
	dialer := net.Dialer{Timeout: time.Second}
	if conn, err := dialer.DialContext(ctx, "unix", l.socketPath); err == nil {
		_ = conn.Close()
		return false, nil
	}
	if os.Getenv("FNCPN_CLIENT_SOCKET") != "" {
		return false, nil
	}

	executable, err := os.Executable()
	if err != nil {
		return false, err
	}
	template := filepath.Join(filepath.Dir(executable), "../Resources/client-agent.plist")
	data, err := os.ReadFile(template)
	if err != nil {
		return false, fmt.Errorf("未检测到运行中的客户端服务，且当前开发二进制未包含 bundled client-agent.plist：%w", err)
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return false, err
	}
	plistPath := filepath.Join(home, "Library", "LaunchAgents", macOSClientAgentLabel+".plist")
	if err := os.MkdirAll(filepath.Dir(plistPath), 0o700); err != nil {
		return false, err
	}
	tmpPath := plistPath + ".mygo.tmp"
	if err := os.WriteFile(tmpPath, data, 0o600); err != nil {
		return false, err
	}
	if err := os.Rename(tmpPath, plistPath); err != nil {
		_ = os.Remove(tmpPath)
		return false, err
	}

	domain := "gui/" + strconv.Itoa(os.Getuid())
	target := l.serviceTarget()
	if exec.CommandContext(ctx, "/bin/launchctl", "print", target).Run() != nil {
		if out, err := exec.CommandContext(ctx, "/bin/launchctl", "bootstrap", domain, plistPath).CombinedOutput(); err != nil {
			return false, fmt.Errorf("启动客户端服务失败：%s: %w", string(out), err)
		}
	}
	if out, err := exec.CommandContext(ctx, "/bin/launchctl", "kickstart", target).CombinedOutput(); err != nil {
		return false, fmt.Errorf("拉起客户端进程失败：%s: %w", string(out), err)
	}

	l.mu.Lock()
	l.startedByUs = true
	l.mu.Unlock()
	return true, nil
}

// StopIfStarted stops the user daemon on explicit quit ONLY when this UI
// process started it, preserving any externally managed daemon session.
func (l *macOSDaemonLifecycle) StopIfStarted(ctx context.Context, backend daemonClient) error {
	l.mu.Lock()
	started := l.startedByUs
	l.startedByUs = false
	l.mu.Unlock()
	if !started {
		return nil
	}

	stopCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if backend != nil {
		if err := backend.Call(stopCtx, client.MethodShutdown, nil, nil); err != nil {
			appLogger().Warn("daemon shutdown rpc failed during stop", "err", err)
		}
	}
	if out, err := exec.CommandContext(stopCtx, "/bin/launchctl", "bootout", l.serviceTarget()).CombinedOutput(); err != nil {
		appLogger().Warn("launchctl bootout failed during daemon stop", "target", l.serviceTarget(), "output", strings.TrimSpace(string(out)), "err", err)
	}
	return nil
}
