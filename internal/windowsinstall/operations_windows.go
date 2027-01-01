//go:build windows

// Package windowsinstall contains only the operations needed by Windows Installer.
package windowsinstall

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"github.com/rectcircle/fn-connect-private-network/internal/ipc"
	platformwindows "github.com/rectcircle/fn-connect-private-network/internal/platform/windows"
	"golang.org/x/sys/windows"
)

func IsLocalSystem() bool {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	return err == nil && user.User.Sid.String() == "S-1-5-18"
}

func ClientSocketForSession(session uint32) string {
	return `\\.\pipe\FnCPN.Client.v1.` + strconv.FormatUint(uint64(session), 10)
}

const (
	uiExecutableName    = "FnCPN.UI.exe"
	legacyUIWindowClass = "FnCPN.NativeWindow"
	mygoAppWindowClass  = "MyGoApp"
	wmQueryEndSession   = 0x0011
	wmEndSession        = 0x0016
	endSessionCloseApp  = 0x0001
	smtoAbortIfHung     = 0x0002
	uiShutdownWait      = 10 * time.Second
)

func StopCurrentClientDaemon() error {
	return StopCurrentSessionDaemon()
}

func isSessionUIWindow(className string, pid uint32, isFnCPNUI func(uint32) bool) bool {
	if className == legacyUIWindowClass {
		return true
	}
	return className == mygoAppWindowClass && isFnCPNUI(pid)
}

func sessionFnCPNUIPIDs(sessionID uint32) map[uint32]struct{} {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snapshot)
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := windows.Process32First(snapshot, &entry); err != nil {
		return nil
	}
	pids := make(map[uint32]struct{})
	for {
		if strings.EqualFold(windows.UTF16ToString(entry.ExeFile[:]), uiExecutableName) {
			var procSession uint32
			if windows.ProcessIdToSessionId(entry.ProcessID, &procSession) == nil && procSession == sessionID {
				pids[entry.ProcessID] = struct{}{}
			}
		}
		if err := windows.Process32Next(snapshot, &entry); err != nil {
			break
		}
	}
	return pids
}

func sessionHasFnCPNUI(sessionID uint32) bool {
	return len(sessionFnCPNUIPIDs(sessionID)) > 0
}

func closeSessionUI(session uint32) error {
	user32 := windows.NewLazySystemDLL("user32.dll")
	getClassName := user32.NewProc("GetClassNameW")
	getWindowThreadProcessId := user32.NewProc("GetWindowThreadProcessId")
	sendMessageTimeout := user32.NewProc("SendMessageTimeoutW")
	isWindow := user32.NewProc("IsWindow")
	enumWindows := user32.NewProc("EnumWindows")

	// Use Toolhelp32 process names instead of QueryFullProcessImageName: during
	// MSI MajorUpgrade, RemoveExistingProducts runs before StopAllUserDaemons
	// and renames a running FnCPN.UI.exe to C:\Config.Msi\*.rbf on disk, while
	// ProcessEntry32.ExeFile preserves the original FnCPN.UI.exe image name.
	uiPIDs := sessionFnCPNUIPIDs(session)
	isFnCPNUI := func(pid uint32) bool {
		_, ok := uiPIDs[pid]
		return ok
	}

	waitHandles := make(map[uint32]windows.Handle)
	defer func() {
		for _, handle := range waitHandles {
			_ = windows.CloseHandle(handle)
		}
	}()

	var closeErr error
	callback := windows.NewCallback(func(window uintptr, _ uintptr) uintptr {
		var class [128]uint16
		getClassName.Call(window, uintptr(unsafe.Pointer(&class[0])), uintptr(len(class)))
		var pid, windowSession uint32
		getWindowThreadProcessId.Call(window, uintptr(unsafe.Pointer(&pid)))
		if pid == 0 || windows.ProcessIdToSessionId(pid, &windowSession) != nil || windowSession != session {
			return 1
		}
		if !isSessionUIWindow(windows.UTF16ToString(class[:]), pid, isFnCPNUI) {
			return 1
		}
		if _, exists := waitHandles[pid]; !exists {
			handle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, pid)
			if err != nil {
				if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
					return 1
				}
			} else {
				waitHandles[pid] = handle
			}
		}
		var result uintptr
		ok, _, _ := sendMessageTimeout.Call(window, wmQueryEndSession, 0, endSessionCloseApp, smtoAbortIfHung, 5000, uintptr(unsafe.Pointer(&result)))
		if ok == 0 || result == 0 {
			if alive, _, _ := isWindow.Call(window); alive == 0 {
				return 1
			}
			closeErr = errors.New("FnCPN UI did not accept installer shutdown")
			return 0
		}
		ok, _, _ = sendMessageTimeout.Call(window, wmEndSession, 1, endSessionCloseApp, smtoAbortIfHung, 5000, uintptr(unsafe.Pointer(&result)))
		if ok == 0 {
			if alive, _, _ := isWindow.Call(window); alive == 0 {
				return 1
			}
			closeErr = errors.New("FnCPN UI did not complete installer shutdown")
			return 0
		}
		return 1
	})
	enumWindows.Call(callback, 0)
	if closeErr != nil {
		return closeErr
	}
	return waitForUIProcessesExit(waitHandles, uiShutdownWait)
}

