//go:build !windows

package server

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

func TestCloudflareMeasurementRequiresProofAndKeepsLANSourceCheck(t *testing.T) {
	api, device := speedFixture(t)
	handler := api.cloudflareRelayHandler()
	request := httptest.NewRequest("GET", model.SpeedTestPath+"/download?bytes=1024", nil)
	authorizeSpeed(request, api, device)
	request.RemoteAddr = "203.0.113.7:5555"
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, request)
	if w.Code != 200 || w.Body.Len() != 1024 {
		t.Fatal(w.Code, w.Body.Len(), w.Body.String())
	}
	w = httptest.NewRecorder()
	api.ServeHTTP(w, request)
	if w.Code != 401 {
		t.Fatal("LAN source restriction removed", w.Code)
	}
	request.Header.Set("X-FnCPN-Proof", "wrong")
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, request)
	if w.Code != 401 {
		t.Fatal("CF proof bypass", w.Code)
	}
	request = httptest.NewRequest("GET", model.SpeedTestPath+"/download?bytes=1024", nil)
	request.Header = measurementHeaders(api.nasSpeedKey(), "__nas__", model.SpeedTestPath+"/download")
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, request)
	if w.Code != 200 || w.Body.Len() != 1024 {
		t.Fatal("NAS self-test failed", w.Code)
	}
	w = httptest.NewRecorder()
	api.ServeHTTP(w, request)
	if w.Code == 200 {
		t.Fatal("NAS key accepted on ordinary LAN API")
	}
}
func TestCloudflareOptimizationRequiresOverrideConsentBeforeAnyWork(t *testing.T) {
	api, _ := speedFixture(t)
	view := api.store.snapshot()
	view.state.Settings.Cloudflare.TCP = model.CloudflareTCPSettings{Source: "manual"}.WithDefaults()
	api.store.publish(view)
	server := &HTTPServer{Service: api.store, privateAPI: api}
	w := httptest.NewRecorder()
	server.optimizeCloudflare(w, httptest.NewRequest("POST", "/", strings.NewReader(`{"confirmOverride":false}`)))
	if w.Code != 412 {
		t.Fatal("custom baselines overwritten without consent", w.Code, w.Body.String())
	}
	if api.store.cfOptimizing.Load() || api.store.cfOverride.Load() != nil || api.store.cloudflareRequested.Load() {
		t.Fatal("test changed state before consent")
	}
}
func TestCloudflareSettingsFailWithoutPersistingOrSilentlySwitchingAlgorithm(t *testing.T) {
	api, _ := speedFixture(t)
	before := api.store.Snapshot()
	next := before.Settings.Cloudflare
	next.TCP.Algorithm = "fncpn"
	next.TCP.Source = "manual"
	next.TCP.PacingBPS = 7500000
	if _, err := api.store.UpdateNetworks(t.Context(), NetworkUpdate{Cloudflare: &next}); err == nil {
		t.Fatal("missing privileged algorithm accepted")
	}
	after := api.store.Snapshot()
	a, _ := json.Marshal(before)
	b, _ := json.Marshal(after)
	if string(a) != string(b) {
		t.Fatal("failed settings persisted")
	}
	if api.store.cfOverride.Load() != nil {
		t.Fatal("temporary override left installed")
	}
}

func TestServerSchema3UpgradePreservesDevicesSettingsAndOriginalBackup(t *testing.T) {
	api, _ := speedFixture(t)
	before := api.store.Snapshot()
	document := map[string]any{"version": 3, "state": before}
	data, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err = json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	settings := raw["state"].(map[string]any)["settings"].(map[string]any)
	cloudflare := settings["cloudflare"].(map[string]any)
	delete(cloudflare, "tcp")
	delete(cloudflare, "edgeMode")
	original, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(api.store.store.dir, "state.json"), original, 0600); err != nil {
		t.Fatal(err)
	}
	restored, err := OpenService(api.store.store.dir, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	after := restored.Snapshot()
	if !reflect.DeepEqual(before.Devices, after.Devices) || before.Settings.OverlayCIDR != after.Settings.OverlayCIDR || before.Settings.Cloudflare.Enabled != after.Settings.Cloudflare.Enabled {
		t.Fatal("schema 3 upgrade changed existing devices or settings")
	}
	if after.Settings.Cloudflare.TCP.Algorithm != "system" || after.Settings.Cloudflare.TCP.WindowBytes != 4<<20 {
		t.Fatal("new baseline defaults not established")
	}
	backup, err := os.ReadFile(filepath.Join(api.store.store.dir, "state.schema-3.backup.json"))
	if err != nil || !bytes.Equal(backup, original) {
		t.Fatal("original schema 3 backup missing", err)
	}
}

func TestCFTestTunnelDetectsProvisioning429WithoutRetry(t *testing.T) {
	api, _ := speedFixture(t)
	directory := t.TempDir()
	script := filepath.Join(directory, "limited")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho 'Requesting new quick Tunnel' >&2\necho 'quick tunnel provisioning failed with status 429' >&2\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	api.store.cfLaunch.Store(&cloudflareLaunch{Executable: script, Port: 54790})
	server := &HTTPServer{Service: api.store, privateAPI: api}
	_, err := server.startCFTestTunnel(t.Context(), model.CloudflareSettings{Enabled: true, Protocol: "http2", IPVersion: "4", EdgeIP: "198.41.192.7"}.WithDefaults())
	if err == nil || !strings.Contains(err.Error(), "频控") || api.store.cfCooldown.Load() <= time.Now().Unix() {
		t.Fatal("provisioning 429 was hidden", err)
	}
}

func TestCFLatencyUsesAuthenticatedWebSocketPing(t *testing.T) {
	api, _ := speedFixture(t)
	endpoint := httptest.NewTLSServer(api.cloudflareRelayHandler())
	defer endpoint.Close()
	elapsed, err := measureCFLatency(t.Context(), endpoint.Client(), endpoint.URL, api.nasSpeedKey())
	if err != nil || elapsed <= 0 {
		t.Fatal("authenticated CF ping failed", elapsed, err)
	}
	if _, err = measureCFLatency(t.Context(), endpoint.Client(), endpoint.URL, make([]byte, 32)); err == nil {
		t.Fatal("unauthenticated latency accepted")
	}
}
