package client

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

func TestSmartFingerprintIgnoresDHCPAddressInterfaceIndexAndIPv6Capability(t *testing.T) {
	a := NetworkSnapshot{InterfaceName: "en0", InterfaceIndex: 1, Addresses: []netip.Addr{netip.MustParseAddr("192.168.1.2")}, Prefixes: []netip.Prefix{netip.MustParsePrefix("192.168.1.0/24")}}
	b := a
	b.InterfaceIndex = 7
	b.Addresses = []netip.Addr{netip.MustParseAddr("192.168.1.8")}
	b.HasPublicIPv6 = true
	if smartFingerprint(a, "gateway-A") != smartFingerprint(b, "gateway-A") {
		t.Fatal("DHCP churn created a new network")
	}
	if smartFingerprint(a, "gateway-A") == smartFingerprint(a, "gateway-B") {
		t.Fatal("different gateways combined")
	}
}
func TestSmartModeMigrationHistoryBoundAndIsolation(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	cfg, _ := m.store.Load()
	fixed := model.CloudflareEntry{IPVersion: "4", IP: "103.31.4.209", Source: "calibrated"}
	_ = m.store.saveEntry(cfg.FNID, fixed)
	mode, e := m.smartMode(cfg.FNID)
	if e != nil || mode != "manual" {
		t.Fatal(mode, e)
	}
	mode, e = m.smartMode("new-nas")
	if e != nil || mode != "smart" {
		t.Fatal(mode, e)
	}
	for i := 0; i < 8; i++ {
		m.smartRecord(cfg.FNID, fmt.Sprint(i), "old", "new", "保留当前入口")
	}
	for i := 0; i < 20; i++ {
		if e = m.saveSmartProfile(cfg.FNID, fmt.Sprint(i), "103.31.4.209", CloudflareEntryStatus{}, true); e != nil {
			t.Fatal(e)
		}
	}
	m.smartMu.Lock()
	file, e := m.readSmart()
	m.smartMu.Unlock()
	if e != nil || len(file.NAS[cfg.FNID].Records) != 5 || len(file.NAS[cfg.FNID].Profiles) != 16 || len(file.NAS["new-nas"].Records) != 0 {
		t.Fatal(file, e)
	}
	after, _ := m.store.loadEntry(cfg.FNID)
	if after != fixed {
		t.Fatal("smart history overwrote manual selection")
	}
}
func smartTestReport(current, next string, downloadCurrent, uploadCurrent, downloadNext, uploadNext float64) CloudflareEntryStatus {
	out := CloudflareEntryStatus{Stage: "completed", Settings: model.CloudflareEntry{IPVersion: "4", IP: next}, Candidates: []string{current, next}}
	for range 2 {
		out.Samples = append(out.Samples, cf.Sample{IP: current, Mbps: downloadCurrent, Complete: true}, cf.Sample{IP: next, Mbps: downloadNext, Complete: true})
		out.UploadSamples = append(out.UploadSamples, cf.Sample{IP: current, Mbps: uploadCurrent, Complete: true}, cf.Sample{IP: next, Mbps: uploadNext, Complete: true})
	}
	return out
}
func TestSmartSwitchRequiresMaterialGainAndDownloadDoesNotRegress(t *testing.T) {
	current, next := "103.31.4.209", "188.114.99.67"
	for _, c := range []struct {
		d, u float64
		want bool
	}{{110, 10, false}, {130, 10, true}, {90, 300, false}, {100, 200, true}} {
		out := smartTestReport(current, next, 100, 10, c.d, c.u)
		if got := smartBetter(out, current, next); got != c.want {
			t.Fatal(c, got)
		}
	}
}
func TestSmartOptimizationKeepsCurrentWhenGainIsTooSmallAndRecordsIt(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	m.smartSupported = true
	cfg, _ := m.store.Load()
	network := m.smartNetwork()
	old, next := "103.31.4.209", "188.114.99.67"
	_ = m.persistSmartMode(cfg.FNID, "smart")
	_ = m.saveSmartProfile(cfg.FNID, network, old, CloudflareEntryStatus{Candidates: []string{old}}, true)
	m.bridge = &RelayBridge{destination: old}
	m.smartMeasure = func(_ context.Context, emit func(CloudflareEntryStatus) error, _ bool, current string) error {
		if current != old {
			t.Error("current entry excluded")
		}
		return emit(smartTestReport(old, next, 100, 10, 110, 10))
	}
	if e := m.OptimizeSmartCloudflare(t.Context(), func(CloudflareEntryStatus) error { return nil }); e != nil {
		t.Fatal(e)
	}
	p, e := m.smartProfile(cfg.FNID, network)
	if e != nil || p.IP != old {
		t.Fatal(p, e)
	}
	view, e := m.smartView(cfg.FNID)
	if e != nil || len(view.Records) != 1 || view.Records[0].Outcome != "保留当前入口" {
		t.Fatal(view, e)
	}
	m.smartMu.Lock()
	nextTime := m.smartNext
	m.smartMu.Unlock()
	if time.Until(nextTime) < 29*time.Minute {
		t.Fatal("missing optimization cooldown")
	}
}

