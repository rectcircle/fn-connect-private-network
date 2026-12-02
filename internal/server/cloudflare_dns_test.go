//go:build !windows

package server

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

type cfDNSRoundTrip func(*http.Request) (*http.Response, error)

func (f cfDNSRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type cfDNSFixture struct{}

func (cfDNSFixture) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr("198.41.192.7"), netip.MustParseAddr("198.41.200.13")}, nil
}
func TestCFProvisioningForwardsOnlyCreationOverHTTPSAndPreserves429(t *testing.T) {
	service, err := OpenService(t.TempDir(), testNetwork{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	handler := service.cfProvisionHandler(cfDNSRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Scheme != "https" || r.URL.Host != "api.trycloudflare.com" || r.Host != "api.trycloudflare.com" || r.URL.Path != "/tunnel" {
			t.Fatal("wrong provisioning authority", r.URL, r.Host)
		}
		return &http.Response{StatusCode: 429, Header: http.Header{"Retry-After": []string{"300"}}, Body: io.NopCloser(strings.NewReader("rate limited"))}, nil
	}))
	for _, path := range []string{"/", "/ready", "/tunnel?x=1", "/api/v1/admin/networks"} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("POST", path, nil))
		if w.Code != 404 {
			t.Fatal(path, w.Code)
		}
	}
	if calls != 0 {
		t.Fatal("unrelated request forwarded")
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("POST", "/tunnel", strings.NewReader(`{}`)))
	if w.Code != 429 || w.Header().Get("Retry-After") != "300" || service.cfCooldown.Load() <= time.Now().Unix() {
		t.Fatal(w.Code, w.Header())
	}
	second := httptest.NewRecorder()
	handler.ServeHTTP(second, httptest.NewRequest("POST", "/tunnel", nil))
	if calls != 1 || second.Code != 429 {
		t.Fatal("provisioning retried during cooldown", calls, second.Code)
	}
}
func TestCFCLIUsesResolvedLiteralsAndScopedProvisioning(t *testing.T) {
	service, err := OpenService(t.TempDir(), testNetwork{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	service.cfResolver = cfDNSFixture{}
	args, err := service.cfCommandArgs(t.Context(), model.CloudflareSettings{Enabled: true}.WithDefaults(), cloudflareLaunch{Port: 54790, QuickService: "http://127.0.0.1:1234"}, "127.0.0.1:1235")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(args, "198.41.192.7:7844") || !slices.Contains(args, "198.41.200.13:7844") || !slices.Contains(args, "--no-prechecks") || !slices.Contains(args, "http://127.0.0.1:1234") {
		t.Fatal(args)
	}
}

func TestCFCLIIPv6FallbackDoesNotOverwritePinnedPreference(t *testing.T) {
	service, err := OpenService(t.TempDir(), testNetwork{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	service.cfResolver = cfDNSFixture{}
	settings := model.CloudflareSettings{Enabled: true, Protocol: "http2", IPVersion: "6"}.WithDefaults()
	args, err := service.cfCommandArgs(t.Context(), settings, cloudflareLaunch{Port: 54790}, "127.0.0.1:1235")
	if err != nil {
		t.Fatal(err)
	}
	index := slices.Index(args, "--edge-ip-version")
	if index < 0 || args[index+1] != "4" || !slices.Contains(args, "198.41.192.7:7844") {
		t.Fatal("did not fall back", args)
	}
	if settings.IPVersion != "6" {
		t.Fatal("changed preference", settings)
	}
}
