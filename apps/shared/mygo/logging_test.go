package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

func TestParseLogLevel(t *testing.T) {
	cases := []struct {
		in   string
		want slog.Level
	}{
		{"", slog.LevelInfo},
		{"info", slog.LevelInfo},
		{"INFO", slog.LevelInfo},
		{"debug", slog.LevelDebug},
		{"  Debug ", slog.LevelDebug},
		{"warn", slog.LevelWarn},
		{"WARNING", slog.LevelWarn},
		{"error", slog.LevelError},
		{"unknown", slog.LevelInfo},
	}
	for _, tc := range cases {
		if got := parseLogLevel(tc.in); got != tc.want {
			t.Errorf("parseLogLevel(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestSanitizeLogURL(t *testing.T) {
	adminProxy := (&url.URL{
		Scheme:   "http",
		Host:     "127.0.0.1:43210",
		Path:     "/app/fncpn",
		RawQuery: "fncpn_proxy=super-secret-token",
		Fragment: "frag",
	}).String()
	adminExpected := (&url.URL{
		Scheme: "http",
		Host:   "127.0.0.1:43210",
		Path:   "/app/fncpn",
	}).String() + "?<redacted>"

	withUserInfo := (&url.URL{
		Scheme:   "https",
		User:     url.UserPassword("alice", "hunter2"),
		Host:     "127.0.0.1:8443",
		Path:     "/path",
		RawQuery: "token=abc",
	}).String()
	userInfoExpected := (&url.URL{
		Scheme: "https",
		Host:   "127.0.0.1:8443",
		Path:   "/path",
	}).String() + "?<redacted>"

	deepLink := (&url.URL{
		Scheme:   "fncpn",
		Host:     "authorize",
		RawQuery: "fn_id=demo&request_id=req1&secret=xyz",
	}).String()
	deepLinkExpected := (&url.URL{
		Scheme: "fncpn",
		Host:   "authorize",
	}).String() + "?<redacted>"

	blobInner := (&url.URL{
		Scheme:   "http",
		Host:     "127.0.0.1:8080",
		Path:     "/uuid",
		RawQuery: "token=123",
	}).String()
	blobExpected := "blob:" + (&url.URL{
		Scheme: "http",
		Host:   "127.0.0.1:8080",
		Path:   "/uuid",
	}).String() + "?<redacted>"

	cases := []struct {
		name      string
		in        string
		want      string
		forbidden []string
	}{
		{
			name:      "admin proxy strips token query",
			in:        adminProxy,
			want:      adminExpected,
			forbidden: []string{"super-secret-token", "frag"},
		},
		{
			name:      "userinfo stripped",
			in:        withUserInfo,
			want:      userInfoExpected,
			forbidden: []string{"alice", "hunter2", "token=abc"},
		},
		{
			name:      "deeplink strips query",
			in:        deepLink,
			want:      deepLinkExpected,
			forbidden: []string{"secret=xyz", "req1"},
		},
		{
			name:      "blob url sanitized",
			in:        "blob:" + blobInner,
			want:      blobExpected,
			forbidden: []string{"token=123"},
		},
		{
			name: "empty url",
			in:   "   ",
			want: "",
		},
		{
			name:      "malformed url",
			in:        "://bad-url?secret=1",
			want:      "<invalid-url>",
			forbidden: []string{"secret=1"},
		},
		{
			name:      "plain text not a url",
			in:        "just-some-secret-string",
			want:      "<invalid-url>",
			forbidden: []string{"just-some-secret-string"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := sanitizeLogURL(tc.in)
			if got != tc.want {
				t.Fatalf("sanitizeLogURL(%q) = %q, want %q", tc.in, got, tc.want)
			}
			for _, bad := range tc.forbidden {
				if strings.Contains(got, bad) {
					t.Errorf("sanitizeLogURL(%q) = %q leaked %q", tc.in, got, bad)
				}
			}
		})
	}
}

func TestLoggerSwapAndFiltering(t *testing.T) {
	var buf bytes.Buffer
	restore := setLoggerForTest(newAppLogger(&buf, slog.LevelWarn))
	defer restore()

	appLogger().Info("should be filtered")
	appLogger().Warn("visible warning", "key", "val")

	out := buf.String()
	if strings.Contains(out, "should be filtered") {
		t.Fatalf("expected info log to be filtered at warn level, got: %s", out)
	}
	if !strings.Contains(out, "visible warning") || !strings.Contains(out, "key=val") {
		t.Fatalf("expected warn log in output, got: %s", out)
	}
}

func TestApplyStatusLogsOnlyOnStateTransition(t *testing.T) {
	var buf bytes.Buffer
	restore := setLoggerForTest(newAppLogger(&buf, slog.LevelInfo))
	defer restore()

	a := newApp(map[string]string{}, nil)
	t1 := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(30 * time.Second)

	a.applyStatus(model.ClientStatus{State: model.ClientDirect, Path: "ipv6", LastHandshake: &t1})
	a.applyStatus(model.ClientStatus{State: model.ClientDirect, Path: "ipv6", LastHandshake: &t2})
	a.applyStatus(model.ClientStatus{State: model.ClientPaused})

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected exactly 2 transition logs (no spam on handshake-only update), got %d:\n%s", len(lines), buf.String())
	}
	if !strings.Contains(lines[0], "to_state="+string(model.ClientDirect)) || !strings.Contains(lines[1], "to_state="+string(model.ClientPaused)) {
		t.Fatalf("unexpected transition logs:\n%s", buf.String())
	}
}

func TestHandleExternalAuthURILogsWarnSanitized(t *testing.T) {
	var buf bytes.Buffer
	restore := setLoggerForTest(newAppLogger(&buf, slog.LevelWarn))
	defer restore()

	a := newApp(map[string]string{}, nil)
	badURI := (&url.URL{
		Scheme:   "fncpn",
		Host:     "unknown",
		RawQuery: "token=very-secret-value",
	}).String()
	a.handleExternalAuthURI(badURI)

	out := buf.String()
	if !strings.Contains(out, "external auth deeplink parse failed") {
		t.Fatalf("expected warn log on invalid deeplink, got: %s", out)
	}
	if strings.Contains(out, "very-secret-value") {
		t.Fatalf("expected query secret to be redacted in log, got: %s", out)
	}
}

type failingStopLifecycle struct{}

func (failingStopLifecycle) EnsureStarted(context.Context) (bool, error) { return false, nil }
func (failingStopLifecycle) StopIfStarted(context.Context, daemonClient) error {
	return errors.New("stop boom")
}

func TestCleanupOnQuitLogsStopError(t *testing.T) {
	var buf bytes.Buffer
	restore := setLoggerForTest(newAppLogger(&buf, slog.LevelWarn))
	defer restore()

	a := newApp(map[string]string{}, nil)
	a.setDaemonLifecycle(failingStopLifecycle{})
	a.daemonStartedUs = true

	a.cleanupOnQuit()

	out := buf.String()
	if !strings.Contains(out, "stop daemon during quit cleanup failed") || !strings.Contains(out, "stop boom") {
		t.Fatalf("expected error log from StopIfStarted failure, got: %s", out)
	}
}
