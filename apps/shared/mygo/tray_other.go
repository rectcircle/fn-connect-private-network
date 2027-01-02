//go:build !darwin

package main

const trayAutosaveID = "cn.rectcircle.fncpn.tray"

func syncPlatformTrayMenu(string, string, bool) {}
