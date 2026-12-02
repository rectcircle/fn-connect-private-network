package client

import (
	"context"
	"encoding/base64"
	"errors"
	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
	"net/netip"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestEntryScreeningBoundsConcurrencyAndCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var active, peak atomic.Int32
		probe := func(ctx context.Context, ip string) (cf.ClientProbe, error) {
			n := active.Add(1)
			defer active.Add(-1)
			for old := peak.Load(); n > old; old = peak.Load() {
				if peak.CompareAndSwap(old, n) {
					break
				}
			}
			select {
			case <-ctx.Done():
				return cf.ClientProbe{}, ctx.Err()
			case <-time.After(time.Second):
				return cf.ClientProbe{IP: ip}, nil
			}
		}
		values, err := screenEntryPool(t.Context(), []string{"1", "2", "3", "4", "5", "6", "7"}, probe, func(int, int) error { return nil })
		if err != nil || len(values) != 7 || peak.Load() != 3 || active.Load() != 0 {
			t.Fatal(values, err, peak.Load())
		}
		_, err = screenEntryPool(t.Context(), []string{"1", "2", "3", "4"}, probe, func(int, int) error { return errors.New("observer closed") })
		if err == nil || active.Load() != 0 {
			t.Fatal(err, active.Load())
		}
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(time.Millisecond, cancel)
		_, err = screenEntryPool(ctx, []string{"1", "2", "3", "4"}, probe, func(int, int) error { return nil })
		if !errors.Is(err, context.Canceled) || active.Load() != 0 {
			t.Fatal(err)
		}
	})
}
func TestEntrySelectionPreservesCurrentAndDiverseFamiliesAndColos(t *testing.T) {
	probes := []cf.ClientProbe{{IP: "104.16.1.1", Location: "LAX", RTT: time.Millisecond}, {IP: "104.27.2.163", Location: "FRA", RTT: 2 * time.Millisecond}, {IP: "188.114.99.67", Location: "AMS", RTT: 3 * time.Millisecond}, {IP: "2606:4700::1", Location: "LAX", RTT: 4 * time.Millisecond}, {IP: "104.16.2.2", Location: "LAX", RTT: 5 * time.Millisecond}}
	got := selectEntryProbes(probes, "104.16.2.2", 4)
	if len(got) != 4 || got[0] != "104.16.2.2" || !slices.Contains(got, "2606:4700::1") || !slices.Contains(got, "104.27.2.163") || !slices.Contains(got, "188.114.99.67") {
		t.Fatal(got)
	}
}
func TestCachedExpandedEntriesStayNASNetworkAndTunnelScoped(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	cfg, _ := m.store.Load()
	snapshot, _ := m.probe.Snapshot()
	report := CloudflareEntryStatus{TunnelID: "one", NetworkFingerprint: snapshot.Fingerprint(), TestedAt: time.Now().UTC().Format(time.RFC3339), Candidates: []string{"104.27.2.163", "2606:4700::1", "127.0.0.1"}}
	if err := m.store.saveEntryReport(cfg.FNID, report); err != nil {
		t.Fatal(err)
	}
	if got := m.cachedEntryIPs(cfg.FNID, "one", "4"); len(got) != 1 || got[0] != "104.27.2.163" {
		t.Fatal(got)
	}
	if len(m.cachedEntryIPs(cfg.FNID, "two", "auto")) != 0 || len(m.cachedEntryIPs("other", "one", "auto")) != 0 {
		t.Fatal("cache leaked")
	}
	report.NetworkFingerprint = "other"
	m.store.saveEntryReport(cfg.FNID, report)
	if len(m.cachedEntryIPs(cfg.FNID, "one", "auto")) != 0 {
		t.Fatal("network cache leaked")
	}
}

type failedEntryResolver struct{}

