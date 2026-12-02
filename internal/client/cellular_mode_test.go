package client

import (
	"context"
	"errors"
	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestCellularPreferenceFollowsSystemAndPersistsOverrideWithoutRewritingIdentity(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	m.smartSupported = true
	cfg, _ := m.store.Load()
	if err := m.persistSmartMode(cfg.FNID, "smart"); err != nil {
		t.Fatal(err)
	}
	if err := m.store.saveEntry(cfg.FNID, model.CloudflareEntry{IPVersion: "4", IP: "103.31.4.209", Source: "manual"}); err != nil {
		t.Fatal(err)
	}
	smartBefore, _ := os.ReadFile(m.smartPath())
	entryBefore, _ := os.ReadFile(m.store.entryPath())
	before, _ := os.ReadFile(m.store.path)
	restricted := false
	m.cellularNetwork = func() bool { return restricted }
	if v := m.cellularView(); v.Mode != "auto" || v.Enabled {
		t.Fatal(v)
	}
	restricted = true
	if !m.cellularEnabled() {
		t.Fatal("system flag ignored")
	}
	for _, mode := range []string{"off", "on", "auto"} {
		if _, err := m.SetCellularMode(t.Context(), cfg.FNID, mode); err != nil {
			t.Fatal(err)
		}
		v := m.cellularView()
		if v.Mode != mode || v.Enabled != (mode != "off") {
			t.Fatal(v)
		}
	}
	smartAfter, _ := os.ReadFile(m.smartPath())
	entryAfter, _ := os.ReadFile(m.store.entryPath())
	if string(smartBefore) != string(smartAfter) || string(entryBefore) != string(entryAfter) {
		t.Fatal("cellular preference rewrote existing schema-one entries")
	}
	after, _ := os.ReadFile(m.store.path)
	if string(before) != string(after) {
		t.Fatal("cellular preference rewrote identity")
	}
	copyManager, _, _, _, _ := coordinationFixture(t)
	copyManager.store = m.store
	copyManager.cellularNetwork = func() bool { return false }
	if v := copyManager.cellularView(); v.Mode != "auto" || v.Enabled {
		t.Fatal("preference restart/follow-system failed", v)
	}
	if _, err := m.SetCellularMode(t.Context(), "other", "on"); err == nil {
		t.Fatal("stale NAS action accepted")
	}
	if err := writeClientFileAtomic(m.cellularPath(), []byte(`{"version":99,"mode":"off"}`)); err != nil {
		t.Fatal(err)
	}
	if !m.cellularEnabled() {
		t.Fatal("bad preference allowed bulk automatic transfers")
	}
	badBefore, _ := os.ReadFile(m.cellularPath())
	if _, err := m.SetCellularMode(t.Context(), cfg.FNID, "on"); err == nil {
		t.Fatal("unknown preference schema was overwritten")
	}
	badAfter, _ := os.ReadFile(m.cellularPath())
	if string(badBefore) != string(badAfter) {
		t.Fatal("unknown preference schema changed")
	}

}

func TestCellularNewConnectionUsesSharedQuickPoolDespiteStoredProfile(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	m.smartSupported = true
	m.cellularNetwork = func() bool { return true }
	cfg, _ := m.store.Load()
	m.smartMeasure = func(context.Context, func(CloudflareEntryStatus) error, bool, string) error {
		t.Error("cellular connection ran throughput measurement")
		return errors.New("forbidden")
	}
	var probes atomic.Int32
	m.cfPublicProbe = func(_ context.Context, ip string) (cf.ClientProbe, error) {
		probes.Add(1)
		return cf.ClientProbe{IP: ip, RTT: time.Millisecond}, nil
	}
	for range 2 {
		ctx, err := m.cloudflareDestination(t.Context(), cfg.FNID, "wss://example.trycloudflare.com/relay/v1/wireguard")
		if err != nil {
			t.Fatal(err)
		}
		selection := ctx.Value(cloudflareDestinationKey{}).(*cfDialSelection)
		if len(selection.ips) == 0 {
			t.Fatal("no usable cellular entry")
		}
		selection.actual = selection.ips[0]
		m.recordConnectedEntry(ctx, cfg.FNID, selection, true)
	}
	const measuredIP = "103.31.4.209"
	if err := m.saveSmartProfile(cfg.FNID, m.smartNetwork(), measuredIP, CloudflareEntryStatus{Candidates: []string{measuredIP}}, true); err != nil {
		t.Fatal(err)
	}
	ctx, err := m.cloudflareDestination(t.Context(), cfg.FNID, "wss://example.trycloudflare.com/relay/v1/wireguard")
	if err != nil {
		t.Fatal(err)
	}
	if selection := ctx.Value(cloudflareDestinationKey{}).(*cfDialSelection); len(selection.ips) != 1 || selection.ips[0] != measuredIP {
		t.Fatal("metered connection did not prioritize measured entry", selection.ips)
	}
	const fallbackIP = "103.31.4.210"
	if err := m.saveSmartProfile(cfg.FNID, m.smartNetwork(), fallbackIP, CloudflareEntryStatus{Candidates: []string{fallbackIP}}, false); err != nil {
		t.Fatal(err)
	}
	ctx, err = m.cloudflareDestination(t.Context(), cfg.FNID, "wss://example.trycloudflare.com/relay/v1/wireguard")
	if err != nil {
		t.Fatal(err)
	}
	if selection := ctx.Value(cloudflareDestinationKey{}).(*cfDialSelection); len(selection.ips) != 1 || selection.ips[0] != measuredIP {
		t.Fatal("temporary fallback replaced measured entry", selection.ips)
	}

	if count := probes.Load(); count != 2*publicEntryPoolSize {
		t.Fatal("expected one full screening per new connection", count)
	}
	p, err := m.smartProfile(cfg.FNID, m.smartNetwork())
	if err != nil || p.IP != fallbackIP || p.PreferredIP != measuredIP {
		t.Fatal(p, err)
	}
	preview, err := m.MeasurementPreview(t.Context(), MeasurementPreviewRequest{Kind: "entry"})
	if err != nil || !strings.Contains(strings.Join(preview.Messages, ""), "额外流量") {
		t.Fatal(preview, err)
	}
}

func TestCellularBlocksBackgroundAndCancelsOnlyAutomaticMeasurement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, _, _, _, _ := coordinationFixture(t)
		m.smartSupported = true
		var restricted atomic.Bool
		m.cellularNetwork = restricted.Load
		m.smartMeasure = func(ctx context.Context, _ func(CloudflareEntryStatus) error, _ bool, _ string) error {
			restricted.Store(true)
			<-ctx.Done()
			return ctx.Err()
		}
		ctx := context.WithValue(t.Context(), automaticEntrySelectionKey{}, true)
		err := m.measureSmartEntry(ctx, func(CloudflareEntryStatus) error { return nil }, true, "")
		if err == nil || !strings.Contains(err.Error(), "节省流量") {
			t.Fatal(err)
		}
		called := false
		m.smartMeasure = func(context.Context, func(CloudflareEntryStatus) error, bool, string) error {
			called = true
			return nil
		}
		if err := m.optimizeSmart(t.Context(), "background", true, func(CloudflareEntryStatus) error { return nil }); err != nil || called {
			t.Fatal("background measurement was not blocked", err, called)
		}
		if err := m.measureSmartEntry(t.Context(), func(CloudflareEntryStatus) error { return nil }, false, ""); err != nil || !called {
			t.Fatal("explicit measurement was blocked", err)
		}
	})
}

