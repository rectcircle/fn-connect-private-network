package client

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

func TestSmartConnectionScreensOnlyAndReusesConfirmedEntry(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	m.smartSupported = true
	cfg, _ := m.store.Load()
	var calls atomic.Int32
	m.cfPublicProbe = func(_ context.Context, ip string) (cf.ClientProbe, error) {
		calls.Add(1)
		return cf.ClientProbe{IP: ip, RTT: 20 * time.Millisecond}, nil
	}
	m.smartMeasure = func(context.Context, func(CloudflareEntryStatus) error, bool, string) error {
		t.Fatal("connection ran throughput test")
		return nil
	}
	ctx := t.Context()
	selected, err := m.cloudflareDestination(ctx, cfg.FNID, "wss://entry.trycloudflare.com/relay/v1/wireguard")
	if err != nil {
		t.Fatal(err)
	}
	selection := selected.Value(cloudflareDestinationKey{}).(*cfDialSelection)
	ips := selection.ips
	if len(ips) == 0 {
		t.Fatal("no connection candidates")
	}
	n := calls.Load()
	if n != 200 {
		t.Fatal("candidate count", n)
	}
	p, err := m.smartProfile(cfg.FNID, m.smartNetwork())
	if err != nil || p.IP != "" {
		t.Fatal("unverified entry was persisted", p, err)
	}
	selection.actual = ips[0]
	m.recordConnectedEntry(selected, cfg.FNID, selection, true)
	p, err = m.smartProfile(cfg.FNID, m.smartNetwork())
	if err != nil || p.IP != ips[0] || p.Optimized != "" {
		t.Fatal(p, err)
	}
	if _, err = m.cloudflareDestination(ctx, cfg.FNID, "wss://entry.trycloudflare.com/relay/v1/wireguard"); err != nil || calls.Load() != n {
		t.Fatal("cache was rescreened", err)
	}
	m.cellularNetwork = func() bool { return true }
	if _, err = m.cloudflareDestination(ctx, cfg.FNID, "wss://entry.trycloudflare.com/relay/v1/wireguard"); err != nil || calls.Load() != 2*n {
		t.Fatal("metered connection reused stored entry", err, calls.Load())
	}
}
func TestQuickScreenChecksFullPoolAndHonorsCancellation(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	var count atomic.Int32
	m.cfPublicProbe = func(ctx context.Context, ip string) (cf.ClientProbe, error) {
		if count.Add(1) == 1 {
			return cf.ClientProbe{IP: ip, RTT: time.Millisecond}, nil
		}
		<-ctx.Done()
		return cf.ClientProbe{}, ctx.Err()
	}
	began := time.Now()
	out, err := m.quickSmartEntries(t.Context(), "", "", "", "auto", nil)
	if err != nil || len(out.Candidates) != 1 || count.Load() != publicEntryPoolSize {
		t.Fatal(out, err, time.Since(began))
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = m.quickSmartEntries(ctx, "", "", "", "auto", nil); err == nil {
		t.Fatal("canceled connection applied a result")
	}
}
func TestQuickEntryRankingUsesGeographyWithinLatencyBudget(t *testing.T) {
	probes := []cf.ClientProbe{
		{IP: "104.16.1.1", RTT: 25 * time.Millisecond},
		{IP: "104.16.1.2", RTT: 38 * time.Millisecond},
		{IP: "104.16.1.3", RTT: 120 * time.Millisecond},
	}
	colos := map[string]string{"104.16.1.1": "LAX", "104.16.1.2": "HKG", "104.16.1.3": "SIN"}
	for _, tt := range []struct{ reference, previous, want string }{
		{"CN", "", "104.16.1.2"},
		{"CN", "LAX", "104.16.1.1"},
		{"", "", "104.16.1.1"},
	} {
		if got := quickDialOrder(probes, nil, colos, cf.Area{Country: tt.reference}, tt.previous, true); got[0] != tt.want {
			t.Fatalf("reference=%s history=%s: got %v, want %s", tt.reference, tt.previous, got, tt.want)
		}
	}
}

func TestBackgroundOptimizationWaitsForConnectionAndIdle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, _, _, _, _ := coordinationFixture(t)
		m.smartSupported = true
		cfg, _ := m.store.Load()
		ip := "103.31.4.209"
		network := m.smartNetwork()
		if err := m.persistSmartMode(cfg.FNID, "smart"); err != nil {
			t.Fatal(err)
		}
		if err := m.saveSmartProfile(cfg.FNID, network, ip, CloudflareEntryStatus{Candidates: []string{ip}}, false); err != nil {
			t.Fatal(err)
		}
		m.pendingEntry = pendingEntryMeasurement{fn: cfg.FNID, network: network, ip: ip}
		b := &RelayBridge{destination: ip, shared: &sharedClientRelay{}}
		m.bridge = b
		m.setStatus(model.ClientRelay, "cloudflare", "test", nil)
		var measurements atomic.Int32
		m.smartMeasure = func(context.Context, func(CloudflareEntryStatus) error, bool, string) error {
			measurements.Add(1)
			return errors.New("test optimization stopped")
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { defer close(done); m.runSmartEntries(ctx) }()
		synctest.Wait()
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		if measurements.Load() != 0 {
			t.Fatal("optimized before WSS established")
		}
		b.connected.Store(true)
		for range 12 {
			b.shared.tx.Add(1 << 20)
			time.Sleep(10 * time.Second)
			synctest.Wait()
		}
		if measurements.Load() != 0 {
			t.Fatal("optimized during active transfer")
		}
		time.Sleep(70 * time.Second)
		synctest.Wait()
		cancel()
		<-done
		if measurements.Load() != 1 {
			t.Fatal("idle connection was not optimized", measurements.Load())
		}
	})
}

