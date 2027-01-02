//go:build windows

package windowsinstall

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Microsoft/go-winio"
	"github.com/rectcircle/fn-connect-private-network/internal/ipc"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
	"golang.org/x/sys/windows"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

func TestStopClientDaemonAtIsolatedPipe(t *testing.T) {
	for _, refuse := range []bool{false, true} {
		t.Run(fmt.Sprintf("refuse=%v", refuse), func(t *testing.T) {
			// Never address an installed daemon or enumerate the user's sessions.
			socket := fmt.Sprintf(`\\.\pipe\FnCPN.Installer.Test.%d.%d`, os.Getpid(), time.Now().UnixNano())
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			ready := make(chan struct{})
			done := make(chan error, 1)
			server := ipc.Server{SocketPath: socket, OnReady: func() { close(ready) },
				PrepareMaintenanceShutdown: func() (func(), error) {
					if refuse {
						return nil, model.NewError(model.ErrorPermissionDenied, "test refusal", false)
					}
					return cancel, nil
				},
				Handler: ipc.HandlerFunc(func(_ context.Context, request ipc.Request) ipc.Response {
					t.Error("maintenance must not enter the business handler")
					return ipc.Failure(request.ID, model.NewError(model.ErrorPermissionDenied, "business call forbidden", false))
				}),
			}
			go func() { done <- server.Serve(ctx) }()
			select {
			case <-ready:
			case err := <-done:
				t.Fatalf("server failed: %v", err)
			case <-time.After(5 * time.Second):
				t.Fatal("server startup timed out")
			}
			err := stopClientDaemonAt(socket)
			if refuse && (err == nil || !strings.Contains(err.Error(), "test refusal")) {
				t.Fatalf("shutdown refusal was hidden: %v", err)
			}
			if !refuse && err != nil {
				t.Fatalf("shutdown failed: %v", err)
			}
			cancel()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("server did not stop")
			}
			if err := stopClientDaemonAt(socket); err != nil {
				t.Fatalf("absent daemon should be harmless: %v", err)
			}
		})
	}
}

