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

type darwinPlatformOps struct{}

func newPlatformOps() platformOps { return darwinPlatformOps{} }

func macOSAutoStartPlistPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "LaunchAgents", "cn.rectcircle.fncpn.ui.autostart.plist"), nil
}

func (darwinPlatformOps) IsAutoStartEnabled() bool {
	p, err := macOSAutoStartPlistPath()
	if err != nil {
		return false
	}
	_, err = os.Stat(p)
	return err == nil
}

func (darwinPlatformOps) SetAutoStart(enabled bool) error {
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
