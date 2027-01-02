//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/egoist/mygo"
	"golang.org/x/sys/windows/registry"
)

const windowsRunKey = `Software\Microsoft\Windows\CurrentVersion\Run`
const windowsRunValue = "FnCPN"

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

type windowsPlatformOps struct{}

func newPlatformOps() platformOps { return windowsPlatformOps{} }

func (windowsPlatformOps) IsAutoStartEnabled() bool {
	key, err := registry.OpenKey(registry.CURRENT_USER, windowsRunKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer key.Close()
	val, _, err := key.GetStringValue(windowsRunValue)
	return err == nil && strings.TrimSpace(val) != ""
}

func (windowsPlatformOps) SetAutoStart(enabled bool) error {
	key, _, err := registry.CreateKey(registry.CURRENT_USER, windowsRunKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	if !enabled {
		if err := key.DeleteValue(windowsRunValue); err != nil && !errors.Is(err, registry.ErrNotExist) {
			return err
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return key.SetStringValue(windowsRunValue, fmt.Sprintf(`"%s" --background`, exe))
}

func (windowsPlatformOps) OpenURL(rawURL string) error {
	if strings.TrimSpace(rawURL) == "" {
		return errors.New("empty URL")
	}
	cmd := exec.Command("rundll32", "url.dll,FileProtocolHandler", rawURL)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.Start()
}

func (windowsPlatformOps) OpenLogsDir() error {
	localAppData := os.Getenv("LOCALAPPDATA")
	if localAppData == "" {
		return errors.New("LOCALAPPDATA is not set")
	}
	dir := filepath.Join(localAppData, "FnCPN", "Logs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		appLogger().Warn("create logs directory failed", "dir", dir, "err", err)
	}
	return exec.Command("explorer.exe", dir).Start()
}

func (windowsPlatformOps) CopyText(text string) error {
	cmd := exec.Command("clip")
	cmd.Stdin = strings.NewReader(text)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.Run()
}

func (windowsPlatformOps) NotifyPrivilegedUnavailable(title, body string) {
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

func (windowsPlatformOps) RepairPrivilegedService(ctx context.Context) error {
	// Request UAC elevation to start FnCPNClient service, matching apps/windows/main.cpp.
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-Command",
		`Start-Process -FilePath "sc.exe" -ArgumentList "start FnCPNClient" -Verb RunAs -Wait`)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.Run()
}

func (windowsPlatformOps) CanRepairPrivilegedService() bool { return true }
