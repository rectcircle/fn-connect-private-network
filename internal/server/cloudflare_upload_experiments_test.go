//go:build !windows

package server

import (
	"context"
	"errors"
	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestCFExperimentsRunTwoDirectionsForEveryTarget(t *testing.T) {
	for _, mode := range []string{"protocol", "family", "ip", "tcp"} {
		t.Run(mode, func(t *testing.T) {
			s := experimentServer(t)
			before := s.Snapshot().Settings.Cloudflare.WithDefaults()
			started, closed := 0, 0
			order := []string{}
			s.cfStart = func(_ context.Context, c model.CloudflareSettings) (cfTestTunnel, error) {
				started++
				return cfTestTunnel{Status: model.CloudflareStatus{EdgeIP: c.EdgeIP, Protocol: c.Protocol, IPVersion: c.IPVersion, RelayURL: "wss://" + c.Protocol + ".trycloudflare.com/relay/v1/wireguard"}, Close: func() { closed++ }}, nil
			}
			s.cfLatency = func(context.Context, *http.Client, string, []byte) (time.Duration, error) {
				return 100 * time.Millisecond, nil
			}
			s.cfDownload = func(_ context.Context, _ *http.Client, _ string, _ http.Header, ip string, progress func(cf.Sample) error, _ ...[]byte) cf.Sample {
				order = append(order, "D")
				_ = progress(cf.Sample{Mbps: 20, ElapsedMS: 5000})
				return cf.Sample{IP: ip, Mbps: 20, ElapsedMS: 10000, Complete: true}
			}
			s.cfUpload = func(_ context.Context, _ *http.Client, _ string, h http.Header, ip string, progress func(cf.Sample) error, key []byte) cf.Sample {
				order = append(order, "U")
				if h.Get("X-FnCPN-Device") != "__nas__" || len(key) != 32 {
					t.Fatal("wrong upload identity")
				}
				_ = progress(cf.Sample{Mbps: 2, ElapsedMS: 5000})
				return cf.Sample{IP: ip, Mbps: 2, ElapsedMS: 10000, Complete: true}
			}
			liveUpload := false
			result := s.runCFExperiment(t.Context(), cfTestRequest{Mode: mode, IPs: []string{"198.41.192.7", "198.41.192.27"}, ConfirmOverride: true}, before, mode == "tcp", func(row CloudflareOptimization) error {
				if row.Direction == "upload" && row.ElapsedMS == 5000 && row.Mbps == 2 {
					liveUpload = true
				}
				return nil
			})
			if result.Stage != "recommended" || started != closed || len(order) != started*2 || len(result.Samples) != started || len(result.UploadSamples) != started || !liveUpload {
				t.Fatal(result, started, closed, order)
			}
			if strings.Join(order, "") != strings.Repeat("DU", started) {
				t.Fatal("direction/round order", order)
			}
			if s.Snapshot().Settings.Cloudflare.WithDefaults() != before || s.cfOverride.Load() != nil {
				t.Fatal("measurement changed production settings")
			}
			if mode == "tcp" {
				want := calibratedTCP(20, 100*time.Millisecond, before.TCP)
				if result.Settings.TCP.WindowBytes != want.WindowBytes || result.Settings.TCP.PacingBPS != want.PacingBPS {
					t.Fatal("TCP baseline used weighted score instead of download", result.Settings.TCP, want)
				}
			}
		})
	}
}
func TestCFUploadInfluencesRecommendationAndIncompleteUploadsCannotWin(t *testing.T) {
	for _, mode := range []string{"weighted", "incomplete", "all-incomplete", "canceled", "rate-limit"} {
		t.Run(mode, func(t *testing.T) {
			s := experimentServer(t)
			before := s.Snapshot().Settings.Cloudflare.WithDefaults()
			closed := 0
			s.cfStart = func(_ context.Context, c model.CloudflareSettings) (cfTestTunnel, error) {
				return cfTestTunnel{Status: model.CloudflareStatus{EdgeIP: c.EdgeIP, Protocol: c.Protocol, RelayURL: "wss://" + c.Protocol + ".trycloudflare.com/relay/v1/wireguard"}, Close: func() { closed++ }}, nil
			}
			s.cfDownload = func(_ context.Context, _ *http.Client, origin string, _ http.Header, ip string, _ func(cf.Sample) error, _ ...[]byte) cf.Sample {
				rate := 100.0
				if strings.Contains(origin, "quic") {
					rate = 95
				}
				return cf.Sample{IP: ip, Mbps: rate, Complete: true}
			}
			s.cfUpload = func(_ context.Context, _ *http.Client, origin string, _ http.Header, ip string, progress func(cf.Sample) error, _ []byte) cf.Sample {
				rate := 1.0
				if strings.Contains(origin, "quic") {
					rate = 30
				}
				sample := cf.Sample{IP: ip, Mbps: rate, ElapsedMS: 10000, Complete: true}
				if mode == "rate-limit" {
					sample.Complete = false
					sample.Error = "upload HTTP 429"
				}
				if mode == "all-incomplete" || mode == "incomplete" && strings.Contains(origin, "quic") {
					sample.Complete = false
					sample.Error = "upload interrupted"
				}
				if err := progress(sample); err != nil {
					sample.Complete = false
					sample.Error = err.Error()
				}
				return sample
			}
			result := s.runCFExperiment(t.Context(), cfTestRequest{Mode: "protocol"}, before, false, func(row CloudflareOptimization) error {
				if mode == "canceled" && row.Direction == "upload" {
					return errors.New("observer closed")
				}
				return nil
			})
			if closed != 2 || s.Snapshot().Settings.Cloudflare.WithDefaults() != before {
				t.Fatal("connector leak or implicit save", closed)
			}
			switch mode {
			case "weighted":
				if result.Stage != "recommended" || result.Settings.Protocol != "quic" {
					t.Fatal(result)
				}
			case "incomplete":
				if result.Stage != "recommended" || result.Settings.Protocol != "http2" {
					t.Fatal(result)
				}
			case "all-incomplete":
				if result.Stage != "completed" || !strings.Contains(result.Reason, "下载和上传") {
					t.Fatal(result)
				}
			case "rate-limit":
				if result.Stage != "failed" || s.cfCooldown.Load() <= time.Now().Unix() || len(result.UploadSamples) != 1 {
					t.Fatal(result)
				}
			case "canceled":
				if result.Stage != "canceled" {
					t.Fatal(result)
				}
			}
		})
	}
}
