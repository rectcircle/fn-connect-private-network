package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

type cloudflareTestBridge struct {
	coordinatedBridge
	url        string
	hadCookies bool
}

func (b *cloudflareTestBridge) Start(ctx context.Context, url string, cookies CookieProvider, onCookies ...func([]Cookie, []Cookie) error) (string, error) {
	b.url = url
	b.hadCookies = cookies != nil
	endpoint, err := b.coordinatedBridge.Start(ctx, url, cookies, onCookies...)
	if selection, _ := ctx.Value(cloudflareDestinationKey{}).(*cfDialSelection); err == nil && selection != nil && len(selection.ips) > 0 {
		selection.actual = selection.ips[0]
	}
	return endpoint, err
}
func TestCloudflareSelectionUsesSharedURLWithoutCookiesAndRotatesInstance(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, p, _, _, _ := coordinationFixture(t)
		p.reachable.Store(false)
		bridge := &cloudflareTestBridge{coordinatedBridge: coordinatedBridge{events: make(chan error, 1)}}
		m.bridge = bridge
		m.cfResolver = cfTestResolver{}
		m.cfPublicProbe = func(_ context.Context, ip string) (cf.ClientProbe, error) {
			if strings.Contains(ip, ":") {
				return cf.ClientProbe{}, errors.New("fixture has no IPv6 access")
			}
			return cf.ClientProbe{IP: ip}, nil
		}
		latest := managerClientConfiguration()
		latest.Cloudflare = model.CloudflareStatus{Enabled: true, State: "ready", RelayURL: "wss://nas-test.trycloudflare.com/relay/v1/wireguard", InstanceID: "one"}
		m.remote = func(string, []Cookie, func([]Cookie) error) (RemoteService, error) {
			return &fakeRemoteService{configuration: latest, probeConfiguration: model.PrivateAPIConfiguration{SpeedTestKey: entryTestKey}}, nil
		}
		config, _ := m.store.Load()
		ctx := context.WithValue(t.Context(), forcedLinkKey{}, "cloudflare")
		if err := m.connectWithConfig(ctx, *config); err != nil {
			t.Fatal(err)
		}
		if m.Status().Path != "cloudflare" || bridge.url != latest.Cloudflare.RelayURL || bridge.hadCookies {
			t.Fatal("CF did not use cookie-free shared endpoint", m.Status(), bridge.url, bridge.hadCookies)
		}
		if !slices.Contains(m.lastPlan.AllowedIPs, "192.168.71.2/32") {
			t.Fatal("forced CF test did not route the actual NAS endpoint")
		}
		if err := m.connectWithConfig(ctx, *config); err != nil {
			t.Fatal(err)
		}
		if bridge.started.Load() != 1 {
			t.Fatal("healthy instance was unnecessarily replaced")
		}
		latest.Cloudflare.InstanceID = "two"
		if err := m.connectWithConfig(ctx, *config); err != nil {
			t.Fatal(err)
		}
		if bridge.started.Load() != 2 {
			t.Fatal("new instance did not replace the old session")
		}
	})
}
func TestCloudflareWatchOnlyUpdatesCandidatesOnOtherPaths(t *testing.T) {
	m, _, network, _, _ := coordinationFixture(t)
	m.setStatus(model.ClientLocal, "local", "", nil)
	latest := managerClientConfiguration()
	latest.Cloudflare = model.CloudflareStatus{Enabled: true, State: "ready", InstanceID: "one", RelayURL: "wss://nas-test.trycloudflare.com/relay/v1/wireguard"}
	if err := m.applyWatchedConfiguration(t.Context(), latest); err != nil {
		t.Fatal(err)
	}
	if network.applies.Load() != 0 || network.removes.Load() != 0 || m.Status().Path != "local" {
		t.Fatal("CF candidate update disturbed another path")
	}
	cfg, err := m.store.Load()
	if err != nil || cfg.Configuration.Cloudflare.RelayURL != latest.Cloudflare.RelayURL {
		t.Fatal("candidate was not updated", err)
	}
}
func TestSpeedTestAcceptsExplicitRemoteSubsets(t *testing.T) {
	for _, input := range []string{"cloudflare", "ipv6,cloudflare", "fn-connect,cloudflare", "all"} {
		if _, err := speedTestLinks(input); err != nil {
			t.Fatal(input, err)
		}
	}
	for _, input := range []string{"", "local", "cloudflare,cloudflare", "ipv6,unknown"} {
		if _, err := speedTestLinks(input); err == nil {
			t.Fatal("accepted", input)
		}
	}
}

