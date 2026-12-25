//go:build darwin

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
)

type platformOps interface {
	IsAutoStartEnabled() bool
	SetAutoStart(enabled bool) error
	OpenURL(rawURL string) error
	OpenLogsDir() error
	CopyText(text string) error
	NotifyPrivilegedUnavailable(title, body string)
	RepairPrivilegedService(ctx context.Context) error
	CanRepairPrivilegedService() bool
}

const (
	smAppServiceStatusNotRegistered    int64 = 0
	smAppServiceStatusEnabled          int64 = 1
	smAppServiceStatusRequiresApproval int64 = 2
	smAppServiceStatusNotFound         int64 = 3
)

var (
	smLoadOnce             sync.Once
	smLoadErr              error
	selMainAppService      = objc.RegisterName("mainAppService")
	selSMStatus            = objc.RegisterName("status")
	selRegisterAndError    = objc.RegisterName("registerAndReturnError:")
	selUnregisterAndError  = objc.RegisterName("unregisterAndReturnError:")
	selLocalizedDesc       = objc.RegisterName("localizedDescription")
	legacyAutoStartCleanup sync.Once
)

func loadServiceManagement() error {
	smLoadOnce.Do(func() {
		_, smLoadErr = purego.Dlopen(
			"/System/Library/Frameworks/ServiceManagement.framework/ServiceManagement",
			purego.RTLD_LAZY,
		)
	})
	return smLoadErr
}

func smAppServiceMainApp() (objc.ID, error) {
	if err := loadServiceManagement(); err != nil {
		return 0, fmt.Errorf("load ServiceManagement framework: %w", err)
	}
	cls := objc.GetClass("SMAppService")
	if cls == 0 {
		return 0, errors.New("SMAppService class unavailable")
	}
	svc := objc.Send[objc.ID](objc.ID(cls), selMainAppService)
	if svc == 0 {
		return 0, errors.New("SMAppService.mainAppService returned nil")
	}
	return svc, nil
}

func smAppServiceStatus() (int64, error) {
	svc, err := smAppServiceMainApp()
	if err != nil {
		return smAppServiceStatusNotFound, err
	}
	return objc.Send[int64](svc, selSMStatus), nil
}

func smAppServiceSetEnabled(enabled bool) error {
	svc, err := smAppServiceMainApp()
	if err != nil {
		return err
	}
	var nsErr objc.ID
	var ok bool
	if enabled {
		ok = objc.Send[bool](svc, selRegisterAndError, unsafe.Pointer(&nsErr))
	} else {
		ok = objc.Send[bool](svc, selUnregisterAndError, unsafe.Pointer(&nsErr))
	}
	if ok {
		return nil
	}
	if nsErr != 0 {
		desc := objcStringToGo(objc.Send[objc.ID](nsErr, selLocalizedDesc))
		if desc != "" {
			return errors.New(desc)
		}
	}
	if enabled {
		return errors.New("SMAppService register failed")
	}
	return errors.New("SMAppService unregister failed")
}

// isRunningInMacOSAppBundle reports whether exePath is located inside a macOS
// .app bundle (e.g. /Applications/FnCPN.app/Contents/MacOS/FnCPN).
func isRunningInMacOSAppBundle(exePath string) bool {
	cleaned := filepath.ToSlash(filepath.Clean(strings.TrimSpace(exePath)))
	return strings.Contains(cleaned, ".app/Contents/MacOS/")
}

func isCurrentProcessMacOSAppBundle() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	return isRunningInMacOSAppBundle(exe)
}

func removeLegacyAutoStartPlistAt(path string) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	if err := os.Remove(path); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	appLogger().Info("removed legacy autostart launchagent plist", "path", path)
	return nil
}

func cleanupLegacyAutoStartPlist() {
	p, err := macOSAutoStartPlistPath()
	if err != nil {
		return
	}
	if err := removeLegacyAutoStartPlistAt(p); err != nil {
		appLogger().Warn("remove legacy autostart plist failed", "path", p, "err", err)
	}
}

type darwinPlatformOps struct{}

func newPlatformOps() platformOps {
	if isCurrentProcessMacOSAppBundle() {
		legacyAutoStartCleanup.Do(cleanupLegacyAutoStartPlist)
	}
	return darwinPlatformOps{}
}

func macOSAutoStartPlistPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "LaunchAgents", "cn.rectcircle.fncpn.ui.autostart.plist"), nil
}

func (darwinPlatformOps) IsAutoStartEnabled() bool {
	if isCurrentProcessMacOSAppBundle() {
		status, err := smAppServiceStatus()
		if err != nil {
			appLogger().Warn("read SMAppService autostart status failed", "err", err)
			return false
		}
		return status == smAppServiceStatusEnabled
	}
	p, err := macOSAutoStartPlistPath()
	if err != nil {
		return false
	}
	_, err = os.Stat(p)
	return err == nil
}

func (darwinPlatformOps) SetAutoStart(enabled bool) error {
	if isCurrentProcessMacOSAppBundle() {
		cleanupLegacyAutoStartPlist()
		return smAppServiceSetEnabled(enabled)
	}
	p, err := macOSAutoStartPlistPath()
	if err != nil {
		return err
	}
	if !enabled {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>cn.rectcircle.fncpn.ui.autostart</string>
  <key>ProgramArguments</key><array><string>%s</string><string>--background</string></array>
  <key>RunAtLoad</key><true/>
</dict>
</plist>
`, exe)
	return os.WriteFile(p, []byte(plist), 0o600)
}

func (darwinPlatformOps) OpenURL(rawURL string) error {
	if strings.TrimSpace(rawURL) == "" {
		return errors.New("empty URL")
	}
	return exec.Command("/usr/bin/open", rawURL).Start()
}

func (darwinPlatformOps) OpenLogsDir() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dir := filepath.Join(home, "Library", "Logs", "FnCPN")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		appLogger().Warn("create logs directory failed", "dir", dir, "err", err)
	}
	return exec.Command("/usr/bin/open", dir).Start()
}

func (darwinPlatformOps) CopyText(text string) error {
	cmd := exec.Command("/usr/bin/pbcopy")
	cmd.Stdin = strings.NewReader(text)
	return cmd.Run()
}

func (darwinPlatformOps) NotifyPrivilegedUnavailable(title, body string) {
	go func() {
		if !mygo.NotificationsSupported() {
			return
		}
		if err := mygo.NewNotification(mygo.NotificationOptions{
			ID:    "fncpn.privileged.unavailable",
			Title: title,
			Body:  body,
		}).Show(); err != nil {
			appLogger().Warn("show privileged unavailable notification failed", "err", err)
		}
	}()
}

func (darwinPlatformOps) RepairPrivilegedService(context.Context) error {
	return errors.New("privileged service repair is only supported on Windows")
}

func (darwinPlatformOps) CanRepairPrivilegedService() bool { return false }