func TestCellularManualEmptyEntryAlsoAvoidsAutomaticThroughput(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	m.cellularNetwork = func() bool { return true }
	cfg, _ := m.store.Load()
	m.smartMeasure = func(context.Context, func(CloudflareEntryStatus) error, bool, string) error {
		t.Error("empty manual entry ran throughput")
		return errors.New("forbidden")
	}
	m.cfPublicProbe = func(_ context.Context, ip string) (cf.ClientProbe, error) {
		if strings.Contains(ip, ":") {
			return cf.ClientProbe{}, errors.New("no IPv6")
		}
		return cf.ClientProbe{IP: ip, RTT: time.Millisecond}, nil
	}
	ctx, err := m.cloudflareDestination(t.Context(), cfg.FNID, "wss://example.trycloudflare.com/relay/v1/wireguard")
	if err != nil {
		t.Fatal(err)
	}
	selection := ctx.Value(cloudflareDestinationKey{}).(*cfDialSelection)
	selection.actual = selection.ips[0]
	m.recordConnectedEntry(ctx, cfg.FNID, selection, false)
	saved, _ := m.store.loadEntry(cfg.FNID)
	if saved.IP == "" || saved.Source != "manual" {
		t.Fatal(saved)
	}
}

func TestCellularPreferenceCanBeEnabledBeforeNASLogin(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	if err := os.Remove(m.store.path); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetCellularMode(t.Context(), "", "on"); err != nil {
		t.Fatal(err)
	}
	if !m.cellularEnabled() {
		t.Fatal("pre-login preference was not saved")
	}
	if _, err := os.Stat(m.store.path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("preference created an identity", err)
	}
}

func TestCellularPreferenceDoesNotContactOfflineManualNAS(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	m.smartSupported = true
	cfg, _ := m.store.Load()
	if err := m.persistSmartMode(cfg.FNID, "manual"); err != nil {
		t.Fatal(err)
	}
	m.remote = func(string, []Cookie, func([]Cookie) error) (RemoteService, error) {
		t.Error("cellular preference contacted NAS")
		return nil, errors.New("offline")
	}
	view, err := m.SetCellularMode(t.Context(), cfg.FNID, "on")
	if err != nil || !view.Enabled || view.Mode != "on" {
		t.Fatal(view, err)
	}
}

func TestNetworkManagerMeteredReply(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want bool
	}{{"u 1\n", true}, {"u 3", true}, {"u 0", false}, {"u 2", false}, {"u 4", false}, {"s 1", false}, {"u 13", false}, {"", false}} {
		if got := networkManagerMetered(tc.raw); got != tc.want {
			t.Fatalf("%q: %v", tc.raw, got)
		}
	}
}
