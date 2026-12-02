package androidvpn

import (
	"encoding/json"
	"net/netip"
	"testing"
)

func TestEntryIdentitySurvivesIPv6AndOrderingChanges(t *testing.T) {
	a := []netip.Prefix{netip.MustParsePrefix("192.168.1.2/24"), netip.MustParsePrefix("2001:db8:1::1/64")}
	b := []netip.Prefix{netip.MustParsePrefix("2001:db8:2::5/64"), netip.MustParsePrefix("192.168.1.9/24")}
	x := entryNetworkIdentity([]string{"wifi"}, []string{"192.168.1.1", "fe80::1"}, a, nil)
	if x != entryNetworkIdentity([]string{"wifi", "wifi"}, []string{"fe80::2", "192.168.1.1"}, b, nil) {
		t.Fatal("temporary IPv6/DHCP/order changed cache identity")
	}
	if x == entryNetworkIdentity([]string{"wifi"}, []string{"192.168.1.254"}, b, nil) {
		t.Fatal("gateway change ignored")
	}
	if x == entryNetworkIdentity([]string{"cellular"}, []string{"192.168.1.1"}, b, nil) {
		t.Fatal("transport change ignored")
	}
	if entryNetworkIdentity(nil, nil, a, nil) != "" {
		t.Fatal("old adapter compatibility changed")
	}
}

type identitySnapshotSystem struct{ raw string }

func (s identitySnapshotSystem) Call(_ string, _ any, result any) error {
	return json.Unmarshal([]byte(s.raw), result)
}
func TestSnapshotSeparatesRuntimeNetworkFromEntryCache(t *testing.T) {
	a, err := (&Network{System: identitySnapshotSystem{`{"name":"wlan0","index":4,"identity":"101:gateway:dns-A","transports":["wifi"],"gateways":["192.168.1.1"],"prefixes":["192.168.1.2/24","2001:db8:1::1/64"],"addresses":["192.168.1.2"]}`}}).Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	b, err := (&Network{System: identitySnapshotSystem{`{"name":"wlan0","index":7,"identity":"202:gateway:dns-B","transports":["wifi"],"gateways":["192.168.1.1"],"prefixes":["2001:db8:2::1/64","192.168.1.8/24"],"addresses":["192.168.1.8"]}`}}).Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if a.EntryIdentity == "" || a.EntryIdentity != b.EntryIdentity {
		t.Fatal("reconnection lost entry cache", a.EntryIdentity, b.EntryIdentity)
	}
	if a.Fingerprint() == b.Fingerprint() {
		t.Fatal("runtime network change was hidden")
	}
}

func TestCellularEntryIdentityUsesSubscription(t *testing.T) {
	a, b := 1, 2
	transports := []string{"cellular"}
	first := entryNetworkIdentity(transports, []string{"10.1.1.1"}, nil, &a)
	if first != entryNetworkIdentity(transports, []string{"10.2.1.1"}, nil, &a) ||
		first == entryNetworkIdentity(transports, nil, nil, &b) {
		t.Fatal("cellular cache did not follow the subscription")
	}
}
