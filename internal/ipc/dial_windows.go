//go:build windows

package ipc

import (
	"context"
	"net"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

func dialIPC(ctx context.Context, path string, timeout time.Duration) (net.Conn, error) {
	ctx, cancel := ipcDialContext(ctx, timeout)
	defer cancel()
	// Grant SECURITY_IDENTIFICATION (never impersonation/delegation) so an
	// unprivileged named pipe server can identify a higher-privileged caller
	// (such as LocalSystem maintenance) via ImpersonateNamedPipeClient without
	// being able to act on the caller's behalf.
	return winio.DialPipeAccessImpLevel(ctx, path, windows.GENERIC_READ|windows.GENERIC_WRITE, winio.PipeImpLevelIdentification)
}

func ipcDialContext(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout <= 0 {
		return parent, func() {}
	}
	// WithTimeout keeps an earlier parent deadline but also caps a longer one.
	// Named-pipe establishment must not consume the whole method/watch budget.
	return context.WithTimeout(parent, timeout)
}