func TestSmartBackgroundNeverPingsDuringTransferAndRequiresRepeatedPoorResponses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, _, _, _, _ := coordinationFixture(t)
		m.smartSupported = true
		cfg, _ := m.store.Load()
		old, next := "103.31.4.209", "188.114.99.67"
		_ = m.persistSmartMode(cfg.FNID, "smart")
		_ = m.saveSmartProfile(cfg.FNID, m.smartNetwork(), old, CloudflareEntryStatus{Candidates: []string{old}}, true)
		b := &RelayBridge{destination: old, shared: &sharedClientRelay{}}
		b.connected.Store(true)
		m.bridge = b
		m.setStatus(model.ClientRelay, "cloudflare", "utun-test", nil)
		var pings, measurements atomic.Int32
		b.sharedPing = func(context.Context) (time.Duration, error) {
			pings.Add(1)
			if pings.Load() <= 3 {
				return 100 * time.Millisecond, nil
			}
			return 500 * time.Millisecond, nil
		}
		m.smartMeasure = func(_ context.Context, emit func(CloudflareEntryStatus) error, _ bool, _ string) error {
			measurements.Add(1)
			return emit(smartTestReport(old, next, 100, 10, 110, 10))
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { defer close(done); m.runSmartEntries(ctx) }()
		synctest.Wait()
		for range 12 {
			b.shared.tx.Add(1 << 20)
			time.Sleep(10 * time.Second)
			synctest.Wait()
		}
		if pings.Load() != 0 || measurements.Load() != 0 {
			t.Fatal("background interfered with active transfer", pings.Load(), measurements.Load())
		}
		time.Sleep(90 * time.Second)
		synctest.Wait()
		if pings.Load() < 3 || measurements.Load() != 0 {
			t.Fatal("normal low traffic classified as bad bandwidth", pings.Load(), measurements.Load())
		}
		time.Sleep(90 * time.Second)
		synctest.Wait()
		if measurements.Load() != 1 {
			t.Fatal("repeated degradation did not schedule one optimization", pings.Load(), measurements.Load())
		}
		cancel()
		<-done
	})
}

func TestSmartFirstConnectionInsideLinkTestDoesNotNestMeasurements(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	m.smartSupported = true
	m.measurementActive.Store(true)
	cfg, _ := m.store.Load()
	configuration := cfg.Configuration
	configuration.Cloudflare = model.CloudflareStatus{Enabled: true, State: "ready", InstanceID: "shared", RelayURL: "wss://shared.trycloudflare.com/relay/v1/wireguard"}
	m.remote = func(string, []Cookie, func([]Cookie) error) (RemoteService, error) {
		return &poolRemote{fakeRemoteService: &fakeRemoteService{configuration: configuration}}, nil
	}
	m.smartMeasure = func(context.Context, func(CloudflareEntryStatus) error, bool, string) error {
		t.Fatal("nested full measurement")
		return nil
	}
	m.operation.Lock()
	ctx, err := m.cloudflareDestination(t.Context(), cfg.FNID, configuration.Cloudflare.RelayURL)
	m.operation.Unlock()
	if err != nil || !m.measurementActive.Load() {
		t.Fatal("outer measurement lease lost", err)
	}
	selection := ctx.Value(cloudflareDestinationKey{}).(*cfDialSelection)
	if selection.quick == nil || len(selection.ips) == 0 {
		t.Fatal("link test did not receive quick candidates")
	}
}

func TestSmartHealthyReconciliationDoesNotActivelyProbeDuringTransfer(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	m.smartSupported = true
	cfg, _ := m.store.Load()
	_ = m.persistSmartMode(cfg.FNID, "smart")
	_ = m.saveSmartProfile(cfg.FNID, m.smartNetwork(), "103.31.4.209", CloudflareEntryStatus{Candidates: []string{"103.31.4.209"}}, true)
	relay := "wss://shared.trycloudflare.com/relay/v1/wireguard"
	b := &RelayBridge{destination: "103.31.4.209", relayURL: relay, shared: &sharedClientRelay{}}
	b.connected.Store(true)
	m.bridge = b
	snapshot, _ := m.probe.Snapshot()
	m.lastNetworkFingerprint = snapshot.Fingerprint()
	m.setStatus(model.ClientRelay, "cloudflare", "utun-test", nil)
	m.cfEntryProbe = func(context.Context, string, string, string, []byte) (cf.ClientProbe, error) {
		t.Fatal("healthy transfer triggered active probe")
		return cf.ClientProbe{}, nil
	}
	if _, err := m.cloudflareDestination(t.Context(), cfg.FNID, relay); err != nil {
		t.Fatal(err)
	}
}

