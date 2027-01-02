//go:build !darwin

package main

import "github.com/egoist/mygo"

func flushOccludedWindowFrame(*mygo.Window) bool { return false }