// Matches the v1.0.9 framing, IPC 4 admission and response product version.
func TestStopReleasedDaemonProtocol(t *testing.T) {
	for _, refuse := range []bool{false, true} {
		t.Run(fmt.Sprintf("refuse=%v", refuse), func(t *testing.T) {
			socket := fmt.Sprintf(`\\.\pipe\FnCPN.Installer.Historical.%d.%d`, os.Getpid(), time.Now().UnixNano())
			listener, err := winio.ListenPipe(socket, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			done := make(chan struct{})
			go func() {
				defer close(done)
				for {
					conn, err := listener.Accept()
					if err != nil {
						return
					}
					conn.SetDeadline(time.Now().Add(3 * time.Second))
					payload, err := ipc.ReadFrame(conn)
					if err != nil {
						conn.Close()
						return
					}
					var req ipc.Request
					if json.Unmarshal(payload, &req) != nil {
						conn.Close()
						return
					}
					response := ipc.Success(req.ID, nil)
					stop := false
					if req.Version != 4 {
						response = ipc.Failure("", model.NewError(model.ErrorProtocol, "unsupported local IPC version", false))
					} else if req.Method == "shutdown-client-daemon" {
						if refuse {
							response = ipc.Failure(req.ID, model.NewError(model.ErrorPermissionDenied, "historical refusal", false))
						} else {
							stop = true
						}
					}
					response.Version, response.ProductVersion = 4, "1.0.9"
					ipc.WriteResponse(conn, response)
					conn.Close()
					if stop {
						listener.Close()
						return
					}
				}
			}()
			err = stopClientDaemonAt(socket)
			if refuse {
				if err == nil || !strings.Contains(err.Error(), "historical refusal") {
					t.Fatalf("refusal hidden: %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			listener.Close()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("historical server did not stop")
			}
		})
	}
}

func TestShouldRetryStopDaemonInUserSession(t *testing.T) {
	for _, err := range []error{
		fmt.Errorf("identify daemon for maintenance: %w", windows.ERROR_BROKEN_PIPE),
		fmt.Errorf("identify daemon for maintenance: %w", io.EOF),
		fmt.Errorf("identify daemon for maintenance: %w", io.ErrUnexpectedEOF),
	} {
		if !shouldRetryStopDaemonInUserSession(err) {
			t.Fatalf("expected session-user fallback for %v", err)
		}
	}
	for _, err := range []error{
		nil,
		errors.New("daemon refused maintenance: denied"),
		context.DeadlineExceeded,
		windows.ERROR_ACCESS_DENIED,
	} {
		if shouldRetryStopDaemonInUserSession(err) {
			t.Fatalf("unexpected session-user fallback for %v", err)
		}
	}
}

func TestIsSessionUIWindow(t *testing.T) {
	isFnCPN := func(pid uint32) bool { return pid == 42 }
	if !isSessionUIWindow(legacyUIWindowClass, 99, isFnCPN) {
		t.Fatal("expected legacy FnCPN.NativeWindow to match")
	}
	if !isSessionUIWindow(mygoAppWindowClass, 42, isFnCPN) {
		t.Fatal("expected MyGoApp owned by FnCPN.UI.exe to match")
	}
	if isSessionUIWindow(mygoAppWindowClass, 99, isFnCPN) {
		t.Fatal("unrelated MyGoApp process must not match")
	}
	if isSessionUIWindow("MyGoWindow", 42, isFnCPN) {
		t.Fatal("MyGoWindow content window must not match")
	}
	if isSessionUIWindow("OtherClass", 42, isFnCPN) {
		t.Fatal("unrelated window class must not match")
	}
}

func TestStopSessionClientOrchestration(t *testing.T) {
	t.Run("ui running uses session-user helper directly", func(t *testing.T) {
		directCalls, userCalls := 0, 0
		err := stopSessionClient(1,
			func(uint32) bool { return true },
			func(uint32) error { directCalls++; return nil },
			func(uint32) error { userCalls++; return nil },
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if directCalls != 0 || userCalls != 1 {
			t.Fatalf("got direct=%d user=%d, want direct=0 user=1", directCalls, userCalls)
		}
	})

	t.Run("no ui and direct pipe succeeds skips session-user helper", func(t *testing.T) {
		directCalls, userCalls := 0, 0
		err := stopSessionClient(1,
			func(uint32) bool { return false },
			func(uint32) error { directCalls++; return nil },
			func(uint32) error { userCalls++; return nil },
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if directCalls != 1 || userCalls != 0 {
			t.Fatalf("got direct=%d user=%d, want direct=1 user=0", directCalls, userCalls)
		}
	})

	t.Run("no ui and legacy daemon broken pipe falls back to session-user helper", func(t *testing.T) {
		directCalls, userCalls := 0, 0
		err := stopSessionClient(1,
			func(uint32) bool { return false },
			func(uint32) error { directCalls++; return fmt.Errorf("identify: %w", windows.ERROR_BROKEN_PIPE) },
			func(uint32) error { userCalls++; return nil },
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if directCalls != 1 || userCalls != 1 {
			t.Fatalf("got direct=%d user=%d, want direct=1 user=1", directCalls, userCalls)
		}
	})

	t.Run("no ui and explicit refusal does not fall back", func(t *testing.T) {
		directCalls, userCalls := 0, 0
		err := stopSessionClient(1,
			func(uint32) bool { return false },
			func(uint32) error { directCalls++; return errors.New("daemon refused maintenance: denied") },
			func(uint32) error { userCalls++; return nil },
		)
		if err == nil || !strings.Contains(err.Error(), "daemon refused maintenance") {
			t.Fatalf("expected refusal error, got %v", err)
		}
		if directCalls != 1 || userCalls != 0 {
			t.Fatalf("got direct=%d user=%d, want direct=1 user=0", directCalls, userCalls)
		}
	})
}

func TestFormatSessionHelperStderr(t *testing.T) {
	if got := formatSessionHelperStderr(nil); got != "" {
		t.Fatalf("nil stderr = %q, want empty", got)
	}
	raw := []byte("  2026-12-31T00:00:00Z operation=[\"stop-session-daemon\"] start\r\n\r\nfncpn installer: FnCPN UI did not exit\r\n")
	want := `2026-12-31T00:00:00Z operation=["stop-session-daemon"] start | fncpn installer: FnCPN UI did not exit`
	if got := formatSessionHelperStderr(raw); got != want {
		t.Fatalf("formatSessionHelperStderr = %q, want %q", got, want)
	}
}