func (failedEntryResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return nil, errors.New("DNS unavailable")
}
func TestExpandedEntryCanApplyAndConnectOutsideDNSWithFreshProbe(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	m.cfResolver = cfTestResolver{}
	cfg, _ := m.store.Load()
	snapshot, _ := m.probe.Snapshot()
	configuration := cfg.Configuration
	configuration.Cloudflare = model.CloudflareStatus{Enabled: true, State: "ready", InstanceID: "one", RelayURL: "wss://entry.trycloudflare.com/relay/v1/wireguard"}
	m.remote = func(string, []Cookie, func([]Cookie) error) (RemoteService, error) {
		return &poolRemote{fakeRemoteService: &fakeRemoteService{configuration: configuration}}, nil
	}
	expanded := "104.27.2.163"
	report := CloudflareEntryStatus{TunnelID: "one", NetworkFingerprint: snapshot.Fingerprint(), TestedAt: time.Now().UTC().Format(time.RFC3339), Candidates: []string{expanded}}
	m.store.saveEntryReport(cfg.FNID, report)
	calls := 0
	m.cfEntryProbe = func(_ context.Context, host, ip, device string, key []byte) (cf.ClientProbe, error) {
		calls++
		if host != "entry.trycloudflare.com" || ip != expanded || device != cfg.DeviceID || len(key) != 32 {
			t.Fatal("wrong probe identity")
		}
		return cf.ClientProbe{IP: ip}, nil
	}
	desired := model.CloudflareEntry{IPVersion: "4", IP: expanded}
	if _, err := m.SetCloudflareEntry(t.Context(), CloudflareEntryRequest{FNID: cfg.FNID, Settings: desired}); err != nil || calls != 1 {
		t.Fatal(err, calls)
	}
	for _, resolver := range []cf.Resolver{cfTestResolver{}, failedEntryResolver{}} {
		m.cfResolver = resolver
		ctx, err := m.cloudflareDestination(t.Context(), cfg.FNID, configuration.Cloudflare.RelayURL)
		if err != nil {
			t.Fatal(err)
		}
		selection, _ := ctx.Value(cloudflareDestinationKey{}).(*cfDialSelection)
		if selection == nil || selection.ips[0] != expanded {
			t.Fatal(selection)
		}
	}
	m.cfResolver = cfTestResolver{}
	m.cfEntryProbe = func(context.Context, string, string, string, []byte) (cf.ClientProbe, error) {
		return cf.ClientProbe{}, errors.New("NAS proof failed")
	}
	before, _ := m.store.loadEntry(cfg.FNID)
	if _, err := m.SetCloudflareEntry(t.Context(), CloudflareEntryRequest{FNID: cfg.FNID, Settings: desired}); err == nil {
		t.Fatal("failed revalidation applied")
	}
	after, _ := m.store.loadEntry(cfg.FNID)
	if before != after {
		t.Fatal("failed apply mutated settings")
	}
}

type poolRemote struct{ *fakeRemoteService }

func (*poolRemote) PrivateAPIConfiguration(context.Context, string) (model.PrivateAPIConfiguration, error) {
	return model.PrivateAPIConfiguration{SpeedTestKey: base64.RawURLEncoding.EncodeToString(make([]byte, 32))}, nil
}

func TestEntryRefreshUsesOfficialPoolWithoutDNSAndPreservesFailedSelection(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	cfg, _ := m.store.Load()
	saved := model.CloudflareEntry{IPVersion: "4", IP: "104.27.2.163", Source: "manual"}
	if err := m.store.saveEntry(cfg.FNID, saved); err != nil {
		t.Fatal(err)
	}
	configuration := cfg.Configuration
	configuration.Cloudflare = model.CloudflareStatus{Enabled: true, State: "ready", InstanceID: "refresh", RelayURL: "wss://refresh.trycloudflare.com/relay/v1/wireguard"}
	m.remote = func(string, []Cookie, func([]Cookie) error) (RemoteService, error) {
		return &poolRemote{fakeRemoteService: &fakeRemoteService{configuration: configuration}}, nil
	}
	m.cfResolver = noEntryDNS{t}
	var calls atomic.Int32
	m.cfEntryProbe = func(_ context.Context, host, ip, device string, key []byte) (cf.ClientProbe, error) {
		if host != "refresh.trycloudflare.com" || device != cfg.DeviceID || len(key) != 32 || !cf.IsClientEdgeIP(ip) {
			t.Errorf("invalid probe %s %s", host, ip)
		}
		return cf.ClientProbe{IP: ip, Location: "DEN", RTT: time.Millisecond}, nil
	}
	got, err := m.RefreshCloudflareEntry(t.Context(), "4")
	if err != nil || len(got.Candidates) == 0 || got.Candidates[0] != saved.IP || got.Locations[saved.IP] != "DEN" {
		t.Fatal(got, err)
	}
	// A later refresh that cannot reach any candidate must retain the saved choice.
	m.cfEntryProbe = func(context.Context, string, string, string, []byte) (cf.ClientProbe, error) {
		calls.Add(1)
		return cf.ClientProbe{}, errors.New("offline")
	}
	got, err = m.RefreshCloudflareEntry(t.Context(), "4")
	after, _ := m.store.loadEntry(cfg.FNID)
	if err != nil || calls.Load() == 0 || calls.Load() > 24 || !slices.Contains(got.Candidates, saved.IP) || after != saved || got.Message == "" {
		t.Fatal(got, err, calls.Load(), after)
	}
}

type noEntryDNS struct{ t *testing.T }

func (r noEntryDNS) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	r.t.Error("client entry queried DNS")
	return nil, errors.New("DNS forbidden")
}

func TestEntryMeasurementAddsIncumbentOutsideSixAlternatives(t *testing.T) {
	probes := []cf.ClientProbe{}
	for _, ip := range []string{"104.16.1.1", "104.17.1.1", "104.18.1.1", "104.19.1.1", "104.20.1.1", "104.21.1.1", "104.22.1.1"} {
		probes = append(probes, cf.ClientProbe{IP: ip})
	}
	for _, current := range []string{"104.16.1.1", "104.23.1.1"} {
		got := selectEntryMeasurementIPs(probes, current, 6)
		if len(got) != 7 || got[0] != current {
			t.Fatalf("current %s: %v", current, got)
		}
		seen := map[string]bool{}
		for _, ip := range got {
			if seen[ip] {
				t.Fatalf("duplicate %v", got)
			}
			seen[ip] = true
		}
	}
	if got := selectEntryMeasurementIPs(probes, "", 6); len(got) != 6 {
		t.Fatal(got)
	}
}
