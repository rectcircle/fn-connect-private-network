//go:build windows

package main

import (
	"os"

	"golang.org/x/sys/windows"
)

func defaultPlatformSocketPath() string {
	var session uint32
	_ = windows.ProcessIdToSessionId(uint32(os.Getpid()), &session)
	return windowsClientPipePath(session)
}
