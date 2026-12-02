//go:build !windows

package server

import (
	"context"
	"encoding/json"
	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestCFOptimizationUsesUnpersistedDraftForEveryMode(t *testing.T) {
	for _, mode := range []string{"protocol", "family", "ip", "tcp", "all"} {
		t.Run(mode, func(t *testing.T) {
			s := experimentServer(t)
			saved := s.Snapshot().Settings.Cloudflare.WithDefaults()
			draft := saved
			draft.Enabled = true
			draft.Protocol = "quic"
			draft.IPVersion = "6"
			draft.EdgeIP = "2606:4700:a0::1"
			draft.EdgeMode = "manual"
			draft.TCP.WindowBytes = 8 << 20
			draft.TCP.PacingBPS = 10000000
			started := []model.CloudflareSettings{}
			s.cfStart = func(_ context.Context, c model.CloudflareSettings) (cfTestTunnel, error) {
				started = append(started, c)
				return cfTestTunnel{Status: model.CloudflareStatus{EdgeIP: c.EdgeIP, IPVersion: c.IPVersion, Protocol: c.Protocol, RelayURL: "wss://" + c.Protocol + ".trycloudflare.com/relay/v1/wireguard"}, Close: func() {}}, nil
			}
			s.cfLatency = func(context.Context, *http.Client, string, []byte) (time.Duration, error) {
				return 100 * time.Millisecond, nil
			}
			s.cfDownload = func(_ context.Context, _ *http.Client, _ string, _ http.Header, ip string, _ func(cf.Sample) error, _ ...[]byte) cf.Sample {
				return cf.Sample{IP: ip, Mbps: 20, Complete: true}
			}
			request := cfTestRequest{Mode: mode, Settings: &draft, IPs: []string{"2606:4700:a0::1"}, ConfirmOverride: true}
			body, _ := json.Marshal(request)
			w := httptest.NewRecorder()
			s.optimizeCloudflare(w, httptest.NewRequest("POST", "/", strings.NewReader(string(body))))
			result := s.cfLastTest.Load()
			if w.Code != 200 || result == nil || result.Stage != "recommended" || len(started) == 0 {
				t.Fatal(w.Code, w.Body.String())
			}
			if started[0].IPVersion != draft.IPVersion || started[0].TCP.WindowBytes != draft.TCP.WindowBytes {
				if mode != "family" {
					t.Fatal("test ignored draft", mode, started[0], draft)
				}
			}
			if mode != "protocol" && mode != "family" && mode != "all" && started[0].Protocol != draft.Protocol {
				t.Fatal("draft protocol ignored", started[0])
			}
			if result.Mode != "all" && result.Settings.TCP.WindowBytes != draft.TCP.WindowBytes && mode != "tcp" {
				t.Fatal("unrelated draft baseline discarded", result.Settings)
			}
			if s.Snapshot().Settings.Cloudflare.WithDefaults() != saved || s.cfOverride.Load() != nil {
				t.Fatal("draft test persisted configuration")
			}
		})
	}
}
func TestCFDraftValidationAndFamilyIPRepair(t *testing.T) {
	s := experimentServer(t)
	draft := s.Snapshot().Settings.Cloudflare.WithDefaults()
	draft.TCP.WindowBytes = 1
	body, _ := json.Marshal(cfTestRequest{Mode: "protocol", Settings: &draft})
	w := httptest.NewRecorder()
	s.optimizeCloudflare(w, httptest.NewRequest("POST", "/", strings.NewReader(string(body))))
	if w.Code != 400 || s.cfOptimizing.Load() {
		t.Fatal(w.Code, w.Body.String())
	}
	// A family recommendation must preserve the old IP in the draft. The next IP
	// test can repair it without requiring a save of the incompatible combination.
	draft = s.Snapshot().Settings.Cloudflare.WithDefaults()
	draft.IPVersion = "6"
	draft.EdgeIP = "198.41.192.7"
	draft.EdgeMode = "manual"
	s.cfStart = func(_ context.Context, c model.CloudflareSettings) (cfTestTunnel, error) {
		if c.IPVersion != "6" || !strings.Contains(c.EdgeIP, ":") {
			t.Fatal("IP test did not resolve draft family", c)
		}
		return cfTestTunnel{Status: model.CloudflareStatus{EdgeIP: c.EdgeIP, Protocol: c.Protocol, RelayURL: "wss://draft.trycloudflare.com/relay/v1/wireguard"}, Close: func() {}}, nil
	}
	s.cfDownload = func(_ context.Context, _ *http.Client, _ string, _ http.Header, ip string, _ func(cf.Sample) error, _ ...[]byte) cf.Sample {
		return cf.Sample{IP: ip, Mbps: 20, Complete: true}
	}
	body, _ = json.Marshal(cfTestRequest{Mode: "ip", Settings: &draft, IPs: []string{"2606:4700:a0::1"}})
	w = httptest.NewRecorder()
	s.optimizeCloudflare(w, httptest.NewRequest("POST", "/", strings.NewReader(string(body))))
	if w.Code != 200 || s.cfLastTest.Load().Stage != "recommended" {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestCFDisabledDraftMeasurementStillRequiresNASProof(t *testing.T) {
	api, device := speedFixture(t)
	view := api.store.snapshot()
	view.state.Settings.Cloudflare.Enabled = false
	api.store.publish(view)
	for _, active := range []bool{false, true} {
		api.store.cfOptimizing.Store(active)
		for _, role := range []string{"nas", "forged-nas", "device"} {
			r := httptest.NewRequest("GET", model.SpeedTestPath+"/download?bytes=1024", nil)
			if role == "device" {
				authorizeSpeed(r, api, device)
			} else {
				r.Header = measurementHeaders(api.nasSpeedKey(), "__nas__", model.SpeedTestPath+"/download")
				if role == "forged-nas" {
					r.Header.Set("X-FnCPN-Proof", "wrong")
				}
			}
			w := httptest.NewRecorder()
			api.cloudflareSpeedTest(w, r)
			want := 503
			if active && role == "nas" {
				want = 200
			}
			if active && role == "forged-nas" {
				want = 401
			}
			if w.Code != want {
				t.Fatal(active, role, w.Code, w.Body.String())
			}
		}
	}
}

func TestCFCrossFamilyDraftCanTestProtocolsAndTCPWithoutChangingIP(t *testing.T) {
	for _, mode := range []string{"protocol", "tcp"} {
		for _, family := range []string{"4", "6"} {
			t.Run(mode+family, func(t *testing.T) {
				s := experimentServer(t)
				saved := s.Snapshot().Settings.Cloudflare.WithDefaults()
				draft := saved
				draft.IPVersion = family
				draft.EdgeMode = "manual"
				draft.EdgeIP = "2606:4700:a0::7"
				if family == "6" {
					draft.EdgeIP = "198.41.192.7"
				}
				started := []model.CloudflareSettings{}
				s.cfStart = func(_ context.Context, c model.CloudflareSettings) (cfTestTunnel, error) {
					started = append(started, c)
					if c.IPVersion != family || (strings.Contains(c.EdgeIP, ":")) != (family == "6") {
						t.Fatal("temporary IP does not match requested family", c)
					}
					return cfTestTunnel{Status: model.CloudflareStatus{EdgeIP: c.EdgeIP, IPVersion: c.IPVersion, Protocol: c.Protocol, RelayURL: "wss://" + c.Protocol + ".trycloudflare.com/relay/v1/wireguard"}, Close: func() {}}, nil
				}
				s.cfLatency = func(context.Context, *http.Client, string, []byte) (time.Duration, error) {
					return 100 * time.Millisecond, nil
				}
				s.cfDownload = func(_ context.Context, _ *http.Client, _ string, _ http.Header, ip string, _ func(cf.Sample) error, _ ...[]byte) cf.Sample {
					return cf.Sample{IP: ip, Mbps: 20, Complete: true}
				}
				body, _ := json.Marshal(cfTestRequest{Mode: mode, Settings: &draft, ConfirmOverride: true})
				w := httptest.NewRecorder()
				s.optimizeCloudflare(w, httptest.NewRequest("POST", "/", strings.NewReader(string(body))))
				result := s.cfLastTest.Load()
				if w.Code != 200 || result == nil || result.Stage != "recommended" || result.Settings.EdgeIP != draft.EdgeIP || result.Settings.IPVersion != family {
					t.Fatal(w.Code, w.Body.String())
				}
				if mode == "protocol" && (len(started) != 2 || started[0].EdgeIP != started[1].EdgeIP) {
					t.Fatal("protocol comparison changed IP", started)
				}
				if s.Snapshot().Settings.Cloudflare.WithDefaults() != saved {
					t.Fatal("temporary IP persisted")
				}
			})
		}
	}
}
func TestCFCrossFamilyDraftDoesNotBypassValueValidation(t *testing.T) {
	for _, bad := range []string{"family", "ip", "protocol"} {
		t.Run(bad, func(t *testing.T) {
			s := experimentServer(t)
			draft := s.Snapshot().Settings.Cloudflare.WithDefaults()
			switch bad {
			case "family":
				draft.IPVersion = "bogus"
			case "ip":
				draft.EdgeIP = "127.0.0.1"
			case "protocol":
				draft.Protocol = "bogus"
			}
			body, _ := json.Marshal(cfTestRequest{Mode: "protocol", Settings: &draft})
			w := httptest.NewRecorder()
			s.optimizeCloudflare(w, httptest.NewRequest("POST", "/", strings.NewReader(string(body))))
			if w.Code != 400 || s.cfOptimizing.Load() {
				t.Fatal(w.Code, w.Body.String())
			}
		})
	}
}

func TestCloudflareEdgeOverridePersistsAndCanBeCleared(t *testing.T) {
	dir := t.TempDir()
	service, err := OpenService(dir, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	service.cfResolver = cfTestResolver{}
	cfg := service.Snapshot().Settings.Cloudflare
	cfg.EdgeIP = "198.41.200.63"
	if _, err = service.UpdateNetworks(t.Context(), NetworkUpdate{Cloudflare: &cfg}); err != nil {
		t.Fatal(err)
	}
	restored, err := OpenService(dir, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if restored.Snapshot().Settings.Cloudflare.EdgeIP != cfg.EdgeIP {
		t.Fatal("override lost on restart")
	}
	restored.cfResolver = cfTestResolver{}
	cfg.EdgeIP = ""
	if _, err = restored.UpdateNetworks(t.Context(), NetworkUpdate{Cloudflare: &cfg}); err != nil {
		t.Fatal(err)
	}
	restored, err = OpenService(dir, nil, nil)
	if err != nil || restored.Snapshot().Settings.Cloudflare.EdgeIP != "" {
		t.Fatal("automatic selection not restored", err)
	}
}

type cfTestResolver struct{}

func (cfTestResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr("198.41.200.63")}, nil
}