func TestMeteredQuickEntryUsesFullPoolAndReusesReference(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	m.cellularNetwork = func() bool { return true }
	var probes atomic.Int32
	m.cfPublicProbe = func(_ context.Context, ip string) (cf.ClientProbe, error) {
		probes.Add(1)
		return cf.ClientProbe{IP: ip, RTT: 20 * time.Millisecond}, nil
	}
	var references, coloChecks atomic.Int32
	m.cfEntryTrace = func(_ context.Context, _ string) (cf.Area, error) {
		references.Add(1)
		return cf.Area{Colo: "FRA", Country: "CN"}, nil
	}
	m.cfQuickRelayProbe = func(_ context.Context, _, ip string) cf.ClientProbe {
		coloChecks.Add(1)
		return cf.ClientProbe{IP: ip, Location: "SIN", RTT: 20 * time.Millisecond}
	}
	for range 2 {
		out, err := m.quickSmartEntries(t.Context(), "network", "", "", "auto", nil)
		if err != nil || len(out.Candidates) == 0 || out.Locations[out.Candidates[0]] != "SIN" {
			t.Fatal(out, err)
		}
	}
	if probes.Load() != 2*publicEntryPoolSize || references.Load() != 1 || coloChecks.Load() != 8 {
		t.Fatal("unexpected probe budget", probes.Load(), references.Load(), coloChecks.Load())
	}
}

func TestQuickConnectionTriesNextCandidateAfterWireGuardTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, probe, network, _, _ := coordinationFixture(t)
		m.smartSupported = true
		m.handshakeTimeout = 20 * time.Millisecond
		bridge := &cloudflareTestBridge{}
		m.bridge = bridge
		cfg, err := m.store.Load()
		if err != nil {
			t.Fatal(err)
		}
		status := model.CloudflareStatus{RelayURL: "wss://example.trycloudflare.com/relay/v1/wireguard", InstanceID: "quick"}
		netID := m.smartNetwork()
		first, second := "104.16.1.1", "104.16.1.2"
		selection := &cfDialSelection{
			ips: []string{first, second}, network: netID,
			quick: &CloudflareEntryStatus{Candidates: []string{first, second}, Outcome: "inconclusive", Locations: map[string]string{}},
		}
		network.apply = func(context.Context, model.ClientPlan) (model.ClientPrivilegedStatus, error) {
			n := model.ClientPrivilegedStatus{Active: true, Interface: "utun9", ListenPort: 49152, MTU: 1280}
			if network.applies.Load() == 2 {
				now := time.Now()
				n.LastHandshake = &now
			}
			return n, nil
		}
		snapshot, _ := probe.Snapshot()
		if err := m.connectCloudflareCandidates(withSmartDestination(t.Context(), selection), *cfg, snapshot, "", nil, status); err != nil {
			t.Fatal(err)
		}
		p, err := m.smartProfile(cfg.FNID, netID)
		if err != nil || bridge.started.Load() != 2 || p.IP != second || p.Optimized != "" {
			t.Fatalf("starts=%d profile=%+v err=%v", bridge.started.Load(), p, err)
		}
	})
}

func TestQuickEntryIPv4PreferenceKeepsIPv6Fallback(t *testing.T) {
	probes := []cf.ClientProbe{
		{IP: "2606:4700::1", RTT: 5 * time.Millisecond},
		{IP: "104.16.1.1", RTT: 20 * time.Millisecond},
		{IP: "104.16.1.2", RTT: 21 * time.Millisecond},
		{IP: "104.16.1.3", RTT: 22 * time.Millisecond},
		{IP: "104.16.1.4", RTT: 23 * time.Millisecond},
	}
	quick := quickDialOrder(slices.Clone(probes), nil, nil, cf.Area{}, "", true)
	got := limitQuickCandidates(quick, 4)
	want := []string{"104.16.1.1", "104.16.1.2", "104.16.1.3", "2606:4700::1"}
	if !slices.Equal(got, want) {
		t.Fatalf("quick dial order = %v, want %v", got, want)
	}
	if got := quickDialOrder(slices.Clone(probes), nil, nil, cf.Area{}, "", false); got[0] != "2606:4700::1" {
		t.Fatalf("test preparation unexpectedly preferred IPv4: %v", got)
	}
	if got := quickDialOrder(probes[:1], nil, nil, cf.Area{}, "", true); len(got) != 1 || got[0] != "2606:4700::1" {
		t.Fatalf("IPv6-only network lost its candidate: %v", got)
	}
}

func TestQuickOrderPrefersIPv4AcrossProbeGroups(t *testing.T) {
	verified := []cf.ClientProbe{{IP: "2606:4700::1", RTT: time.Millisecond}}
	fallback := []cf.ClientProbe{{IP: "104.16.1.1", RTT: 2 * time.Millisecond}}
	if got := quickDialOrder(verified, fallback, nil, cf.Area{}, "", true); got[0] != fallback[0].IP {
		t.Fatal("IPv6 was selected before an available IPv4", got)
	}
}
