//go:build !linux

package server

import "os/exec"

func configureCloudflaredProcess(command *exec.Cmd) {}