func TestCloudflareMigrationsPreserveIdentityAndPriorities(t *testing.T) {
	store := configuredManagerStore(t)
	original, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(store.path)
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]json.RawMessage
	if err = json.Unmarshal(raw, &document); err != nil {
		t.Fatal(err)
	}
	document["version"] = json.RawMessage("3")
	var configuration map[string]json.RawMessage
	json.Unmarshal(document["configuration"], &configuration)
	delete(configuration, "cloudflare")
	document["configuration"], _ = json.Marshal(configuration)
	legacy, _ := json.Marshal(document)
	if err = os.WriteFile(store.path, legacy, 0600); err != nil {
		t.Fatal(err)
	}
	upgraded, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if upgraded.Version != localConfigVersion || upgraded.FNID != original.FNID || upgraded.DeviceID != original.DeviceID || upgraded.PublicKey != original.PublicKey || upgraded.AutoConnect != original.AutoConnect {
		t.Fatal("identity or connection intent changed", upgraded)
	}
	backup, err := os.ReadFile(store.path + ".schema-3.backup")
	if err != nil || !bytes.Equal(backup, legacy) {
		t.Fatal("missing downgrade backup", err)
	}
	oldLinks := []byte(`{"version":1,"nas":{"home-nas":[{"link":"fn-connect","enabled":false},{"link":"ipv6","enabled":true}]}}`)
	if err = os.WriteFile(store.linksPath(), oldLinks, 0600); err != nil {
		t.Fatal(err)
	}
	links, err := store.loadLinks("home-nas")
	if err != nil {
		t.Fatal(err)
	}
	if len(links) != 3 || links[0].Link != "fn-connect" || links[0].Enabled || links[1].Link != "ipv6" || !links[1].Enabled || links[2].Link != "cloudflare" {
		t.Fatal("legacy policy was reset", links)
	}
	if err = store.saveLinks("home-nas", links); err != nil {
		t.Fatal(err)
	}
	backup, err = os.ReadFile(store.linksPath() + ".schema-1.backup")
	if err != nil || !bytes.Equal(backup, oldLinks) {
		t.Fatal("missing link policy backup", err)
	}
}

type preparingCloudflareRemote struct {
	*fakeRemoteService
	activations    int
	watches        int
	neverReady     bool
	waitAfterFirst bool
}

func (r *preparingCloudflareRemote) ActivateCloudflare(context.Context, string) (model.ClientConfiguration, error) {
	r.activations++
	return model.ClientConfiguration{Cloudflare: model.CloudflareStatus{Enabled: true, State: "starting"}}, nil
}
func (r *preparingCloudflareRemote) WatchConfiguration(ctx context.Context, _ string, cursor string) (ConfigurationWatchResult, error) {
	r.watches++
	if r.waitAfterFirst && r.watches > 1 {
		<-ctx.Done()
		return ConfigurationWatchResult{}, ctx.Err()
	}
	if r.neverReady {
		<-ctx.Done()
		return ConfigurationWatchResult{}, ctx.Err()
	}
	return ConfigurationWatchResult{Changed: true, Cursor: "ready", Configuration: r.configuration}, nil
}
func TestCloudflareSelectionActivatesAndWaitsBeforeOpeningWebSocket(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, p, _, _, _ := coordinationFixture(t)
		m.cfResolver = cfTestResolver{}
		p.reachable.Store(false)
		bridge := &cloudflareTestBridge{coordinatedBridge: coordinatedBridge{events: make(chan error, 1)}}
		m.bridge = bridge
		ready := managerClientConfiguration()
		ready.Cloudflare = model.CloudflareStatus{Enabled: true, State: "ready", InstanceID: "first", RelayURL: "wss://first.trycloudflare.com/relay/v1/wireguard"}
		remote := &preparingCloudflareRemote{fakeRemoteService: &fakeRemoteService{configuration: ready, probeConfiguration: model.PrivateAPIConfiguration{SpeedTestKey: entryTestKey}}}
		idle := ready
		idle.Cloudflare = model.CloudflareStatus{Enabled: true, State: "idle"}
		m.remote = func(string, []Cookie, func([]Cookie) error) (RemoteService, error) { return remote, nil }
		config, _ := m.store.Load()
		ctx := context.WithValue(t.Context(), forcedLinkKey{}, "cloudflare")
		if err := m.connectWithKnownConfiguration(ctx, func() LocalConfig { c := *config; c.Configuration = idle; return c }()); err != nil {
			t.Fatal(err)
		}
		if remote.activations != 1 || remote.watches != 1 || bridge.url != ready.Cloudflare.RelayURL {
			t.Fatal("preparation did not precede tunnel dial", remote.activations, remote.watches, bridge.url)
		}
	})
}
func TestCloudflarePreparationHasBoundedWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		remote := &preparingCloudflareRemote{fakeRemoteService: &fakeRemoteService{}, neverReady: true}
		start := time.Now()
		_, err := prepareCloudflare(t.Context(), remote, "device")
		if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != 30*time.Second || remote.activations != 1 {
			t.Fatal("unbounded preparation", err, time.Since(start))
		}
	})
}

