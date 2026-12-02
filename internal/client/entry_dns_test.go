package client

import (
	"context"
	"net/netip"
	"os"
	"strings"
	"testing"

	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

type dnsModeResolver struct {
	calls int
	host  string
}

func (r *dnsModeResolver) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	r.calls++
	r.host = host
	return []netip.Addr{netip.MustParseAddr("104.16.230.132")}, nil
}
func TestDNSModeResolvesWithoutOptimizationAndPreservesManualEntry(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	m.smartSupported = true
	cfg, _ := m.store.Load()
	before, _ := m.store.loadEntry(cfg.FNID)
	resolver := &dnsModeResolver{}
	m.cfResolver = resolver
	m.cfPublicProbe = func(context.Context, string) (cf.ClientProbe, error) {
		t.Error("DNS mode ran public screening")
		return cf.ClientProbe{}, nil
	}
	v, err := m.SetEntrySelection(t.Context(), cfg.FNID, "dns")
	if err != nil || v.Mode != "dns" || v.Index != 4 || v.Editable || v.Smart {
		t.Fatal(v, err)
	}
	for range 2 {
		ctx, err := m.cloudflareDestination(t.Context(), cfg.FNID, "wss://example.trycloudflare.com/relay/v1/wireguard")
		if err != nil {
			t.Fatal(err)
		}
		if got := ctx.Value(cloudflareDestinationKey{}).(*cfDialSelection).ips; len(got) != 1 || got[0] != "104.16.230.132" {
			t.Fatal(got)
		}
	}
	if resolver.calls != 2 || resolver.host != "example.trycloudflare.com" {
		t.Fatal(resolver)
	}
	after, _ := m.store.loadEntry(cfg.FNID)
	if after != before {
		t.Fatal("DNS mode replaced manual entry")
	}
	if _, err = m.MeasurementPreview(t.Context(), MeasurementPreviewRequest{Kind: "entry"}); err == nil {
		t.Fatal("DNS mode unexpectedly allowed optimization")
	}
	if _, err = m.SetEntrySelection(t.Context(), cfg.FNID, "manual"); err != nil {
		t.Fatal(err)
	}
}

func TestDNSModeDoesNotRewriteOldSchemaAndCanReturnToSmart(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	m.smartSupported = true
	cfg, _ := m.store.Load()
	if _, err := m.EntrySelection(t.Context()); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(m.smartPath())
	if _, err := m.SetEntrySelection(t.Context(), cfg.FNID, "dns"); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(m.smartPath())
	if string(before) != string(after) {
		t.Fatal("DNS mode rewrote smart schema 1")
	}
	if _, err := m.SetEntrySelection(t.Context(), cfg.FNID, "performance"); err != nil {
		t.Fatal(err)
	}
	mode, err := m.smartMode(cfg.FNID)
	if err != nil || mode != "smart" {
		t.Fatal(mode, err)
	}
	if err := os.WriteFile(m.dnsEntryPath(), []byte(`{"version":99,"nas":{}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetEntrySelection(t.Context(), cfg.FNID, "dns"); err == nil {
		t.Fatal("unknown DNS schema accepted")
	}
	data, _ := os.ReadFile(m.dnsEntryPath())
	if string(data) != `{"version":99,"nas":{}}` {
		t.Fatal("unknown schema overwritten")
	}
}

func TestCloudflareDiagnosticsReadCurrentChannelWithoutProbing(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	m.smartSupported = true
	cfg, _ := m.store.Load()
	if err := m.persistSmartMode(cfg.FNID, "dns"); err != nil {
		t.Fatal(err)
	}
	m.cfResolver = noEntryDNS{t}
	m.cfPublicProbe = func(context.Context, string) (cf.ClientProbe, error) {
		t.Fatal("diagnostics probed network")
		return cf.ClientProbe{}, nil
	}
	m.bridge = &measurementActiveBridge{fakeBridge: &fakeBridge{}, ip: "104.16.230.132"}
	lines := m.cloudflareDiagnosticLines(cfg.FNID, model.ClientStatus{Path: "cloudflare"})
	text := strings.Join(lines, "\n")
	if !strings.Contains(text, "DNS 解析") || !strings.Contains(text, "104.16.230.132") || !strings.Contains(text, "WSS") {
		t.Fatal(text)
	}
	if lines := m.cloudflareDiagnosticLines(cfg.FNID, model.ClientStatus{Path: "local"}); len(lines) != 0 {
		t.Fatal(lines)
	}
}
