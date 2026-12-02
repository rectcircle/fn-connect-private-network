//go:build !windows

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

type experimentResolver struct{}

func (experimentResolver) LookupNetIP(_ context.Context, network, host string) ([]netip.Addr, error) {
	if strings.HasSuffix(host, "trycloudflare.com") {
		return []netip.Addr{netip.MustParseAddr("104.16.231.132")}, nil
	}
	v := []netip.Addr{netip.MustParseAddr("198.41.192.7"), netip.MustParseAddr("198.41.192.27"), netip.MustParseAddr("198.41.192.37"), netip.MustParseAddr("198.41.192.47"), netip.MustParseAddr("198.41.192.57")}
	if strings.HasPrefix(host, "region2") {
		v = []netip.Addr{netip.MustParseAddr("198.41.200.13")}
	}
	if network == "ip6" {
		v = []netip.Addr{netip.MustParseAddr("2606:4700:a0::1")}
		if strings.HasPrefix(host, "region2") {
			v = []netip.Addr{netip.MustParseAddr("2606:4700:a8::1")}
		}
	}
	return v, nil
}
func experimentServer(t *testing.T) *HTTPServer {
	api, _ := speedFixture(t)
	api.store.cfResolver = experimentResolver{}
	return &HTTPServer{cfEntryHealth: func(context.Context, string) error { return nil }, Service: api.store, privateAPI: api, cfEntryNetwork: func() string { return "test-network" }, cfEntryRank: func(context.Context, func(string) error) ([]string, error) {
		return []string{"104.16.230.132", "104.16.231.132"}, nil
	}, cfLatency: func(context.Context, *http.Client, string, []byte) (time.Duration, error) {
		return time.Millisecond, nil
	}, cfProbe: func(context.Context, string, string) error { return nil }, cfUpload: func(_ context.Context, _ *http.Client, _ string, _ http.Header, ip string, progress func(cf.Sample) error, _ []byte) cf.Sample {
		sample := cf.Sample{IP: ip, Mbps: 10, ElapsedMS: 10000, Complete: true}
		if progress != nil {
			if err := progress(sample); err != nil {
				sample.Complete = false
				sample.Error = err.Error()
			}
		}
		return sample
	}}
}
func TestCFPlansHoldIndependentVariablesAndKeepFamilyDiscoveryGroup(t *testing.T) {
	s := experimentServer(t)
	previous := s.Snapshot().Settings.Cloudflare.WithDefaults()
	previous.Protocol = "http2"
	previous.IPVersion = "4"
	previous.EdgeIP = "198.41.200.13"
	for _, mode := range []string{"protocol", "family", "ip"} {
		request := cfTestRequest{Mode: mode, IPs: []string{"198.41.192.7", "198.41.192.27"}}
		plan, err := s.cfTestPlan(t.Context(), request, previous)
		if err != nil {
			t.Fatal(err)
		}
		for _, candidate := range plan {
			if candidate.TCP != previous.TCP {
				t.Fatal("TCP varied")
			}
			switch mode {
			case "protocol":
				if candidate.EdgeIP != previous.EdgeIP || candidate.IPVersion != previous.IPVersion {
					t.Fatal(candidate)
				}
			case "family":
				if candidate.Protocol != previous.Protocol {
					t.Fatal(candidate)
				}
				if candidate.IPVersion == "6" && candidate.EdgeIP != "2606:4700:a8::1" {
					t.Fatal("family candidate crossed discovery group", candidate)
				}
			case "ip":
				if candidate.Protocol != previous.Protocol || candidate.IPVersion != previous.IPVersion {
					t.Fatal(candidate)
				}
			}
		}
	}
	_, err := s.cfTestPlan(t.Context(), cfTestRequest{Mode: "ip", IPs: []string{"198.41.192.7", "198.41.192.27", "198.41.192.37", "198.41.192.47", "198.41.192.57"}}, previous)
	if err == nil {
		t.Fatal("large selection without consent")
	}
}
func TestCFIPv6UsesHandshakeNotPublicSourceAddress(t *testing.T) {
	s := experimentServer(t)
	calls := 0
	s.cfProbe = func(_ context.Context, ip, protocol string) error {
		calls++
		if !netip.MustParseAddr(ip).Is6() || protocol != "quic" {
			t.Fatal(ip, protocol)
		}
		return nil
	}
	w := httptest.NewRecorder()
	s.cloudflareIPv6(w, httptest.NewRequest("GET", "/?protocol=quic", nil))
	var result struct {
		Available bool `json:"available"`
	}
	json.Unmarshal(w.Body.Bytes(), &result)
	if !result.Available || calls != 1 {
		t.Fatal(w.Body.String(), calls)
	}
	s.cfProbe = func(context.Context, string, string) error { return errors.New("handshake failed") }
	w = httptest.NewRecorder()
	s.cloudflareIPv6(w, httptest.NewRequest("GET", "/?protocol=quic", nil))
	json.Unmarshal(w.Body.Bytes(), &result)
	if result.Available {
		t.Fatal("UDP send counted as reachability")
	}
}
func TestCFTCPBaselinesAreDerivedAndBounded(t *testing.T) {
	a := calibratedTCP(40, 100*time.Millisecond, model.CloudflareTCPSettings{})
	b := calibratedTCP(80, time.Second, model.CloudflareTCPSettings{})
	if a.WindowBytes != 4<<20 || b.WindowBytes <= a.WindowBytes || b.PacingBPS <= a.PacingBPS {
		t.Fatal("fixed or unresponsive baselines", a, b)
	}
	low := calibratedTCP(2.965417395, 615*time.Millisecond, model.CloudflareTCPSettings{})
	if low.WindowBytes != 4<<20 || low.PacingBPS != 5000000 {
		t.Fatal("low sample lowered default floors", low)
	}
	for _, value := range []model.CloudflareTCPSettings{a, b, calibratedTCP(.01, time.Millisecond, a), calibratedTCP(10000, 10*time.Second, a)} {
		if err := value.Validate(); err != nil {
			t.Fatal(value, err)
		}
	}
}
func TestCFExperimentCompletesEachTargetWithReusedConnectorsAndRequiresApply(t *testing.T) {
	s := experimentServer(t)
	before := s.Snapshot().Settings.Cloudflare.WithDefaults()
	calls, closed := 0, 0
	order := []string{}
	s.cfStart = func(_ context.Context, c model.CloudflareSettings) (cfTestTunnel, error) {
		calls++
		return cfTestTunnel{Status: model.CloudflareStatus{EdgeIP: c.EdgeIP, Protocol: c.Protocol, RelayURL: "wss://" + c.Protocol + ".trycloudflare.com/relay/v1/wireguard", EdgeLocations: []string{"hkg01"}}, Close: func() { closed++ }}, nil
	}
	s.cfDownload = func(_ context.Context, _ *http.Client, origin string, _ http.Header, ip string, progress func(cf.Sample) error, _ ...[]byte) cf.Sample {
		order = append(order, strings.TrimSuffix(strings.TrimPrefix(origin, "https://"), ".trycloudflare.com"))
		_ = progress(cf.Sample{Mbps: 20})
		return cf.Sample{IP: ip, Bytes: 8 << 20, Complete: true, Mbps: 20}
	}
	w := httptest.NewRecorder()
	s.optimizeCloudflare(w, httptest.NewRequest("POST", "/", strings.NewReader(`{"mode":"protocol"}`)))
	if calls != 2 || closed != 2 || len(order) != 2 {
		t.Fatal("connector churn or leak", calls, closed, order, w.Body.String())
	}
	if !slices.Equal(order, []string{"http2", "quic"}) {
		t.Fatal(order)
	}
	report := s.cfLastTest.Load()
	if report == nil || report.Stage != "recommended" {
		t.Fatal(w.Body.String())
	}
	if s.Snapshot().Settings.Cloudflare.WithDefaults() != before || s.cfOverride.Load() != nil || s.cloudflareRequested.Load() {
		t.Fatal("recommendation mutated production configuration")
	}
}
func TestCFExperimentCreation429StopsWithoutRetryOrProductionMutation(t *testing.T) {
	s := experimentServer(t)
	calls := 0
	s.cfStart = func(context.Context, model.CloudflareSettings) (cfTestTunnel, error) {
		calls++
		s.cfCooldown.Store(time.Now().Add(5 * time.Minute).Unix())
		return cfTestTunnel{}, errors.New("HTTP 429")
	}
	w := httptest.NewRecorder()
	s.optimizeCloudflare(w, httptest.NewRequest("POST", "/", strings.NewReader(`{"mode":"protocol"}`)))
	if calls != 1 || s.cfOverride.Load() != nil || s.cloudflareRequested.Load() {
		t.Fatal(calls, w.Body.String())
	}
	second := httptest.NewRecorder()
	s.optimizeCloudflare(second, httptest.NewRequest("POST", "/", strings.NewReader(`{"mode":"protocol"}`)))
	if second.Code != 503 || calls != 1 {
		t.Fatal("cooldown bypass", second.Code, calls)
	}
}
func TestCFApplyRejectsStaleRecommendation(t *testing.T) {
	s := experimentServer(t)
	report := &CloudflareOptimization{ID: "test", Stage: "recommended", TestedAt: time.Now().Format(time.RFC3339), Previous: "stale", Settings: s.Snapshot().Settings.Cloudflare}
	s.cfLastTest.Store(report)
	w := httptest.NewRecorder()
	s.applyCFTest(w, httptest.NewRequest("POST", "/", strings.NewReader(`{"id":"test"}`)))
	if w.Code != 409 {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestCFExperimentCancellationCleansEveryCandidate(t *testing.T) {
	s := experimentServer(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	closed := 0
	s.cfStart = func(_ context.Context, c model.CloudflareSettings) (cfTestTunnel, error) {
		return cfTestTunnel{Status: model.CloudflareStatus{EdgeIP: c.EdgeIP, Protocol: c.Protocol, RelayURL: "wss://experiment.trycloudflare.com/relay/v1/wireguard"}, Close: func() { closed++ }}, nil
	}
	s.cfDownload = func(context.Context, *http.Client, string, http.Header, string, func(cf.Sample) error, ...[]byte) cf.Sample {
		cancel()
		return cf.Sample{Error: "canceled"}
	}
	w := httptest.NewRecorder()
	s.optimizeCloudflare(w, httptest.NewRequest("POST", "/", strings.NewReader(`{"mode":"protocol"}`)).WithContext(ctx))
	if closed != 2 || s.cfLastTest.Load().Stage != "canceled" || s.cfOverride.Load() != nil || s.cfOptimizing.Load() {
		t.Fatal(closed, w.Body.String())
	}
}

type propagatingExperimentDNS struct{ attempts map[string]int }

func (r *propagatingExperimentDNS) LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error) {
	if strings.HasSuffix(host, "trycloudflare.com") {
		r.attempts[host]++
		if r.attempts[host] == 1 {
			return nil, errors.New("NXDOMAIN while propagating")
		}
	}
	return (experimentResolver{}).LookupNetIP(ctx, network, host)
}
func TestCFExperimentValidatesRoutesWithoutDNSOrRecreatingConnectors(t *testing.T) {
	s := experimentServer(t)
	dns := &propagatingExperimentDNS{attempts: map[string]int{}}
	s.cfResolver = dns
	created, closed, downloads := 0, 0, 0
	s.cfStart = func(_ context.Context, c model.CloudflareSettings) (cfTestTunnel, error) {
		created++
		return cfTestTunnel{Status: model.CloudflareStatus{EdgeIP: c.EdgeIP, Protocol: c.Protocol, RelayURL: "wss://" + c.Protocol + ".trycloudflare.com/relay/v1/wireguard"}, Close: func() { closed++ }}, nil
	}
	s.cfDownload = func(_ context.Context, _ *http.Client, _ string, _ http.Header, ip string, progress func(cf.Sample) error, _ ...[]byte) cf.Sample {
		downloads++
		_ = progress(cf.Sample{Mbps: 25})
		return cf.Sample{IP: ip, Bytes: 8 << 20, Complete: true, Mbps: 25}
	}
	w := httptest.NewRecorder()
	s.optimizeCloudflare(w, httptest.NewRequest("POST", "/", strings.NewReader(`{"mode":"protocol"}`)))
	if created != 2 || closed != 2 || downloads != 2 || s.cfLastTest.Load().Stage != "recommended" {
		t.Fatal(created, closed, downloads, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"phase":"entry"`) || !strings.Contains(w.Body.String(), `"round":1`) {
		t.Fatal("missing entry or sample progress", w.Body.String())
	}
	for _, host := range []string{"http2.trycloudflare.com", "quic.trycloudflare.com"} {
		if dns.attempts[host] != 0 {
			t.Fatal(host, dns.attempts)
		}
	}
}

type disjointExperimentDNS struct{}

func (disjointExperimentDNS) LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error) {
	if host == "http2.trycloudflare.com" {
		return []netip.Addr{netip.MustParseAddr("104.16.230.132")}, nil
	}
	if host == "quic.trycloudflare.com" {
		return []netip.Addr{netip.MustParseAddr("104.16.231.132")}, nil
	}
	return (experimentResolver{}).LookupNetIP(ctx, network, host)
}
func TestCFExperimentDisjointDNSUsesFreshMeasuredEntryWithoutExtraVerification(t *testing.T) {
	s := experimentServer(t)
	s.cfResolver = disjointExperimentDNS{}
	created, closed, verified := 0, 0, []string{}
	s.cfStart = func(_ context.Context, c model.CloudflareSettings) (cfTestTunnel, error) {
		created++
		return cfTestTunnel{Status: model.CloudflareStatus{EdgeIP: c.EdgeIP, Protocol: c.Protocol, RelayURL: "wss://" + c.Protocol + ".trycloudflare.com/relay/v1/wireguard"}, Close: func() { closed++ }}, nil
	}
	s.cfLatency = func(_ context.Context, _ *http.Client, origin string, _ []byte) (time.Duration, error) {
		verified = append(verified, origin)
		return time.Millisecond, nil
	}
	entries := []string{}
	s.cfDownload = func(_ context.Context, _ *http.Client, _ string, _ http.Header, ip string, _ func(cf.Sample) error, _ ...[]byte) cf.Sample {
		entries = append(entries, ip)
		return cf.Sample{IP: ip, Bytes: 8 << 20, Complete: true, Mbps: 20}
	}
	w := httptest.NewRecorder()
	s.optimizeCloudflare(w, httptest.NewRequest("POST", "/", strings.NewReader(`{"mode":"protocol"}`)))
	if created != 2 || closed != 2 || len(verified) != 0 || len(entries) != 2 || s.cfLastTest.Load().Stage != "recommended" {
		t.Fatal(created, closed, verified, entries, w.Body.String())
	}
	for _, ip := range entries {
		if ip != "104.16.230.132" {
			t.Fatal("visit-side destination changed", entries)
		}
	}
}
func TestCFSharedEntryRequiresEveryHostAndDoesNotHideRateLimit(t *testing.T) {
	hosts := []string{"a.trycloudflare.com", "b.trycloudflare.com"}
	ips := []string{"104.16.230.132", "104.16.231.132"}
	calls := 0
	got, err := selectCFSharedEntry(t.Context(), hosts, ips, func(_ context.Context, host, ip string) error {
		calls++
		if ip == ips[0] && host == hosts[1] {
			return errors.New("wrong tunnel routing")
		}
		return nil
	})
	if err != nil || got != ips[1] || calls != 4 {
		t.Fatal(got, err, calls)
	}
	calls = 0
	got, err = selectCFSharedEntry(t.Context(), hosts, ips, func(context.Context, string, string) error { calls++; return errors.New("HTTP 429") })
	if got != "" || err == nil || calls != 1 {
		t.Fatal("rate limit retried", got, err, calls)
	}
	got, err = selectCFSharedEntry(t.Context(), hosts, ips, func(context.Context, string, string) error { return errors.New("unreachable") })
	if got != "" || err == nil {
		t.Fatal("unverified destination accepted", got, err)
	}
}

func TestCFBatchStagesUsePreviousRecommendationAndDoNotApply(t *testing.T) {
	s := experimentServer(t)
	original := s.Snapshot().Settings.Cloudflare.WithDefaults()
	started := []model.CloudflareSettings{}
	byOrigin := map[string]model.CloudflareSettings{}
	closed := 0
	s.cfStart = func(_ context.Context, c model.CloudflareSettings) (cfTestTunnel, error) {
		started = append(started, c)
		origin := fmt.Sprintf("https://stage-%d.trycloudflare.com", len(started))
		byOrigin[origin] = c
		return cfTestTunnel{Status: model.CloudflareStatus{EdgeIP: c.EdgeIP, Protocol: c.Protocol, IPVersion: c.IPVersion, RelayURL: strings.Replace(origin, "https://", "wss://", 1) + "/relay/v1/wireguard"}, Close: func() { closed++ }}, nil
	}
	s.cfLatency = func(context.Context, *http.Client, string, []byte) (time.Duration, error) {
		return 100 * time.Millisecond, nil
	}
	s.cfDownload = func(_ context.Context, _ *http.Client, origin string, _ http.Header, ip string, progress func(cf.Sample) error, _ ...[]byte) cf.Sample {
		c := byOrigin[origin]
		rate := 10.0
		if c.Protocol == "quic" {
			rate = 30
		}
		if c.IPVersion == "6" {
			rate = 60
		}
		_ = progress(cf.Sample{Mbps: rate})
		return cf.Sample{IP: ip, Bytes: 8 << 20, Complete: true, Mbps: rate}
	}
	w := httptest.NewRecorder()
	s.optimizeCloudflare(w, httptest.NewRequest("POST", "/", strings.NewReader(`{"mode":"all","confirmOverride":true}`)))
	report := s.cfLastTest.Load()
	if report == nil || len(report.UploadSamples) == 0 || report.Stage != "recommended" || report.Mode != "all" || report.Settings.Protocol != "quic" || report.Settings.IPVersion != "6" {
		t.Fatal(w.Body.String())
	}
	for _, line := range strings.Split(w.Body.String(), "\n") {
		if line == "" {
			continue
		}
		var progress CloudflareOptimization
		if err := json.Unmarshal([]byte(line), &progress); err != nil {
			t.Fatal(err)
		}
		if progress.Step > 1 && progress.Phase == "entry" {
			t.Fatal("batch returned to access preparation", progress.Step, progress.Reason)
		}
	}
	if s.Snapshot().Settings.Cloudflare.WithDefaults() != original || closed != len(started) {
		t.Fatal("batch changed production settings or leaked connector", closed, started)
	}
	if len(started) < 7 || started[2].Protocol != "quic" || started[3].Protocol != "quic" || started[len(started)-1].IPVersion != "6" {
		t.Fatal("stages did not use selected settings", started)
	}
	for _, c := range started[4:] {
		if c.Protocol != "quic" || c.IPVersion != "6" {
			t.Fatal("later stage lost recommendation", c)
		}
	}
	if !strings.Contains(w.Body.String(), `"step":4`) {
		t.Fatal("missing batch progress")
	}
}

func TestCFBatchFailureLeavesConfigurationUntouched(t *testing.T) {
	s := experimentServer(t)
	before := s.Snapshot().Settings.Cloudflare.WithDefaults()
	s.cfStart = func(context.Context, model.CloudflareSettings) (cfTestTunnel, error) {
		return cfTestTunnel{}, errors.New("HTTP 429")
	}
	w := httptest.NewRecorder()
	s.optimizeCloudflare(w, httptest.NewRequest("POST", "/", strings.NewReader(`{"mode":"all","confirmOverride":true}`)))
	if s.cfLastTest.Load().Stage != "failed" || s.Snapshot().Settings.Cloudflare.WithDefaults() != before || s.cfOptimizing.Load() {
		t.Fatal(w.Body.String())
	}
}

func TestCFBatchSkipsUnavailableIPv6AndContinuesOtherStages(t *testing.T) {
	s := experimentServer(t)
	s.cfProbe = func(context.Context, string, string) error { return errors.New("no IPv6 route") }
	s.cfStart = func(_ context.Context, c model.CloudflareSettings) (cfTestTunnel, error) {
		return cfTestTunnel{Status: model.CloudflareStatus{EdgeIP: c.EdgeIP, Protocol: c.Protocol, IPVersion: c.IPVersion, RelayURL: "wss://test.trycloudflare.com/relay/v1/wireguard"}, Close: func() {}}, nil
	}
	s.cfLatency = func(context.Context, *http.Client, string, []byte) (time.Duration, error) {
		return 100 * time.Millisecond, nil
	}
	s.cfDownload = func(_ context.Context, _ *http.Client, _ string, _ http.Header, ip string, _ func(cf.Sample) error, _ ...[]byte) cf.Sample {
		return cf.Sample{IP: ip, Bytes: 8 << 20, Complete: true, Mbps: 20}
	}
	w := httptest.NewRecorder()
	s.optimizeCloudflare(w, httptest.NewRequest("POST", "/", strings.NewReader(`{"mode":"all","confirmOverride":true}`)))
	if s.cfLastTest.Load().Stage != "recommended" || !strings.Contains(w.Body.String(), `"phase":"skipped"`) {
		t.Fatal(w.Body.String())
	}
}

func TestCFFamilyRecommendationChangesOnlyVersion(t *testing.T) {
	s := experimentServer(t)
	previous := model.CloudflareSettings{Enabled: true, Protocol: "http2", IPVersion: "4", EdgeIP: "198.41.192.7", EdgeMode: "manual"}.WithDefaults()
	s.cfStart = func(_ context.Context, c model.CloudflareSettings) (cfTestTunnel, error) {
		return cfTestTunnel{Status: model.CloudflareStatus{EdgeIP: c.EdgeIP, Protocol: c.Protocol, RelayURL: "wss://ipv" + c.IPVersion + ".trycloudflare.com/relay/v1/wireguard"}, Close: func() {}}, nil
	}
	s.cfDownload = func(_ context.Context, _ *http.Client, origin string, _ http.Header, ip string, _ func(cf.Sample) error, _ ...[]byte) cf.Sample {
		rate := 10.0
		if strings.Contains(origin, "ipv6") {
			rate = 50
		}
		return cf.Sample{IP: ip, Complete: true, Bytes: 8 << 20, Mbps: rate}
	}
	result := s.runCFExperiment(t.Context(), cfTestRequest{Mode: "family"}, previous, false, func(CloudflareOptimization) error { return nil })
	want := previous
	want.IPVersion = "6"
	if result.Stage != "recommended" || result.Settings != want {
		t.Fatal("family recommendation changed another setting", result)
	}
}
