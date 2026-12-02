//go:build (!darwin && !linux && !windows) || (darwin && (!cgo || ios)) || android || harmonyos

package client

// Explicit preferences remain usable when system path flags are unavailable.
func systemCellularNetwork() bool { return false }
