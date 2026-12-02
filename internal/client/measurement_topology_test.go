package client

import (
	"context"
	"strings"
	"testing"
	"time"

	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

func TestSpeedTestTopologyMatchesActualRoutesAndTransferDirection(t *testing.T) {
	for _, link := range []string{"ipv6", "fn-connect", "cloudflare", "cloudflare-http"} {
		for _, stage := range []string{"latency", "download", "upload", "upload-warmup", "upload-confirming", "completed"} {
			s := SpeedTestStatus{Link: link, Stage: stage, Active: stage != "completed"}
			topology := SpeedTestTopology(s)
			hops := 2
			if link != "ipv6" {
				hops = 3
			}
			if len(topology.Nodes) != hops || topology.Nodes[0].Kind != "device" || topology.Nodes[hops-1].Kind != "nas" {
				t.Fatalf("%s: %#v", link, topology)
			}
			if link == "cloudflare-http" && topology.Nodes[1].Kind != "cloudflare" {
				t.Fatal("raw HTTP must go through Cloudflare")
			}
			want := ""
			switch stage {
			case "latency":
				want = "bidirectional"
			case "download":
				want = "download"
			case "upload", "upload-warmup":
				want = "upload"
			}
			if topology.Flow != want {
				t.Fatalf("%s/%s flow=%s want %s", link, stage, topology.Flow, want)
			}
			s.Active = false
			if SpeedTestTopology(s).Flow != "" {
				t.Fatal("terminal state must stop packets")
			}
		}
	}
}
func TestRawMeasurementUsesFixedPoolAddressWithoutDNSOrReselection(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	cfg, _ := m.store.Load()
	saved := model.CloudflareEntry{IPVersion: "4", IP: "103.31.4.209", Source: "manual"}
	if err := m.store.saveEntry(cfg.FNID, saved); err != nil {
		t.Fatal(err)
	}
	m.cfResolver = noEntryDNS{t}
	m.cfPublicProbe = func(context.Context, string) (cf.ClientProbe, error) {
		t.Error("fixed entry must not rerun screening")
		return cf.ClientProbe{}, nil
	}
	ip, err := m.measurementEntryIP(t.Context(), cfg.FNID, model.CloudflareStatus{})
	if err != nil || ip != saved.IP {
		t.Fatal(ip, err)
	}
	after, _ := m.store.loadEntry(cfg.FNID)
	if after != saved {
		t.Fatal("raw test modified entry")
	}
}

type measurementActiveBridge struct {
	*fakeBridge
	ip string
}

func (b *measurementActiveBridge) CloudflareDestination() string { return b.ip }
func TestRawMeasurementReusesActiveEntry(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	cfg, _ := m.store.Load()
	m.bridge = &measurementActiveBridge{fakeBridge: &fakeBridge{}, ip: "104.27.2.163"}
	m.mu.Lock()
	m.status.Path = "cloudflare"
	m.mu.Unlock()
	m.cfResolver = noEntryDNS{t}
	ip, err := m.measurementEntryIP(t.Context(), cfg.FNID, model.CloudflareStatus{})
	if err != nil || ip != "104.27.2.163" {
		t.Fatal(ip, err)
	}
}
func TestRawMeasurementUsesCurrentNetworkSmartProfile(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	cfg, _ := m.store.Load()
	m.smartSupported = true
	network := m.smartNetwork()
	if err := m.updateSmart(cfg.FNID, func(n *smartNAS) {
		n.Mode = "smart"
		n.Profiles[network] = smartProfile{Network: network, IP: "104.27.2.163"}
	}); err != nil {
		t.Fatal(err)
	}
	m.cfResolver = noEntryDNS{t}
	ip, err := m.measurementEntryIP(t.Context(), cfg.FNID, model.CloudflareStatus{})
	if err != nil || ip != "104.27.2.163" {
		t.Fatal(ip, err)
	}
}
func TestRawMeasurementIPv6FallbackDoesNotRewriteManualEntry(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	cfg, _ := m.store.Load()
	saved := model.CloudflareEntry{IPVersion: "6", IP: "2606:4700::6810:e784", Source: "manual"}
	if err := m.store.saveEntry(cfg.FNID, saved); err != nil {
		t.Fatal(err)
	}
	m.cfResolver = noEntryDNS{t}
	m.cfEntryIPv6 = func(context.Context, string) bool { return false }
	m.cfPublicProbe = func(_ context.Context, ip string) (cf.ClientProbe, error) {
		return cf.ClientProbe{IP: ip, RTT: time.Millisecond}, nil
	}
	ip, err := m.measurementEntryIP(t.Context(), cfg.FNID, model.CloudflareStatus{})
	if err != nil || !cf.IsClientEdgeIP(ip) || strings.Contains(ip, ":") {
		t.Fatal(ip, err)
	}
	after, _ := m.store.loadEntry(cfg.FNID)
	if after != saved {
		t.Fatal("fallback overwrote IPv6 preference")
	}
}
