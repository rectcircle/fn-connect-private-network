//go:build !darwin && !windows

package main

import (
	"context"
	"errors"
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

type noopPlatformOps struct{}

func newPlatformOps() platformOps { return noopPlatformOps{} }

func (noopPlatformOps) IsAutoStartEnabled() bool                       { return false }
func (noopPlatformOps) SetAutoStart(bool) error                        { return nil }
func (noopPlatformOps) OpenURL(string) error                           { return errors.New("unsupported") }
func (noopPlatformOps) OpenLogsDir() error                             { return errors.New("unsupported") }
func (noopPlatformOps) CopyText(string) error                          { return errors.New("unsupported") }
func (noopPlatformOps) NotifyPrivilegedUnavailable(string, string)     {}
func (noopPlatformOps) RepairPrivilegedService(context.Context) error  { return errors.New("unsupported") }
func (noopPlatformOps) CanRepairPrivilegedService() bool               { return false }