func TestCloudflarePreparationReportsServerStartupFailureImmediately(t *testing.T) {
	remote := &preparingCloudflareRemote{fakeRemoteService: &fakeRemoteService{configuration: model.ClientConfiguration{
		Cloudflare: model.CloudflareStatus{Enabled: true, State: "failed", LastError: model.WrapError(model.ErrorUnavailable, "Cloudflare 隧道启动失败", true, errors.New("Incorrect Usage. flag provided but not defined"))},
	}}}
	start := time.Now()
	_, err := prepareCloudflare(t.Context(), remote, "device")
	if err == nil || !strings.Contains(model.ErrorDetail(err), "Incorrect Usage") || time.Since(start) > time.Second {
		t.Fatal("server failure was hidden by timeout", err)
	}
}

func TestDisabledIPv6DoesNotProbeRoutesOrPublishCandidates(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, p, _, discovery, _ := coordinationFixture(t)
		p.reachable.Store(false)
		discovery.discover = func(context.Context) (Discovery, error) { return Discovery{IPv6: []string{"240e::1", "240e::2"}}, nil }
		routeProbes := 0
		m.ipv6RouteChecker = func(context.Context, netip.Addr, int) bool { routeProbes++; return true }
		cfg, _ := m.store.Load()
		preferences := DefaultLinkPreferences()
		for i := range preferences {
			if preferences[i].Link == "ipv6" {
				preferences[i].Enabled = false
			}
		}
		if err := m.store.saveLinks(cfg.FNID, preferences); err != nil {
			t.Fatal(err)
		}
		if err := m.connectWithConfig(t.Context(), *cfg); err != nil {
			t.Fatal(err)
		}
		m.mu.Lock()
		diagnostics := m.direct
		m.mu.Unlock()
		if routeProbes != 0 || diagnostics.Reason != "disabled" || diagnostics.CandidateCount != 0 || diagnostics.AttemptCount != 0 {
			t.Fatal("disabled IPv6 still probed or shown", routeProbes, diagnostics)
		}
	})
}

func TestCloudflarePreparationTimeoutRetainsNASConnectionCause(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		remote := &preparingCloudflareRemote{waitAfterFirst: true, fakeRemoteService: &fakeRemoteService{configuration: model.ClientConfiguration{Cloudflare: model.CloudflareStatus{Enabled: true, State: "starting", LastError: model.WrapError(model.ErrorUnavailable, "NAS 尚未连通 Cloudflare", true, errors.New("TLS handshake with edge error: 198.41.192.27:7844: i/o timeout"))}}}}
		_, err := prepareCloudflare(t.Context(), remote, "device")
		if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(model.ErrorDetail(err), "TLS handshake with edge") {
			t.Fatal("preparation lost NAS failure", err)
		}
	})
}

type cfTestResolver struct{}

func (cfTestResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr("104.16.231.132")}, nil
}

func TestCloudflarePriorityDoesNotLeaveIPv6Probing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, p, _, d, _ := coordinationFixture(t)
		p.reachable.Store(false)
		d.discover = func(context.Context) (Discovery, error) { return Discovery{IPv6: []string{"240e::1", "240e::2"}}, nil }
		m.ipv6RouteChecker = func(context.Context, netip.Addr, int) bool { return true }
		m.cfResolver = cfTestResolver{}
		latest := managerClientConfiguration()
		latest.Cloudflare = model.CloudflareStatus{Enabled: true, State: "ready", RelayURL: "wss://nas-test.trycloudflare.com/relay/v1/wireguard", InstanceID: "one"}
		m.remote = func(string, []Cookie, func([]Cookie) error) (RemoteService, error) {
			return &fakeRemoteService{configuration: latest, probeConfiguration: model.PrivateAPIConfiguration{SpeedTestKey: entryTestKey}}, nil
		}
		if err := m.store.saveLinks("home-nas", []LinkPreference{{"cloudflare", true}, {"ipv6", true}, {"fn-connect", true}}); err != nil {
			t.Fatal(err)
		}
		cfg, _ := m.store.Load()
		for range 2 {
			if err := m.connectWithConfig(t.Context(), *cfg); err != nil {
				t.Fatal(err)
			}
			m.mu.Lock()
			direct := m.direct
			m.mu.Unlock()
			if m.Status().Path != "cloudflare" || direct.Reason != "not_attempted" || direct.AttemptCount != 0 || direct.CandidateCount != 2 {
				t.Fatal("CF priority left false IPv6 progress", m.Status(), direct)
			}
		}
	})
}
