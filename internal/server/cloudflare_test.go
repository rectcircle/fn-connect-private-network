//go:build !windows

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/coder/websocket"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
	"github.com/rectcircle/fn-connect-private-network/internal/version"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestQuickTunnelDiscoveryUsesReadinessAndValidatedHostname(t *testing.T) {
	ready := false
	hostname := "example.trycloudflare.com"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ready":
			if !ready {
				w.WriteHeader(503)
			}
		case "/quicktunnel":
			w.Write([]byte(`{"hostname":"` + hostname + `"}`))
		default:
			t.Errorf("unexpected endpoint %s", r.URL.Path)
		}
	}))
	defer server.Close()
	address := strings.TrimPrefix(server.URL, "http://")
	if _, err := readQuickTunnel(t.Context(), server.Client(), address); err == nil {
		t.Fatal("published an unready tunnel")
	}
	ready = true
	if target, err := readQuickTunnel(t.Context(), server.Client(), address); err != nil || target != "wss://example.trycloudflare.com/relay/v1/wireguard" {
		t.Fatal(target, err)
	}
	for _, invalid := range []string{"example.com", "example.trycloudflare.com:443", "user@example.trycloudflare.com", "example.trycloudflare.com/other"} {
		hostname = invalid
		if _, err := readQuickTunnel(t.Context(), server.Client(), address); err == nil {
			t.Fatal("accepted invalid hostname", invalid)
		}
	}
}
func TestCloudflareRuntimeNotifiesExistingWatchAndRevokesOldAddress(t *testing.T) {
	service, err := OpenService(t.TempDir(), testNetwork{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	enabled := model.CloudflareSettings{Enabled: true}
	if _, err = service.UpdateNetworks(t.Context(), NetworkUpdate{Cloudflare: &enabled}); err != nil {
		t.Fatal(err)
	}
	before := service.configChanges.Current()
	first := model.CloudflareStatus{Enabled: true, State: "ready", RelayURL: "wss://first.trycloudflare.com/relay/v1/wireguard", InstanceID: "first"}
	service.publishCloudflare(first)
	if service.configChanges.Current() == before {
		t.Fatal("runtime update failed to wake existing configuration watch")
	}
	device, _, err := service.RegisterDevice(t.Context(), "client", apiTestPublicKey())
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := service.clientConfiguration(device.Device.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Cloudflare.RelayURL != first.RelayURL {
		t.Fatal("device configuration missing URL")
	}
	service.publishCloudflare(model.CloudflareStatus{Enabled: true, State: "starting", InstanceID: "second"})
	cfg, err = service.clientConfiguration(device.Device.ID)
	if err != nil || cfg.Cloudflare.RelayURL != "" || cfg.Cloudflare.InstanceID != "second" {
		t.Fatal("old address survived replacement", cfg.Cloudflare, err)
	}
	enabled.Enabled = false
	if _, err = service.UpdateNetworks(t.Context(), NetworkUpdate{Cloudflare: &enabled}); err != nil {
		t.Fatal(err)
	}
	if service.snapshot().cloudflare.State != "disabled" || service.snapshot().cloudflare.RelayURL != "" {
		t.Fatal("disable was not atomic")
	}
	// Runtime addresses must not leak into persistent server settings.
	restored, err := OpenService(service.store.dir, testNetwork{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if restored.snapshot().cloudflare.RelayURL != "" {
		t.Fatal("persisted transient URL")
	}
}

// Exercise the real CLI boundary without reaching Cloudflare or exposing a LAN listener.
func TestCloudflareProcessHelper(t *testing.T) {
	if os.Getenv("FNCPN_CF_TEST_HELPER") != "1" {
		return
	}
	// Check the real pinned CLI's flag spelling, not just its metrics address.
	args := strings.Join(os.Args, " ")
	if !strings.Contains(args, "--output json") || strings.Contains(args, "--logformat") {
		os.Exit(5)
	}
	var address string
	for i, arg := range os.Args {
		if arg == "--metrics" && i+1 < len(os.Args) {
			address = os.Args[i+1]
		}
	}
	if address == "" {
		os.Exit(2)
	}
	file, err := os.OpenFile(os.Getenv("FNCPN_CF_TEST_RECORD"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		os.Exit(3)
	}
	fmt.Fprintln(file, os.Getpid())
	file.Close()
	argsFile, err := os.OpenFile(os.Getenv("FNCPN_CF_TEST_RECORD")+".args", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		os.Exit(6)
	}
	json.NewEncoder(argsFile).Encode(os.Args)
	argsFile.Close()

	mux := http.NewServeMux()
	unready := os.Getenv("FNCPN_CF_TEST_UNREADY") == "1"
	if unready {
		fmt.Fprintln(os.Stderr, `{"level":"warn","message":"Unable to establish connection with Cloudflare edge","error":"TLS handshake with edge error: dial tcp 198.41.192.27:7844: i/o timeout"}`)
	}
	mux.HandleFunc("/ready", func(w http.ResponseWriter, r *http.Request) {
		if unready {
			w.WriteHeader(503)
		} else {
			w.WriteHeader(200)
		}
	})
	mux.HandleFunc("/quicktunnel", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"hostname":"p%d.trycloudflare.com"}`, os.Getpid())
	})
	if err := http.ListenAndServe(address, mux); err != nil {
		os.Exit(4)
	}
	os.Exit(0)
}
func TestCloudflareOwnsOneCLIAndReapsItOnShutdown(t *testing.T) {
	directory := t.TempDir()
	record := filepath.Join(directory, "processes")
	t.Setenv("FNCPN_CF_TEST_HELPER", "1")
	t.Setenv("FNCPN_CF_TEST_RECORD", record)
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(directory, "cloudflared")
	if err = os.WriteFile(script, []byte("#!/bin/sh\nexec '"+strings.ReplaceAll(executable, "'", "'\\''")+"' -test.run=^TestCloudflareProcessHelper$ -- \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	service, err := OpenService(t.TempDir(), testNetwork{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	enabled := model.CloudflareSettings{Enabled: true}
	if _, err = service.UpdateNetworks(t.Context(), NetworkUpdate{Cloudflare: &enabled}); err != nil {
		t.Fatal(err)
	}
	device, _, err := service.RegisterDevice(t.Context(), "first-user", apiTestPublicKey())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	service.cfResolver = cfTestResolver{}
	go func() { defer close(done); service.RunCloudflare(ctx, script, 54790) }()
	// Merely enabling the setting, reading configuration and watching it never starts a process.
	time.Sleep(1100 * time.Millisecond)
	if service.snapshot().cloudflare.State != "idle" {
		t.Fatal("enabled tunnel did not wait for use")
	}
	if _, err = os.Stat(record); !os.IsNotExist(err) {
		t.Fatal("CLI started before demand", err)
	}
	if _, err = service.clientConfiguration(device.Device.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = service.ActivateCloudflare("missing-device"); err == nil {
		t.Fatal("unknown device activated tunnel")
	}
	if service.cloudflareRequested.Load() {
		t.Fatal("invalid activation recorded demand")
	}
	for range 3 {
		if _, err = service.ActivateCloudflare(device.Device.ID); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.NewTimer(8 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for service.snapshot().cloudflare.State != "ready" {
		select {
		case <-deadline.C:
			t.Fatal("CLI never became ready", service.snapshot().cloudflare)
		case <-ticker.C:
		}
	}
	status := service.snapshot().cloudflare
	if status.InstanceID == "" || status.RelayURL == "" {
		t.Fatal("missing runtime identity")
	}
	// Repeated activation is idempotent and client disappearance does not stop the tunnel.
	if _, err = service.ActivateCloudflare(device.Device.ID); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1100 * time.Millisecond)
	if service.snapshot().cloudflare.RelayURL != status.RelayURL {
		t.Fatal("client disappearance reclaimed shared tunnel")
	}
	// Ordinary state/network publication must not recreate the process or lose its URL.
	if err = service.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	if service.snapshot().cloudflare.InstanceID != status.InstanceID {
		t.Fatal("network update replaced tunnel")
	}
	data, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	if len(strings.Fields(string(data))) != 1 {
		t.Fatal("more than one child", string(data))
	}
	// Changing only TCP baselines updates policy metadata without creating a new Quick Tunnel.
	tcpOnly := service.cfRuntimeSettings()
	tcpOnly.TCP.PacingBPS += 125000
	service.cfOverride.Store(&tcpOnly)
	tcpDeadline := time.Now().Add(4 * time.Second)
	for {
		running := service.cfRunning.Load()
		if running != nil && *running == tcpOnly {
			break
		}
		if time.Now().After(tcpDeadline) {
			t.Fatal("TCP settings not observed")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if service.snapshot().cloudflare.InstanceID != status.InstanceID {
		t.Fatal("TCP policy update recreated tunnel")
	}
	service.cfOverride.Store(nil)
	// Admin settings change rebuilds this process and revokes its old instance.
	configured := model.CloudflareSettings{Enabled: true, Protocol: "auto", IPVersion: "4"}
	if _, err = service.UpdateNetworks(t.Context(), NetworkUpdate{Cloudflare: &configured}); err != nil {
		t.Fatal(err)
	}
	replacementDeadline := time.After(6 * time.Second)
	for {
		current := service.snapshot().cloudflare
		if current.State == "ready" && current.InstanceID != status.InstanceID {
			break
		}
		select {
		case <-replacementDeadline:
			t.Fatal("settings change did not rebuild connector")
		case <-ticker.C:
		}
	}
	argumentData, err := os.ReadFile(record + ".args")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(argumentData)), "\n")
	if len(lines) != 2 {
		t.Fatal("unexpected process count after rebuild", len(lines))
	}
	for index, want := range []string{"--protocol http2 --edge-ip-version 4", "--protocol auto --edge-ip-version 4"} {
		var args []string
		if err = json.Unmarshal([]byte(lines[index]), &args); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(strings.Join(args, " "), want) {
			t.Fatal("CLI settings not applied", args)
		}
	}
	restored, err := OpenService(service.store.dir, testNetwork{}, nil)
	if err != nil || restored.Snapshot().Settings.Cloudflare != configured.WithDefaults() {
		t.Fatal("options not persisted", err)
	}
	data, err = os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(8 * time.Second):
		t.Fatal("child was not reaped")
	}
	if service.snapshot().cloudflare.RelayURL != "" {
		t.Fatal("stopped CLI left its URL available")
	}
	for _, value := range strings.Fields(string(data)) {
		pid, err := strconv.Atoi(value)
		if err != nil {
			t.Fatal(err)
		}
		process, err := os.FindProcess(pid)
		if err == nil && process.Signal(syscall.Signal(0)) == nil {
			t.Fatal("orphan cloudflared", pid)
		}
	}
}

func TestCloudflareServerSchemaTwoUpgradePreservesRegisteredDevices(t *testing.T) {
	directory := t.TempDir()
	service, err := OpenService(directory, testNetwork{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = service.RegisterDevice(t.Context(), "existing-client", apiTestPublicKey()); err != nil {
		t.Fatal(err)
	}
	previous := service.Snapshot()
	raw, err := os.ReadFile(filepath.Join(directory, stateFileName))
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]json.RawMessage
	json.Unmarshal(raw, &doc)
	doc["version"] = json.RawMessage("2")
	var state map[string]json.RawMessage
	json.Unmarshal(doc["state"], &state)
	var settings map[string]json.RawMessage
	json.Unmarshal(state["settings"], &settings)
	delete(settings, "cloudflare")
	state["settings"], _ = json.Marshal(settings)
	doc["state"], _ = json.Marshal(state)
	legacy, _ := json.Marshal(doc)
	if err = os.WriteFile(filepath.Join(directory, stateFileName), legacy, 0600); err != nil {
		t.Fatal(err)
	}
	upgraded, err := OpenService(directory, testNetwork{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(previous, upgraded.Snapshot()) {
		t.Fatal("server upgrade changed identities/settings")
	}
	backup, err := os.ReadFile(filepath.Join(directory, "state.schema-2.backup.json"))
	if err != nil || !bytes.Equal(backup, legacy) {
		t.Fatal("missing downgrade backup", err)
	}
}

func TestCloudflareAnonymousWebSocketOnlyForwardsBoundedDatagramsToWireGuard(t *testing.T) {
	udp, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	echo := make(chan error, 1)
	go func() {
		buffer := make([]byte, 65536)
		udp.SetReadDeadline(time.Now().Add(3 * time.Second))
		n, peer, err := udp.ReadFromUDP(buffer)
		if err == nil {
			_, err = udp.WriteToUDP(buffer[:n], peer)
		}
		echo <- err
	}()
	service, err := OpenService(t.TempDir(), testNetwork{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	view := service.snapshot()
	view.state.Settings.Cloudflare.Enabled = true
	view.state.Settings.Cloudflare.TCP = model.CloudflareTCPSettings{Algorithm: "system"}.WithDefaults()
	view.network = model.ServerNetworkSnapshot{Fresh: true, RefreshedAt: time.Now(), Network: model.ServerPrivilegedStatus{Active: true, ListenPort: uint16(udp.LocalAddr().(*net.UDPAddr).Port)}}
	service.publish(view)
	private := &PrivateAPIService{store: service}
	httpServer := httptest.NewServer(private.cloudflareRelayHandler())
	defer httpServer.Close()
	for _, path := range []string{"/api/v1/admin/snapshot", "/api/v1/probe", "/ready", "/quicktunnel"} {
		response, err := http.Get(httpServer.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != 404 {
			t.Fatal("exposed private endpoint", path, response.StatusCode)
		}
	}
	address := "ws" + strings.TrimPrefix(httpServer.URL, "http") + "/relay/v1/wireguard"
	headers := http.Header{"X-FnCPN-Client-Version": {version.Current}}
	connection, response, err := websocket.Dial(ctx, address, &websocket.DialOptions{HTTPHeader: headers})
	if err != nil {
		t.Fatal(err, response)
	}
	defer connection.CloseNow()
	payload := []byte{4, 0, 0, 0, 0xff, 0x12, 0x34, 0x56}
	if err = connection.Write(ctx, websocket.MessageBinary, payload); err != nil {
		t.Fatal(err)
	}
	kind, result, err := connection.Read(ctx)
	if err != nil || kind != websocket.MessageBinary || !bytes.Equal(result, payload) {
		t.Fatal("datagram boundary changed", result, err)
	}
	if err = <-echo; err != nil {
		t.Fatal(err)
	}
	// A missing/mismatched product version must not bypass bootstrap admission.
	bad, _, err := websocket.Dial(ctx, address, nil)
	if bad != nil {
		bad.CloseNow()
	}
	if err == nil {
		t.Fatal("accepted missing version")
	}
}

func TestCloudflareDefaultAndExplicitDisableSurviveReload(t *testing.T) {
	directory := t.TempDir()
	service, err := OpenService(directory, testNetwork{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !service.Snapshot().Settings.Cloudflare.Enabled || service.snapshot().cloudflare.State != "idle" {
		t.Fatal("default must be permitted and idle")
	}
	disabled := model.CloudflareSettings{Enabled: false}
	if _, err = service.UpdateNetworks(t.Context(), NetworkUpdate{Cloudflare: &disabled}); err != nil {
		t.Fatal(err)
	}
	reloaded, err := OpenService(directory, testNetwork{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Snapshot().Settings.Cloudflare.Enabled || reloaded.snapshot().cloudflare.State != "disabled" {
		t.Fatal("explicit disable was lost")
	}
	enabled := model.CloudflareSettings{Enabled: true}
	if _, err = reloaded.UpdateNetworks(t.Context(), NetworkUpdate{Cloudflare: &enabled}); err != nil {
		t.Fatal(err)
	}
	if reloaded.cloudflareRequested.Load() || reloaded.snapshot().cloudflare.State != "idle" {
		t.Fatal("enable should only permit first use")
	}
}

func TestCloudflareActivationUsesExistingAuthenticatedConfigurationPath(t *testing.T) {
	service, err := OpenService(t.TempDir(), testNetwork{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	device, _, err := service.RegisterDevice(t.Context(), "client", apiTestPublicKey())
	if err != nil {
		t.Fatal(err)
	}
	handler := NewHTTPHandler(service, nil)
	request := func(authenticated bool, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/devices/"+device.Device.ID+"/config", strings.NewReader(body))
		r.Header.Set("X-FnCPN-Version", version.Current)
		if authenticated {
			r.Header.Set("X-Trim-Userid", "user")
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if w := request(false, `{"activateLink":"cloudflare"}`); w.Code < 400 {
		t.Fatal("unauthenticated activation accepted")
	}
	if w := request(true, `{"activateLink":"other"}`); w.Code < 400 {
		t.Fatal("unknown operation accepted")
	}
	if service.cloudflareRequested.Load() {
		t.Fatal("invalid request started tunnel")
	}
	if w := request(true, `{"activateLink":"cloudflare"}`); w.Code != http.StatusOK {
		t.Fatal(w.Code, w.Body.String())
	}
	if !service.cloudflareRequested.Load() || service.snapshot().cloudflare.State != "starting" {
		t.Fatal("activation did not publish preparation")
	}
	disabled := model.CloudflareSettings{Enabled: false}
	if _, err = service.UpdateNetworks(t.Context(), NetworkUpdate{Cloudflare: &disabled}); err != nil {
		t.Fatal(err)
	}
	if service.cloudflareRequested.Load() {
		t.Fatal("disable retained demand")
	}
	if w := request(true, `{"activateLink":"cloudflare"}`); w.Code < 400 {
		t.Fatal("disabled tunnel activated")
	}
}

func TestCloudflareCLIPlainTextStartupErrorIsPublished(t *testing.T) {
	directory := t.TempDir()
	script := filepath.Join(directory, "cloudflared")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho 'Incorrect Usage. flag provided but not defined: -invalid-option'\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	service, err := OpenService(t.TempDir(), testNetwork{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	device, _, err := service.RegisterDevice(t.Context(), "client", apiTestPublicKey())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.ActivateCloudflare(device.Device.ID); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	service.cfResolver = cfTestResolver{}
	go func() { defer close(done); service.RunCloudflare(ctx, script, 54790) }()
	defer func() { cancel(); <-done }()
	deadline := time.After(5 * time.Second)
	for {
		status := service.snapshot().cloudflare
		if status.State == "failed" {
			if status.LastError == nil || !strings.Contains(model.ErrorDetail(status.LastError), "invalid-option") {
				t.Fatal("startup error lost", status.LastError)
			}
			return
		}
		select {
		case <-deadline:
			t.Fatal("startup failure not published")
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func TestCloudflareConnectingWarningIsPublishedBeforePreparationTimeout(t *testing.T) {
	directory := t.TempDir()
	t.Setenv("FNCPN_CF_TEST_HELPER", "1")
	t.Setenv("FNCPN_CF_TEST_UNREADY", "1")
	t.Setenv("FNCPN_CF_TEST_RECORD", filepath.Join(directory, "processes"))
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(directory, "cloudflared")
	if err = os.WriteFile(script, []byte("#!/bin/sh\nexec '"+strings.ReplaceAll(executable, "'", "'\\''")+"' -test.run=^TestCloudflareProcessHelper$ -- \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	service, err := OpenService(t.TempDir(), testNetwork{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	device, _, err := service.RegisterDevice(t.Context(), "client", apiTestPublicKey())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.ActivateCloudflare(device.Device.ID); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	service.cfResolver = cfTestResolver{}
	go func() { defer close(done); service.RunCloudflare(ctx, script, 54790) }()
	defer func() { cancel(); <-done }()
	deadline := time.After(5 * time.Second)
	for {
		status := service.snapshot().cloudflare
		if status.LastError != nil {
			if status.State != "starting" || status.LastError.Code != model.ErrorUnavailable || !strings.Contains(model.ErrorDetail(status.LastError), "TLS handshake with edge") {
				t.Fatal("edge failure not retained", status)
			}
			return
		}
		select {
		case <-deadline:
			t.Fatal("connection warning hidden until timeout")
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func TestCloudflareUnreadyWatchdogRestartsStuckProcess(t *testing.T) {
	directory := t.TempDir()
	record := filepath.Join(directory, "processes")
	t.Setenv("FNCPN_CF_TEST_HELPER", "1")
	t.Setenv("FNCPN_CF_TEST_UNREADY", "1")
	t.Setenv("FNCPN_CF_TEST_RECORD", record)
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(directory, "cloudflared")
	if err = os.WriteFile(script, []byte("#!/bin/sh\nexec '"+strings.ReplaceAll(executable, "'", "'\\''")+"' -test.run=^TestCloudflareProcessHelper$ -- \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	service, err := OpenService(t.TempDir(), testNetwork{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	service.cfUnreadyTimeout = 200 * time.Millisecond
	service.cfPollInterval = 50 * time.Millisecond
	device, _, err := service.RegisterDevice(t.Context(), "client", apiTestPublicKey())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.ActivateCloudflare(device.Device.ID); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	service.cfResolver = cfTestResolver{}
	go func() { defer close(done); service.RunCloudflare(ctx, script, 54790) }()
	defer func() { cancel(); <-done }()

	deadline := time.After(6 * time.Second)
	for {
		data, readErr := os.ReadFile(record)
		if readErr == nil {
			lines := strings.Fields(string(data))
			if len(lines) >= 2 && lines[0] != lines[1] {
				return
			}
		}
		select {
		case <-deadline:
			data, _ := os.ReadFile(record)
			t.Fatalf("expected watchdog to terminate and restart stuck cloudflared; recorded pids=%q", strings.TrimSpace(string(data)))
		case <-time.After(30 * time.Millisecond):
		}
	}
}
