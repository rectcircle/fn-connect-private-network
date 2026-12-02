// Package relaytransport contains local UDP transport settings shared by relays.
package relaytransport

import (
	"log/slog"
	"net"
)

const ReceiveBufferBytes = 4 << 20

// ConfigureTCPReceiveBuffer is socket-local; unsupported or clamped requests
// must not prevent relay connections from succeeding.
func ConfigureTCPReceiveBuffer(c *net.TCPConn, logger *slog.Logger) {
	if logger == nil {
		logger = slog.Default()
	}
	if err := c.SetReadBuffer(ReceiveBufferBytes); err != nil {
		logger.Warn("set relay TCP receive buffer", "error", err)
	}
}

// Socket-local only: do not alter host sysctls or require elevated privileges.
// Some kernels clamp this request; keep connectivity if configuration fails.
func ConfigureReceiveBuffer(c *net.UDPConn, logger *slog.Logger) {
	if logger == nil {
		logger = slog.Default()
	}
	if err := c.SetReadBuffer(ReceiveBufferBytes); err != nil {
		logger.Warn("set relay UDP receive buffer", "error", err)
	}
}
