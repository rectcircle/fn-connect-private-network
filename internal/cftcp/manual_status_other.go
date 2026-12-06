//go:build !linux

package cftcp

func ManualLoadState() string { return "" }

func BootLoadEnabled() bool { return false }
