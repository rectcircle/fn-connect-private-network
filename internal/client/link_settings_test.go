package client

import (
	"bytes"
	"context"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

func TestLinkSettingsPreserveIdentityAndRejectUnknownSchema(t *testing.T) {
	store := configuredManagerStore(t)
	before, err := os.ReadFile(store.path)
	if err != nil {
		t.Fatal(err)
	}
	links, err := store.loadLinks("home-nas")
	if err != nil || !slices.Equal(links, defaultLinks()) {
		t.Fatal(links, err)
	}
	wanted := []LinkPreference{{"fn-connect", false}, {"ipv6", true}}
	if err := store.saveLinks("home-nas", wanted); err != nil {
		t.Fatal(err)
	}
	if got, err := store.loadLinks("home-nas"); err != nil || !slices.Equal(got, normalizeLinks(wanted)) {
		t.Fatal(got, err)
	}
	if got, err := store.loadLinks("other-nas"); err != nil || !slices.Equal(got, defaultLinks()) {
		t.Fatal(got, err)
	}
	after, _ := os.ReadFile(store.path)
	if string(before) != string(after) {
		t.Fatal("link settings changed identity/configuration")
	}
	if err := store.saveLinks("home-nas", []LinkPreference{{"local", false}, {"ipv6", true}}); err == nil {
		t.Fatal("local was editable")
	}
	if err := os.WriteFile(store.path+".links", []byte(`{"version":99,"nas":{}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := store.saveLinks("home-nas", defaultLinks()); err == nil {
		t.Fatal("overwrote a future schema")
	}
}
func TestLinkPolicyAndForcedTestSelection(t *testing.T) {
	for _, tc := range []struct {
		name    string
		links   []LinkPreference
		force   string
		local   bool
		want    model.ClientState
		wantErr bool
	}{
		{"relay first", []LinkPreference{{"fn-connect", true}, {"ipv6", true}}, "", false, model.ClientRelay, false},
		{"ipv6 disabled", []LinkPreference{{"ipv6", false}, {"fn-connect", true}}, "", false, model.ClientRelay, false},
		{"local fixed first", []LinkPreference{{"fn-connect", true}, {"ipv6", true}}, "", true, model.ClientLocal, false},
		{"only local unavailable", []LinkPreference{{"ipv6", false}, {"fn-connect", false}}, "", false, model.ClientReconnecting, true},
		{"force relay bypasses local and disabled", []LinkPreference{{"ipv6", true}, {"fn-connect", false}}, "fn-connect", true, model.ClientRelay, false},
		{"force ipv6 never falls back", defaultLinks(), "ipv6", false, model.ClientReconnecting, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m, p, n, d, _ := coordinationFixture(t)
				p.reachable.Store(tc.local)
				if tc.force != "ipv6" {
					d.discover = func(context.Context) (Discovery, error) { return Discovery{IPv6: []string{"240e::1"}}, nil }
					m.ipv6RouteChecker = func(context.Context, netip.Addr, int) bool { return true }
				}
				if err := m.store.saveLinks("home-nas", tc.links); err != nil {
					t.Fatal(err)
				}
				ctx := t.Context()
				if tc.force != "" {
					ctx = context.WithValue(ctx, forcedLinkKey{}, tc.force)
				}
				cfg, _ := m.store.Load()
				err := m.connectWithConfig(ctx, *cfg)
				if (err != nil) != tc.wantErr || m.Status().State != tc.want {
					t.Fatalf("state=%s err=%v", m.Status().State, err)
				}
				if tc.name == "relay first" {
					m.mu.Lock()
					direct := m.direct
					m.mu.Unlock()
					if direct.Reason != "not_attempted" || direct.AttemptCount != 0 || direct.CandidateCount != 1 {
						t.Fatal("unattempted IPv6 stuck probing", direct)
					}
				}
				if tc.force == "ipv6" && m.bridge.(*coordinatedBridge).started.Load() != 0 {
					t.Fatal("IPv6 test fell back to relay")
				}
				if tc.force == "fn-connect" && !slices.Contains(m.lastPlan.AllowedIPs, "192.168.71.2/32") {
					t.Fatal("LAN test lacks temporary NAS host route")
				}
				if tc.want == model.ClientLocal && n.applies.Load() != 0 {
					t.Fatal("local selection applied a tunnel")
				}
			})
		})
	}
}

func TestSharedPreferencesRemainEditableWithoutConnectionAndPreserveIdentity(t *testing.T) {
	store := configuredManagerStore(t)
	if err := store.saveLinks("home-nas", []LinkPreference{{"fn-connect", true}, {"ipv6", true}}); err != nil {
		t.Fatal(err)
	}
	identity, _ := os.ReadFile(store.path)
	legacy, _ := os.ReadFile(store.path + ".links")
	directory := filepath.Join(t.TempDir(), "shared")
	if err := store.UseSharedLinkSettings(directory); err != nil {
		t.Fatal(err)
	}
	offline := SharedLinkSettingsStore(directory)
	settings, err := offline.LinkSettings(t.Context())
	if err != nil || settings.FNID != "home-nas" || settings.Links[0].Link != "fn-connect" {
		t.Fatal(settings, err)
	}
	settings.Links[0].Enabled = false
	if _, err := offline.SetLinkSettings(t.Context(), settings); err != nil {
		t.Fatal(err)
	}
	runtime, err := store.LinkSettings(t.Context())
	if err != nil || !slices.Equal(runtime.Links, settings.Links) {
		t.Fatal(runtime, err)
	}
	after, _ := os.ReadFile(store.path)
	old, _ := os.ReadFile(store.path + ".links")
	if !bytes.Equal(identity, after) || !bytes.Equal(legacy, old) {
		t.Fatal("identity or migration backup changed")
	}
	files, _ := os.ReadDir(directory)
	for _, file := range files {
		if file.Name() != "links.json" && file.Name() != "current-nas.json" && file.Name() != "links.lock" {
			t.Fatal("unexpected shared identity data", file.Name())
		}
	}
	if err := store.Clear(); err != nil {
		t.Fatal(err)
	}
	if _, err := offline.SetLinkSettings(t.Context(), settings); err == nil {
		t.Fatal("forgotten NAS remained editable")
	}
}

func TestSharedPreferencesRejectFutureReferenceSchemaWithoutOverwriting(t *testing.T) {
	store := configuredManagerStore(t)
	directory := t.TempDir()
	path := filepath.Join(directory, "current-nas.json")
	future := []byte(`{"version":99,"fnId":"home-nas"}`)
	if err := os.WriteFile(path, future, 0600); err != nil {
		t.Fatal(err)
	}
	if err := store.UseSharedLinkSettings(directory); err == nil {
		t.Fatal("accepted future reference schema")
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(future, after) {
		t.Fatal("overwrote future reference schema")
	}
}

func TestReconcileClosesDisabledPathBeforeTryingAlternatives(t *testing.T) {
	m, _, network, _, _ := coordinationFixture(t)
	cfg, err := m.store.Load()
	if err != nil || !cfg.AutoConnect {
		t.Fatal("fixture requires automatic connection", err)
	}
	bridge := m.bridge.(*coordinatedBridge)
	bridge.connected.Store(true)
	m.setStatus(model.ClientRelay, "fn-connect", "", nil)
	_, err = m.SetLinkSettings(t.Context(), LinkSettings{FNID: cfg.FNID, Links: []LinkPreference{
		{"ipv6", true}, {"cloudflare", true}, {"fn-connect", false},
	}})
	if err != nil {
		t.Fatal(err)
	}
	m.remote = func(string, []Cookie, func([]Cookie) error) (RemoteService, error) {
		if bridge.Connected() || network.removes.Load() == 0 || m.Status().Path != "" {
			t.Error("disabled relay still active when trying replacement")
		}
		return nil, model.NewError(model.ErrorUnavailable, "NAS unavailable", true)
	}
	if err := m.runConnectionWork(t.Context(), workReconcile, nil); err == nil {
		t.Fatal("expected replacement to fail")
	}
	if bridge.Connected() || network.removes.Load() != 1 || m.Status().Path != "" {
		t.Fatal("disabled relay remained active after replacement failed")
	}
}