func TestSmartFailedFinalValidationIsRecordedAndDoesNotChangeEntry(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	m.smartSupported = true
	cfg, _ := m.store.Load()
	network := m.smartNetwork()
	_ = m.persistSmartMode(cfg.FNID, "smart")
	_ = m.saveSmartProfile(cfg.FNID, network, "103.31.4.209", CloudflareEntryStatus{}, true)
	b := &RelayBridge{destination: "103.31.4.209"}
	b.connected.Store(true)
	m.bridge = b
	m.smartMeasure = func(_ context.Context, emit func(CloudflareEntryStatus) error, _ bool, _ string) error {
		return emit(CloudflareEntryStatus{Stage: "completed", ApplyBlocked: true, Error: "authorization expired"})
	}
	if err := m.OptimizeSmartCloudflare(t.Context(), func(CloudflareEntryStatus) error { return nil }); err == nil {
		t.Fatal("blocked validation reported as healthy optimization")
	}
	p, _ := m.smartProfile(cfg.FNID, network)
	view, _ := m.smartView(cfg.FNID)
	if p.IP != "103.31.4.209" || len(view.Records) != 1 || view.Records[0].Outcome != "未切换：authorization expired" {
		t.Fatal(p, view)
	}
}

func TestEnableSmartModeKeepsCurrentEntryWithoutWaitingForMeasurement(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	m.smartSupported = true
	cfg, err := m.store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if err := m.persistSmartMode(cfg.FNID, "manual"); err != nil {
		t.Fatal(err)
	}
	const ip = "103.31.4.209"
	bridge := &RelayBridge{destination: ip}
	bridge.connected.Store(true)
	m.bridge = bridge
	m.setStatus(model.ClientRelay, "cloudflare", "utun-test", nil)
	m.smartMeasure = func(context.Context, func(CloudflareEntryStatus) error, bool, string) error {
		t.Fatal("mode switch waited for measurement")
		return nil
	}
	result, err := m.setSmartMode(t.Context(), cfg.FNID, "smart")
	if err != nil || result.Smart == nil || result.Smart.Mode != "smart" || result.ActualIP != ip {
		t.Fatalf("unexpected mode switch result: %+v, %v", result, err)
	}
	profile, err := m.smartProfile(cfg.FNID, m.smartNetwork())
	if err != nil || profile.IP != ip || profile.Optimized != "" {
		t.Fatalf("current entry should be remembered pending optimization: %+v, %v", profile, err)
	}
}

func TestPublicEntryScreeningDoesNotOpenNASConnection(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	m.smartSupported = true
	m.remote = func(string, []Cookie, func([]Cookie) error) (RemoteService, error) {
		t.Error("public entry screening opened a NAS connection")
		return nil, fmt.Errorf("NAS unavailable")
	}
	m.cfPublicProbe = func(_ context.Context, ip string) (cf.ClientProbe, error) {
		return cf.ClientProbe{IP: ip}, nil
	}
	refreshed, err := m.RefreshCloudflareEntry(t.Context(), "4")
	if err != nil || len(refreshed.Candidates) == 0 {
		t.Fatalf("public refresh failed: %+v, %v", refreshed, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	err = m.OptimizeCloudflareEntry(ctx, func(row CloudflareEntryStatus) error {
		if row.Stage == "testing" {
			cancel()
			return ctx.Err()
		}
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected public optimizer to reach testing without a NAS connection: %v", err)
	}
}

func TestSmartHealthyIdleNeverOptimizesBecauseOfAgeOrMissingTimestamp(t *testing.T) {
	for _, optimized := range []bool{false, true} {
		name := "no-complete-measurement"
		if optimized {
			name = "old-measurement"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m, _, _, _, _ := coordinationFixture(t)
				m.smartSupported = true
				m.smartIdentity = func() string { return "stable-network" }
				cfg, _ := m.store.Load()
				old := "103.31.4.209"
				if err := m.persistSmartMode(cfg.FNID, "smart"); err != nil {
					t.Fatal(err)
				}
				if err := m.saveSmartProfile(cfg.FNID, m.smartNetwork(), old, CloudflareEntryStatus{Candidates: []string{old}}, optimized); err != nil {
					t.Fatal(err)
				}
				bridge := &RelayBridge{destination: old, shared: &sharedClientRelay{}}
				bridge.connected.Store(true)
				m.bridge = bridge
				m.setStatus(model.ClientRelay, "cloudflare", "utun-test", nil)
				var pings, measurements atomic.Int32
				bridge.sharedPing = func(context.Context) (time.Duration, error) { pings.Add(1); return 100 * time.Millisecond, nil }
				m.smartMeasure = func(context.Context, func(CloudflareEntryStatus) error, bool, string) error {
					measurements.Add(1)
					return errors.New("unexpected optimization")
				}
				ctx, cancel := context.WithCancel(t.Context())
				done := make(chan struct{})
				go func() { defer close(done); m.runSmartEntries(ctx) }()
				synctest.Wait()
				time.Sleep(8 * time.Hour)
				synctest.Wait()
				cancel()
				<-done
				if pings.Load() == 0 || measurements.Load() != 0 {
					t.Fatalf("healthy idle: pings %d, measurements %d", pings.Load(), measurements.Load())
				}
			})
		})
	}
}

