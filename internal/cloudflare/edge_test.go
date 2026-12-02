package cloudflare

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"testing"
)

type testResolver struct {
	ips []netip.Addr
	err error
}

func (r testResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return r.ips, r.err
}
func TestCandidatesOnlyUsePublicDNSAddressesOfSelectedFamily(t *testing.T) {
	r := testResolver{ips: []netip.Addr{netip.MustParseAddr("104.16.231.132"), netip.MustParseAddr("104.16.231.132"), netip.MustParseAddr("192.168.1.1"), netip.MustParseAddr("::1"), netip.MustParseAddr("2606:4700::1")}}
	ips, err := Candidates(t.Context(), r, "nas.trycloudflare.com", "4")
	if err != nil || len(ips) != 1 || ips[0] != "104.16.231.132" {
		t.Fatal(ips, err)
	}
	if _, err = Candidates(t.Context(), testResolver{err: errors.New("DNS failed")}, "nas.trycloudflare.com", "4"); err == nil {
		t.Fatal("DNS failure hidden")
	}
}

func TestPinnedTransportUsesPhysicalDialWithoutChangingHostValidation(t *testing.T) {
	var address string
	sentinel := errors.New("physical adapter")
	transport, err := Transport("speed.cloudflare.com", "104.16.1.1", func(_ context.Context, _ string, target string) (net.Conn, error) {
		address = target
		return nil, sentinel
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = transport.DialContext(t.Context(), "tcp", "speed.cloudflare.com:443"); !errors.Is(err, sentinel) || address != "104.16.1.1:443" {
		t.Fatal(address, err)
	}
	address = ""
	if _, err = transport.DialContext(t.Context(), "tcp", "other.example:443"); err == nil || address != "" {
		t.Fatal("host pin bypassed", address, err)
	}
}
