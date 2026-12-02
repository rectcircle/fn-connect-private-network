package client

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/rectcircle/fn-connect-private-network/internal/version"
	"io"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

func TestSpeedTestDiscoveryAndCancellationRestoreIntent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		manager, _, n, _, _ := coordinationFixture(t)
		stop := runCoordinated(t, manager)
		defer stop()
		var final SpeedTestStatus
		if err := manager.RunSpeedTest(t.Context(), SpeedTestRequest{Link: "ipv6"}, func(s SpeedTestStatus) error { final = s; return nil }); err != nil {
			t.Fatal(err)
		}
		if final.Active || len(final.Results) != 1 || final.Results[0].Outcome != "unavailable" || final.Results[0].Reason != "no_server_ipv6" || final.Results[0].Error != "" || n.applies.Load() != 0 {
			t.Fatal(final)
		}
		entered := make(chan struct{}, 1)
		n.apply = func(ctx context.Context, _ model.ClientPlan) (model.ClientPrivilegedStatus, error) {
			entered <- struct{}{}
			<-ctx.Done()
			return model.ClientPrivilegedStatus{}, ctx.Err()
		}
		finished := make(chan error, 1)
		go func() {
			finished <- manager.RunSpeedTest(t.Context(), SpeedTestRequest{Link: "fn-connect"}, func(SpeedTestStatus) error { return nil })
		}()
		synctest.Wait()
		<-entered
		disconnected := make(chan error, 1)
		go func() { disconnected <- manager.Disconnect(t.Context()) }()
		time.Sleep(200 * time.Millisecond)
		synctest.Wait()
		if err := <-finished; err != nil {
			t.Fatal(err)
		}
		if err := <-disconnected; err != nil {
			t.Fatal(err)
		}
		cfg, _ := manager.store.Load()
		if cfg.AutoConnect {
			t.Fatal("disconnect intent was resurrected")
		}
	})
}

func TestSpeedTestDoesNotRejectIPv6WhenInterfaceClassificationIsFalse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, p, n, d, _ := coordinationFixture(t)
		snapshot, _ := p.Snapshot()
		snapshot.HasPublicIPv6 = false
		p.snapshot.Store(&snapshot)
		d.discover = func(context.Context) (Discovery, error) { return Discovery{IPv6: []string{"240e::1"}}, nil }
		m.ipv6RouteChecker = func(context.Context, netip.Addr, int) bool { return true }
		var entered atomic.Bool
		n.apply = func(ctx context.Context, _ model.ClientPlan) (model.ClientPrivilegedStatus, error) {
			if ctx.Value(forcedLinkKey{}) == "ipv6" {
				entered.Store(true)
			}
			return model.ClientPrivilegedStatus{}, model.NewError(model.ErrorUnavailable, "test handshake reached", true)
		}
		stop := runCoordinated(t, m)
		defer stop()
		if err := m.RunSpeedTest(t.Context(), SpeedTestRequest{Link: "ipv6"}, func(SpeedTestStatus) error { return nil }); err != nil {
			t.Fatal(err)
		}
		if !entered.Load() {
			t.Fatal("IPv6 test bypassed ordinary destination route/handshake path")
		}
	})
}

func TestSpeedTunnelVerificationRetriesTransientFailureOnly(t *testing.T) {
	for _, tc := range []struct {
		name    string
		failure error
		want    int
	}{
		{"timeout", context.DeadlineExceeded, 3},
		{"invalid-proof", model.NewError(model.ErrorProtocol, "invalid identity", false), 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				attempts := 0
				probe := SystemLocalProbe{HTTPClient: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { attempts++; return nil, tc.failure })}}
				cfg := model.PrivateAPIConfiguration{Key: base64.RawURLEncoding.EncodeToString(make([]byte, 32)), Endpoints: []string{"192.168.1.2:54790"}}
				ok, err := verifySpeedTunnel(t.Context(), probe, cfg, "device")
				if ok || err == nil || attempts != tc.want {
					t.Fatalf("ok=%v err=%v attempts=%d", ok, err, attempts)
				}
				if tc.want == 3 && !strings.Contains(err.Error(), "deadline exceeded") {
					t.Fatal("underlying timeout lost", err)
				}
				ctx, cancel := context.WithCancel(t.Context())
				cancel()
				_, err = verifySpeedTunnel(ctx, probe, cfg, "device")
				if !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
			})
		})
	}
}

type epochBridge struct {
	*coordinatedBridge
	epoch atomic.Uint64
}

func (b *epochBridge) SessionEpoch() uint64 { return b.epoch.Load() }

