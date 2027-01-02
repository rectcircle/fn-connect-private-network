package main

import (
	"io"
	"log/slog"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
)

var activeLogger atomic.Pointer[slog.Logger]

func init() {
	level := parseLogLevel(os.Getenv("FNCPN_LOG_LEVEL"))
	activeLogger.Store(newAppLogger(os.Stderr, level))
}

func appLogger() *slog.Logger {
	if l := activeLogger.Load(); l != nil {
		return l
	}
	return slog.Default()
}

func newAppLogger(w io.Writer, level slog.Level) *slog.Logger {
	if w == nil {
		w = os.Stderr
	}
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{
		Level: level,
	}))
}

func parseLogLevel(raw string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// setLoggerForTest swaps the package logger and returns a restore callback.
func setLoggerForTest(l *slog.Logger) func() {
	prev := activeLogger.Swap(l)
	return func() {
		activeLogger.Store(prev)
	}
}

// sanitizeLogURL removes userinfo, query parameters, and fragments from a URL
// or deep link so tokens, proxy secrets, and sensitive query parameters are
// never written to stderr logs.
func sanitizeLogURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if len(trimmed) > 512 {
		trimmed = trimmed[:512]
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "<invalid-url>"
	}
	if u.Scheme == "" && u.Host == "" {
		return "<invalid-url>"
	}
	if strings.EqualFold(u.Scheme, "blob") && u.Opaque != "" {
		inner := sanitizeLogURL(u.Opaque)
		if inner == "" || inner == "<invalid-url>" {
			return "blob:<invalid-url>"
		}
		if u.RawQuery != "" && !strings.HasSuffix(inner, "?<redacted>") {
			return "blob:" + inner + "?<redacted>"
		}
		return "blob:" + inner
	}
	clean := url.URL{
		Scheme: u.Scheme,
		Host:   u.Host,
		Path:   u.Path,
	}
	if u.RawQuery != "" {
		return clean.String() + "?<redacted>"
	}
	return clean.String()
}
