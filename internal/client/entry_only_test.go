package client

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSharedEntryContextUsesNASReferenceWithoutIdentity(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	cfg, _ := m.store.Load()
	directory := t.TempDir()
	if err := m.store.UseSharedLinkSettings(directory); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(m.store.path)
	if err != nil {
		t.Fatal(err)
	}
	local := SharedEntrySettingsStore(directory)
	projected, err := local.Load()
	if err != nil || projected == nil || projected.FNID != cfg.FNID || projected.DeviceID != "" || projected.AutoConnect {
		t.Fatal(projected, err)
	}
	if err := local.Save(*projected); err == nil {
		t.Fatal("entry context overwrote identity")
	}
	if _, err := os.Stat(filepath.Join(directory, "client.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("app created a fake identity")
	}
	after, _ := os.ReadFile(m.store.path)
	if string(before) != string(after) {
		t.Fatal("provider identity changed")
	}
	m.store = local
	m.smartSupported = true
	m.remote = func(string, []Cookie, func([]Cookie) error) (RemoteService, error) {
		t.Fatal("entry settings requested credentials/NAS API")
		return nil, errors.New("forbidden")
	}
	for _, mode := range []string{"manual", "dns", "performance"} {
		if _, err := m.SetEntrySelection(context.Background(), cfg.FNID, mode); err != nil {
			t.Fatal(mode, err)
		}
		out, err := m.CloudflareEntry(t.Context())
		if err != nil || out.FNID != cfg.FNID {
			t.Fatal(mode, out, err)
		}
	}
}
func TestEntryCoreCommandBoundaryExcludesConnectionAndCredentials(t *testing.T) {
	for _, method := range []string{"connect", "retry", "authorize-native", "speedtest", "forget", "disconnect"} {
		if IsEntryOperation(method) {
			t.Fatal("entry-only boundary admitted", method)
		}
	}
	for _, method := range []string{"cloudflare-entry", "entry-selection", "optimize-cloudflare-entry", "optimize-smart-cloudflare", "set-cloudflare-entry"} {
		if !IsEntryOperation(method) {
			t.Fatal("entry operation missing", method)
		}
	}
}
