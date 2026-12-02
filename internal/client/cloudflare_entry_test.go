package client

import (
	"bytes"
	"context"
	"encoding/json"
	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"github.com/rectcircle/fn-connect-private-network/internal/ipc"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
	"net/http"
	"net/netip"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestCloudflareEntrySettingsAreNASScopedAndReportsDoNotApplyRecommendations(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	a := model.CloudflareEntry{IPVersion: "4", IP: "104.16.231.132", Source: "manual"}
	if err := m.store.saveEntry("nas-a", a); err != nil {
		t.Fatal(err)
	}
	if err := m.store.saveEntry("nas-b", model.CloudflareEntry{IPVersion: "6"}); err != nil {
		t.Fatal(err)
	}
	if err := m.store.saveEntryReport("nas-a", CloudflareEntryStatus{FNID: "nas-a", Settings: model.CloudflareEntry{IP: "104.16.1.1"}, Stage: "failed", Error: "test canceled"}); err != nil {
		t.Fatal(err)
	}
	got, err := m.store.loadEntry("nas-a")
	if err != nil || got != a {
		t.Fatal("test recommendation changed saved entry", got, err)
	}
	got, err = m.store.loadEntry("nas-b")
	if err != nil || got.IPVersion != "6" || got.IP != "" {
		t.Fatal("NAS entry leaked", got, err)
	}
	if err := os.WriteFile(m.store.entryPath(), []byte(`{"version":99,"nas":{}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = m.store.loadEntry("nas-a"); err == nil {
		t.Fatal("unknown schema was accepted")
	}
}

const entryTestKey = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

func TestCloudflareEntryRejectsUnverifiedAddressesAndStaleNAS(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	m.cfResolver = cfTestResolver{}
	cfg, err := m.store.Load()
	if err != nil {
		t.Fatal(err)
	}
	configuration := cfg.Configuration
	configuration.Cloudflare = model.CloudflareStatus{Enabled: true, State: "ready", InstanceID: "test", RelayURL: "wss://nas-test.trycloudflare.com/relay/v1/wireguard"}
	m.remote = func(string, []Cookie, func([]Cookie) error) (RemoteService, error) {
		return &fakeRemoteService{configuration: configuration, probeConfiguration: model.PrivateAPIConfiguration{SpeedTestKey: entryTestKey}}, nil
	}
	if _, err = m.SetCloudflareEntry(t.Context(), CloudflareEntryRequest{FNID: cfg.FNID, Settings: model.CloudflareEntry{IPVersion: "4", IP: "104.16.1.1"}}); err == nil {
		t.Fatal("arbitrary public IP accepted")
	}
	if _, err = m.SetCloudflareEntry(t.Context(), CloudflareEntryRequest{FNID: "another-nas", Settings: model.CloudflareEntry{IPVersion: "4"}}); err == nil {
		t.Fatal("stale NAS settings applied")
	}
	snapshot, _ := m.probe.Snapshot()
	_ = m.store.saveEntryReport(cfg.FNID, CloudflareEntryStatus{TunnelID: "test", NetworkFingerprint: snapshot.Fingerprint(), TestedAt: time.Now().UTC().Format(time.RFC3339), Candidates: []string{"104.16.231.132"}})
	if _, err = m.SetCloudflareEntry(t.Context(), CloudflareEntryRequest{FNID: cfg.FNID, Settings: model.CloudflareEntry{IPVersion: "4", IP: "104.16.231.132"}}); err != nil {
		t.Fatal(err)
	}
}

func TestCloudflareRelayBypassesSystemProxyWithoutDisablingTLS(t *testing.T) {
	ctx := context.WithValue(t.Context(), cloudflareDestinationKey{}, &cfDialSelection{ips: []string{"104.16.231.132"}})
	transport := relayTransportForContext(ctx)
	for _, base := range []*http.Transport{transport.system, transport.fnos} {
		if base.Proxy != nil {
			t.Fatal("CF uses system HTTP proxy")
		}
		if base.TLSClientConfig != nil && base.TLSClientConfig.InsecureSkipVerify {
			t.Fatal("CF TLS validation disabled")
		}
	}
}

func TestClientSchema4UpgradePreservesIdentityIntentAndOriginalBackup(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	before, err := m.store.Load()
	if err != nil {
		t.Fatal(err)
	}
	before.Version = 4
	data, err := json.Marshal(before)
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err = json.Unmarshal(data, &document); err != nil {
		t.Fatal(err)
	}
	if configuration, ok := document["configuration"].(map[string]any); ok {
		if cf, ok := configuration["cloudflare"].(map[string]any); ok {
			delete(cf, "tcp")
			delete(cf, "edgeIP")
			delete(cf, "protocol")
			delete(cf, "ipVersion")
		}
	}
	original, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(m.store.path, original, 0600); err != nil {
		t.Fatal(err)
	}
	after, err := m.store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if after.Version != localConfigVersion || after.FNID != before.FNID || after.DeviceID != before.DeviceID || after.PublicKey != before.PublicKey || after.AutoConnect != before.AutoConnect {
		t.Fatal("upgrade lost identity or intent", after)
	}
	backup, err := os.ReadFile(m.store.path + ".schema-4.backup")
	if err != nil || !bytes.Equal(backup, original) {
		t.Fatal("original schema 4 backup missing", err)
	}
}

type entryPreparingRemote struct {
	*preparingCloudflareRemote
	idle model.ClientConfiguration
}

func (r *entryPreparingRemote) Configuration(context.Context, string) (model.ClientConfiguration, error) {
	return r.idle, nil
}

func TestEntryRefreshPreparesTunnelWithoutChangingPreferences(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		t.Run(map[bool]string{true: "idle", false: "disabled"}[enabled], func(t *testing.T) {
			m, _, _, _, _ := coordinationFixture(t)
			m.cfResolver = cfTestResolver{}
			before, _ := m.store.Load()
			saved := model.CloudflareEntry{IPVersion: "4", IP: "104.16.231.132", Source: "manual"}
			if err := m.store.saveEntry(before.FNID, saved); err != nil {
				t.Fatal(err)
			}
			ready := before.Configuration
			ready.Cloudflare = model.CloudflareStatus{Enabled: true, State: "ready", InstanceID: "entry", RelayURL: "wss://entry.trycloudflare.com/relay/v1/wireguard"}
			idle := ready
			idle.Cloudflare = model.CloudflareStatus{Enabled: enabled, State: "idle"}
			remote := &entryPreparingRemote{preparingCloudflareRemote: &preparingCloudflareRemote{fakeRemoteService: &fakeRemoteService{configuration: ready, probeConfiguration: model.PrivateAPIConfiguration{SpeedTestKey: entryTestKey}}}, idle: idle}
			m.remote = func(string, []Cookie, func([]Cookie) error) (RemoteService, error) { return remote, nil }
			status, err := m.CloudflareEntry(t.Context())
			if err != nil || remote.activations != 0 || len(status.Candidates) != 0 || status.Message == "" {
				t.Fatal(status, err, remote.activations)
			}
			status, err = m.RefreshCloudflareEntry(t.Context(), "4")
			if err != nil {
				t.Fatal(err)
			}
			if enabled && (remote.activations != 1 || len(status.Candidates) == 0 || status.Stage != "ready") {
				t.Fatal(status, remote.activations)
			}
			if !enabled && (remote.activations != 0 || status.Stage != "disabled") {
				t.Fatal(status, remote.activations)
			}
			after, _ := m.store.Load()
			entry, _ := m.store.loadEntry(before.FNID)
			if entry != saved || after.AutoConnect != before.AutoConnect || !reflect.DeepEqual(after.Configuration.Cloudflare, before.Configuration.Cloudflare) {
				t.Fatal("refresh mutated saved configuration")
			}
		})
	}
}

func TestRawOnlyTestDoesNotInvalidateConnectionCoordinator(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	cfg, _ := m.store.Load()
	config := cfg.Configuration
	config.Cloudflare = model.CloudflareStatus{Enabled: false, State: "disabled"}
	remote := &preparingCloudflareRemote{fakeRemoteService: &fakeRemoteService{configuration: config}}
	m.remote = func(string, []Cookie, func([]Cookie) error) (RemoteService, error) { return remote, nil }
	m.coordinator = &connectionCoordinator{manager: m, epoch: 7, epochDone: make(chan struct{}), wake: make(chan struct{}, 1)}
	coordinator := m.connectionCoordinator()
	coordinator.mu.Lock()
	epoch := coordinator.epoch
	suspended := coordinator.suspended
	canceled := false
	coordinator.cancel = func() { canceled = true }
	coordinator.mu.Unlock()
	var final SpeedTestStatus
	if err := m.RunSpeedTest(t.Context(), SpeedTestRequest{Link: "cloudflare-http"}, func(s SpeedTestStatus) error { final = s; return nil }); err != nil {
		t.Fatal(err)
	}
	coordinator.mu.Lock()
	defer coordinator.mu.Unlock()
	if canceled || coordinator.epoch != epoch || coordinator.suspended != suspended {
		t.Fatal("raw measurement disturbed connection coordination")
	}
	if final.Active || final.Outcome != "failed" {
		t.Fatal(final)
	}
}

func TestEntryApplyRejectsChangedTunnelOrSettings(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	m.cfResolver = cfTestResolver{}
	cfg, _ := m.store.Load()
	configuration := cfg.Configuration
	configuration.Cloudflare = model.CloudflareStatus{Enabled: true, State: "ready", InstanceID: "new-tunnel", RelayURL: "wss://entry.trycloudflare.com/relay/v1/wireguard"}
	m.remote = func(string, []Cookie, func([]Cookie) error) (RemoteService, error) {
		return &fakeRemoteService{configuration: configuration, probeConfiguration: model.PrivateAPIConfiguration{SpeedTestKey: entryTestKey}}, nil
	}
	previous, _ := m.store.loadEntry(cfg.FNID)
	_, err := m.SetCloudflareEntry(t.Context(), CloudflareEntryRequest{FNID: cfg.FNID, Settings: model.CloudflareEntry{IPVersion: "4", IP: "104.16.231.132"}, ExpectedTunnelID: "old-tunnel", ExpectedSettings: &previous})
	after, _ := m.store.loadEntry(cfg.FNID)
	if err == nil || after != previous {
		t.Fatal("stale recommendation applied", err, after)
	}
}

func TestEntryIPv6FallbackPreservesPinnedPreference(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	m.cfResolver = cfTestResolver{}
	cfg, _ := m.store.Load()
	saved := model.CloudflareEntry{IPVersion: "6", IP: "2606:4700::1234", Source: "manual"}
	if err := m.store.saveEntry(cfg.FNID, saved); err != nil {
		t.Fatal(err)
	}
	ctx, err := m.cloudflareDestination(t.Context(), cfg.FNID, "wss://entry.trycloudflare.com/relay/v1/wireguard")
	if err != nil {
		t.Fatal(err)
	}
	selection := ctx.Value(cloudflareDestinationKey{}).(*cfDialSelection)
	if len(selection.ips) == 0 || !cf.IsClientEdgeIP(selection.ips[0]) || strings.Contains(selection.ips[0], ":") {
		t.Fatal("no IPv4 fallback", selection.ips)
	}
	after, err := m.store.loadEntry(cfg.FNID)
	if err != nil || after != saved {
		t.Fatal("fallback overwrote IPv6 preference", after, err)
	}
}

func TestSingleRoundEntryRecommendationSelectsFamilyAndRejectsIncomplete(t *testing.T) {
	previous := model.CloudflareEntry{IPVersion: "4", IP: "104.16.231.132"}
	out := CloudflareEntryStatus{Samples: []cf.Sample{{IP: previous.IP, Mbps: 10, Complete: true}, {IP: "2606:4700::1234", Mbps: 20, Complete: true}}, UploadSamples: []cf.Sample{{IP: previous.IP, Mbps: 1, Complete: true}, {IP: "2606:4700::1234", Mbps: 1, Complete: true}}}
	got, reason := singleRoundEntryRecommendation(out, previous)
	if reason != "" || got.IPVersion != "6" || got.IP != "2606:4700::1234" {
		t.Fatal(got, reason)
	}
	out.UploadSamples = nil
	if got, reason = singleRoundEntryRecommendation(out, previous); reason == "" || got != previous {
		t.Fatal(got, reason)
	}
}

type partialDualStackResolver struct{}

func (partialDualStackResolver) LookupNetIP(_ context.Context, network, host string) ([]netip.Addr, error) {
	if network == "ip6" {
		return []netip.Addr{netip.MustParseAddr("2606:4700::1")}, nil
	}
	return []netip.Addr{netip.MustParseAddr("104.16.231.132")}, nil
}

func TestEntryIPCAllowsFullMeasurementAndTerminalResponse(t *testing.T) {
	service := &Service{}
	if got := service.RequestTimeout(ipc.Request{Method: "optimize-cloudflare-entry"}); got != cloudflareEntryMeasurementTimeout+10*time.Second {
		t.Fatal(got)
	}
	if got := service.RequestTimeout(ipc.Request{Method: "status"}); got != 0 {
		t.Fatal(got)
	}
}

func TestCrossPlatformEntryBridgeBudgetsCoverMeasurements(t *testing.T) {
	s := &Service{}
	if s.RequestTimeout(ipc.Request{Method: MethodSpeedTest}) < 5*time.Minute {
		t.Fatal("speedtest truncated by default read budget")
	}
	for _, method := range []string{"connect", "retry", "set-cloudflare-entry"} {
		if LocalOperationTimeout(method) < 10*time.Minute {
			t.Fatal(method)
		}
	}
	if LocalOperationTimeout("cloudflare-entry-candidates") < 90*time.Second {
		t.Fatal("screening budget truncated")
	}
}