func waitForUIProcessesExit(handles map[uint32]windows.Handle, timeout time.Duration) error {
	if len(handles) == 0 {
		return nil
	}
	deadline := time.Now().Add(timeout)
	for pid, handle := range handles {
		waitMs := uint32(0)
		if remaining := time.Until(deadline); remaining > 0 {
			ms := remaining.Milliseconds()
			if ms == 0 {
				ms = 1
			}
			waitMs = uint32(ms)
		}
		event, err := windows.WaitForSingleObject(handle, waitMs)
		if err != nil {
			return fmt.Errorf("wait for FnCPN UI process %d to exit: %w", pid, err)
		}
		if event != windows.WAIT_OBJECT_0 {
			return fmt.Errorf("FnCPN UI process %d did not exit after installer shutdown", pid)
		}
	}
	return nil
}

func CleanupNetwork(ctx context.Context) error {
	if !IsLocalSystem() {
		return errors.New("cleanup-network must run as LocalSystem")
	}
	programData := os.Getenv("ProgramData")
	if programData == "" {
		programData = `C:\ProgramData`
	}
	state := filepath.Join(programData, "FnCPN", "Service")
	return cleanupNetwork(ctx, state, func(ctx context.Context) error {
		// A fresh installer process owns no live WireGuard runtime to stop.
		return platformwindows.NewNetworkConfigurator(state).Recover(ctx)
	})
}

func cleanupNetwork(ctx context.Context, state string, recover func(context.Context) error) error {
	if err := PrepareDataDirectories(state, filepath.Join(state, "Logs", "service.log")); err != nil {
		return fmt.Errorf("secure privileged cleanup data directories: %w", err)
	}
	return recover(ctx)
}

func StopCurrentSessionDaemon() error {
	var session uint32
	if err := windows.ProcessIdToSessionId(uint32(os.Getpid()), &session); err != nil {
		return err
	}
	if err := closeSessionUI(session); err != nil {
		return err
	}
	return stopClientDaemonInSession(session)
}

func stopSessionClient(sessionID uint32, hasUI func(uint32) bool, stopDirect func(uint32) error, stopAsUser func(uint32) error) error {
	if hasUI(sessionID) {
		if err := stopAsUser(sessionID); err != nil {
			return fmt.Errorf("stop client UI and daemon in session %d: %w", sessionID, err)
		}
		return nil
	}
	if err := stopDirect(sessionID); err != nil {
		if shouldRetryStopDaemonInUserSession(err) {
			if fallbackErr := stopAsUser(sessionID); fallbackErr == nil {
				return nil
			} else {
				return fmt.Errorf("stop client daemon in session %d: %w (session-user fallback failed: %v)", sessionID, err, fallbackErr)
			}
		}
		return fmt.Errorf("stop client daemon in session %d: %w", sessionID, err)
	}
	return nil
}

func StopAllClientDaemons() error {
	if !IsLocalSystem() {
		return errors.New("internal-stop-daemons must run as LocalSystem")
	}
	var sessions *windows.WTS_SESSION_INFO
	var count uint32
	if err := windows.WTSEnumerateSessions(0, 0, 1, &sessions, &count); err != nil {
		return fmt.Errorf("enumerate Windows user sessions: %w", err)
	}
	if sessions != nil {
		defer windows.WTSFreeMemory(uintptr(unsafe.Pointer(sessions)))
	}
	entries := unsafe.Slice(sessions, int(count))
	sessionIDs := make([]uint32, 0, len(entries))
	for _, entry := range entries {
		if entry.SessionID == 0 || (entry.State != windows.WTSActive && entry.State != windows.WTSConnected && entry.State != windows.WTSDisconnected) {
			continue
		}
		sessionIDs = append(sessionIDs, entry.SessionID)
	}
	sort.Slice(sessionIDs, func(i, j int) bool { return sessionIDs[i] < sessionIDs[j] })
	for _, sessionID := range sessionIDs {
		if err := stopSessionClient(sessionID, sessionHasFnCPNUI, stopClientDaemonInSession, stopClientDaemonAsSessionUser); err != nil {
			return err
		}
	}
	return nil
}

