//go:build !darwin && !windows

package main

import (
	"context"
	"net"
	"time"
)

type daemonLifecycle interface {
	EnsureStarted(ctx context.Context) (startedByUs bool, err error)
	StopIfStarted(ctx context.Context, backend daemonClient) error
}

type noopDaemonLifecycle struct {
	socketPath string
}

func newPlatformDaemonLifecycle(socketPath string) daemonLifecycle {
	if socketPath == "" {
		socketPath = defaultSocketPath()
	}
	return &noopDaemonLifecycle{socketPath: socketPath}
}

func (l *noopDaemonLifecycle) EnsureStarted(ctx context.Context) (bool, error) {
	dialer := net.Dialer{Timeout: time.Second}
	if conn, err := dialer.DialContext(ctx, "unix", l.socketPath); err == nil {
		_ = conn.Close()
	}
	return false, nil
}

func (l *noopDaemonLifecycle) StopIfStarted(context.Context, daemonClient) error {
	return nil
}
