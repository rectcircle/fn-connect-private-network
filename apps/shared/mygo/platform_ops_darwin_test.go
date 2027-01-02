//go:build darwin

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIsRunningInMacOSAppBundle(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		{"/Applications/FnCPN.app/Contents/MacOS/FnCPN", true},
		{"/tmp/dev/FnCPN.app/Contents/MacOS/FnCPN", true},
		{"/Users/test/fn-connect/apps/shared/mygo/mygo", false},
		{"/tmp/FnCPN.app/Contents/Resources/fncpn", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := isRunningInMacOSAppBundle(tc.path); got != tc.want {
			t.Errorf("isRunningInMacOSAppBundle(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}

func TestSMAppServiceSymbolResolution(t *testing.T) {
	status, err := smAppServiceStatus()
	if err != nil {
		t.Fatalf("smAppServiceStatus failed: %v", err)
	}
	if status < smAppServiceStatusNotRegistered || status > smAppServiceStatusNotFound {
		t.Fatalf("unexpected SMAppService status value: %d", status)
	}
}

func TestRemoveLegacyAutoStartPlistAt(t *testing.T) {
	dir := t.TempDir()
	plist := filepath.Join(dir, "cn.rectcircle.fncpn.ui.autostart.plist")
	if err := removeLegacyAutoStartPlistAt(plist); err != nil {
		t.Fatalf("absent plist should return nil, got %v", err)
	}
	if err := os.WriteFile(plist, []byte("<plist/>"), 0o600); err != nil {
		t.Fatalf("write temp plist: %v", err)
	}
	if err := removeLegacyAutoStartPlistAt(plist); err != nil {
		t.Fatalf("remove existing plist failed: %v", err)
	}
	if _, err := os.Stat(plist); !os.IsNotExist(err) {
		t.Fatalf("expected plist to be removed, stat err = %v", err)
	}
}