// shouldRetryStopDaemonInUserSession detects when a pre-fix user-mode client
// daemon drops a LocalSystem maintenance connection before replying because its
// IdentifyPeer called OpenProcess on the LocalSystem installer process.
func shouldRetryStopDaemonInUserSession(err error) bool {
	return errors.Is(err, windows.ERROR_BROKEN_PIPE) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

func stopClientDaemonAsSessionUser(sessionID uint32) error {
	var token windows.Token
	if err := windows.WTSQueryUserToken(sessionID, &token); err != nil {
		return fmt.Errorf("query user token for session %d: %w", sessionID, err)
	}
	defer token.Close()
	executable, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve installer helper path: %w", err)
	}
	appName, err := windows.UTF16PtrFromString(executable)
	if err != nil {
		return err
	}
	cmdLine, err := windows.UTF16PtrFromString(fmt.Sprintf(`"%s" stop-session-daemon`, executable))
	if err != nil {
		return err
	}
	desktop, err := windows.UTF16PtrFromString(`winsta0\default`)
	if err != nil {
		return err
	}
	var stderrRead, stderrWrite windows.Handle
	sa := windows.SecurityAttributes{
		Length:        uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		InheritHandle: 1,
	}
	if err := windows.CreatePipe(&stderrRead, &stderrWrite, &sa, 0); err != nil {
		return fmt.Errorf("create stderr pipe for session-user stop helper in session %d: %w", sessionID, err)
	}
	if err := windows.SetHandleInformation(stderrRead, windows.HANDLE_FLAG_INHERIT, 0); err != nil {
		_ = windows.CloseHandle(stderrRead)
		_ = windows.CloseHandle(stderrWrite)
		return fmt.Errorf("configure stderr pipe for session-user stop helper in session %d: %w", sessionID, err)
	}
	var startupInfo windows.StartupInfo
	startupInfo.Cb = uint32(unsafe.Sizeof(startupInfo))
	startupInfo.Desktop = desktop
	startupInfo.Flags = windows.STARTF_USESTDHANDLES
	startupInfo.StdErr = stderrWrite
	var processInfo windows.ProcessInformation
	if err := windows.CreateProcessAsUser(
		token,
		appName,
		cmdLine,
		nil,
		nil,
		true,
		windows.CREATE_NO_WINDOW,
		nil,
		nil,
		&startupInfo,
		&processInfo,
	); err != nil {
		_ = windows.CloseHandle(stderrRead)
		_ = windows.CloseHandle(stderrWrite)
		return fmt.Errorf("start session-user stop helper in session %d: %w", sessionID, err)
	}
	_ = windows.CloseHandle(stderrWrite)
	stderrDone := make(chan []byte, 1)
	go func() {
		file := os.NewFile(uintptr(stderrRead), "stop-session-daemon-stderr")
		defer file.Close()
		data, _ := io.ReadAll(io.LimitReader(file, maxSessionHelperStderrBytes))
		stderrDone <- data
	}()
	defer windows.CloseHandle(processInfo.Thread)
	defer windows.CloseHandle(processInfo.Process)
	readStderr := func() string {
		select {
		case data := <-stderrDone:
			return formatSessionHelperStderr(data)
		case <-time.After(2 * time.Second):
			return ""
		}
	}
	event, err := windows.WaitForSingleObject(processInfo.Process, 30000)
	if err != nil {
		return fmt.Errorf("wait for session-user stop helper: %w", err)
	}
	if event != windows.WAIT_OBJECT_0 {
		_ = windows.TerminateProcess(processInfo.Process, 1)
		if detail := readStderr(); detail != "" {
			return fmt.Errorf("session-user stop helper timed out in session %d (wait result %d): %s", sessionID, event, detail)
		}
		return fmt.Errorf("session-user stop helper timed out in session %d (wait result %d)", sessionID, event)
	}
	var exitCode uint32
	if err := windows.GetExitCodeProcess(processInfo.Process, &exitCode); err != nil {
		return fmt.Errorf("read session-user stop helper exit code: %w", err)
	}
	if exitCode != 0 {
		if detail := readStderr(); detail != "" {
			return fmt.Errorf("session-user stop helper exited with code %d in session %d: %s", exitCode, sessionID, detail)
		}
		return fmt.Errorf("session-user stop helper exited with code %d in session %d", exitCode, sessionID)
	}
	_ = readStderr()
	return nil
}

const maxSessionHelperStderrBytes = 4096

func formatSessionHelperStderr(raw []byte) string {
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		kept = append(kept, trimmed)
	}
	return strings.Join(kept, " | ")
}

func stopClientDaemonInSession(sessionID uint32) error {
	return stopClientDaemonAt(ClientSocketForSession(sessionID))
}

func stopClientDaemonAt(socket string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	return ipc.StopDaemonForMaintenance(ctx, socket)
}