func TestSpeedPathCancelsBlockedIOAfterRelayReconnect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		manager, probe, network, _, _ := coordinationFixture(t)
		bridge := &epochBridge{coordinatedBridge: &coordinatedBridge{events: make(chan error, 1)}}
		bridge.connected.Store(true)
		manager.bridge = bridge
		now := time.Now()
		network.status = model.ClientPrivilegedStatus{Active: true, Interface: "utun9", LastHandshake: &now}
		manager.setStatus(model.ClientRelay, "fn-connect", "utun9", nil)
		measurement := &speedMeasurement{Manager: manager, status: SpeedTestStatus{Link: "fn-connect"}}
		snapshot, _ := probe.Snapshot()
		ctx, stop := measurement.watchSpeedPath(t.Context(), snapshot.Fingerprint())
		defer stop()
		// The bridge is already connected again when the observer runs: a boolean
		// health check alone would silently continue waiting on the stale HTTP body.
		bridge.epoch.Add(1)
		time.Sleep(101 * time.Millisecond)
		synctest.Wait()
		if ctx.Err() == nil {
			t.Fatal("stale measurement survived reconnect")
		}
		outcome, reason := speedFailure(context.Cause(ctx))
		if outcome != "failed" || reason != "relay_interrupted" {
			t.Fatal(outcome, reason, context.Cause(ctx))
		}
	})
}

func TestLatencyPreservesServerAuthorizationFailure(t *testing.T) {
	measurement := &speedMeasurement{report: func(SpeedTestStatus) error { return nil }}
	h := &speedHTTP{base: "http://nas", client: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusUnauthorized, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"error":{"code":"AUTH_REQUIRED","message":"expired speed test authorization","retryable":false}}`)), Request: r}, nil
	})}}
	err := measurement.measureLatency(t.Context(), h, model.SpeedTestPath, 0)
	if err == nil || !strings.Contains(err.Error(), "expired speed test authorization") {
		t.Fatalf("lost server rejection: %v", err)
	}
}

func TestNetworkUploadUsesFiniteAcknowledgedRequests(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		manager, p, n, _, _ := coordinationFixture(t)
		now := time.Now()
		n.status = model.ClientPrivilegedStatus{Active: true, Interface: "utun9", LastHandshake: &now}
		manager.setStatus(model.ClientDirect, "ipv6", "utun9", nil)
		measurement := &speedMeasurement{Manager: manager, status: SpeedTestStatus{Results: []SpeedTestResult{{Link: "ipv6"}}}, report: func(SpeedTestStatus) error { return nil }}
		key := make([]byte, 32)
		var requests atomic.Int32
		h := &speedHTTP{base: "https://nas", device: "test", key: key, client: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			requests.Add(1)
			size, _ := strconv.ParseInt(r.URL.Query().Get("chunkBytes"), 10, 64)
			if r.URL.Query().Get("uploadSession") != "" || (size < 256<<10 || size > 4<<20) || r.ContentLength != size {
				t.Errorf("unexpected request: %s (%d bytes)", r.URL.Path, r.ContentLength)
			}
			if n, err := io.Copy(io.Discard, r.Body); err != nil || n != size {
				t.Errorf("incomplete body: %d, %v", n, err)
			}
			select {
			case <-r.Context().Done():
				return nil, r.Context().Err()
			case <-time.After(1100 * time.Millisecond):
			}
			data, _ := json.Marshal(model.SpeedTestStats{Bytes: size, TotalBytes: size})
			stamp, _ := strconv.ParseInt(r.Header.Get("X-FnCPN-Time"), 10, 64)
			header := http.Header{"X-Fncpn-Version": {version.Current}, "X-Fncpn-Upload-Mode": {"chunks-v1"}, "Content-Type": {"application/json"}}
			header.Set("X-FnCPN-Test-Proof", model.SpeedTestResponseProof(key, "test", "POST", model.SpeedTestPath+"/upload", stamp, r.Header.Get("X-FnCPN-Test-Nonce")))
			return &http.Response{StatusCode: 200, Header: header, Body: io.NopCloser(bytes.NewReader(data))}, nil
		})}}
		snapshot, _ := p.Snapshot()
		if err := measurement.measureUpload(t.Context(), h, model.SpeedTestPath, 0, snapshot.Fingerprint()); err != nil {
			t.Fatal(err)
		}
		if measurement.status.Stage != "upload-complete" || measurement.status.Results[0].UploadMbps == nil || measurement.status.TargetSampleMS != 10000 || requests.Load() < 9 {
			t.Fatal(measurement.status, requests.Load())
		}
	})
}