func TestSmartNetworkUsesPhysicalIdentityWithoutARPOrDefaultRouteCommands(t *testing.T) {
	a := NetworkSnapshot{InterfaceName: "en0", Prefixes: []netip.Prefix{netip.MustParsePrefix("192.168.1.2/24")}, Links: []PhysicalLink{{Name: "en0", Identity: "router=192.168.1.1;signature=network-A"}}}
	b := a
	b.Prefixes = []netip.Prefix{netip.MustParsePrefix("192.168.1.99/24")}
	b.Links = append([]PhysicalLink{}, a.Links...)
	b.Links = append(b.Links, PhysicalLink{Name: "utun7", Identity: "vpn-default-route"})
	if smartFingerprint(a, "") != smartFingerprint(b, "") {
		t.Fatal("DHCP or VPN state changed the physical network identity")
	}
	b.Links[0].Identity = "router=192.168.1.1;signature=network-B"
	if smartFingerprint(a, "") == smartFingerprint(b, "") {
		t.Fatal("distinct physical network identities were combined")
	}
}

func TestStablePlatformEntryHintReusesProfileAcrossRuntimeChanges(t *testing.T) {
	a := NetworkSnapshot{InterfaceName: "wlan0", EntryIdentity: "android-entry-v1\ntransport:wifi\ngateway:192.168.1.1\nprefix:192.168.1.0/24", Prefixes: []netip.Prefix{netip.MustParsePrefix("192.168.1.2/24")}}
	b := a
	b.InterfaceIndex = 99
	b.Prefixes = []netip.Prefix{netip.MustParsePrefix("2001:db8:2::1/64")}
	b.Links = []PhysicalLink{{Name: "wlan0", Identity: "new-session-and-dns"}}
	if smartFingerprint(a, "") != smartFingerprint(b, "") {
		t.Fatal("stable platform cache hint was overridden by session data")
	}
	b.EntryIdentity += "different-gateway"
	if smartFingerprint(a, "") == smartFingerprint(b, "") {
		t.Fatal("different stable network hints were combined")
	}
}

type stableEntryProbe struct {
	LocalProbe
	snapshot NetworkSnapshot
}

func (p *stableEntryProbe) Snapshot() (NetworkSnapshot, error) { return p.snapshot, nil }
func TestAndroidStableHintHitsSavedEntryAfterReconnect(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	m.smartSupported = true
	cfg, _ := m.store.Load()
	p := &stableEntryProbe{LocalProbe: m.probe, snapshot: NetworkSnapshot{InterfaceName: "wlan0", InterfaceIndex: 4, EntryIdentity: "android-entry-v1\nwifi\n192.168.1.1\n192.168.1.0/24", Links: []PhysicalLink{{Name: "wlan0", Identity: "101:dns-A"}}}}
	m.probe = p
	if err := m.persistSmartMode(cfg.FNID, "smart"); err != nil {
		t.Fatal(err)
	}
	ip := "104.16.230.132"
	if err := m.saveSmartProfile(cfg.FNID, m.smartNetwork(), ip, CloudflareEntryStatus{Candidates: []string{ip}}, true); err != nil {
		t.Fatal(err)
	}
	p.snapshot.InterfaceIndex = 7
	p.snapshot.Links = []PhysicalLink{{Name: "wlan0", Identity: "202:dns-B"}}
	p.snapshot.Prefixes = []netip.Prefix{netip.MustParsePrefix("2001:db8:5::1/64")}
	m.cfPublicProbe = func(context.Context, string) (cf.ClientProbe, error) {
		t.Fatal("same network was screened again")
		return cf.ClientProbe{}, nil
	}
	m.smartMeasure = func(context.Context, func(CloudflareEntryStatus) error, bool, string) error {
		t.Fatal("same network was measured again")
		return nil
	}
	ctx, err := m.cloudflareDestination(t.Context(), cfg.FNID, "wss://entry.trycloudflare.com/relay/v1/wireguard")
	if err != nil {
		t.Fatal(err)
	}
	ips := ctx.Value(cloudflareDestinationKey{}).(*cfDialSelection).ips
	if len(ips) != 1 || ips[0] != ip {
		t.Fatal("cached entry not reused", ips)
	}
}
