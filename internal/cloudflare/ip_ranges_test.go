package cloudflare

import (
	"net/netip"
	"slices"
	"strings"
	"testing"
)

func TestClientPoolStaysWithinOfficialRangesAndBudget(t *testing.T) {
	for _, six := range []bool{false, true} {
		pool := ClientCandidatePool("104.27.2.163", []string{"104.16.230.132", "127.0.0.1", "192.168.1.2"}, []string{"188.114.99.67"}, six, 24)
		if len(pool) != 24 || pool[0] != "104.27.2.163" || !slices.Contains(pool, "188.114.99.67") {
			t.Fatal(pool)
		}
		seen := map[string]bool{}
		has6 := false
		for _, ip := range pool {
			if !IsClientEdgeIP(ip) || seen[ip] || !netip.MustParseAddr(ip).IsGlobalUnicast() {
				t.Fatal(ip, pool)
			}
			seen[ip] = true
			has6 = has6 || strings.Contains(ip, ":")
		}
		if has6 != six {
			t.Fatal("IPv6 not gated", pool)
		}
	}
	for _, bad := range []string{"1.1.1.1", "127.0.0.1", "10.0.0.1", "::ffff:104.16.1.1", "fe80::1", "104.32.0.1"} {
		if IsClientEdgeIP(bad) {
			t.Fatal("unexpected candidate range", bad)
		}
	}
	// The narrower 2021 ranges intentionally exclude 104.28/14, unlike old ip.txt files.
	if IsClientEdgeIP("104.28.0.1") {
		t.Fatal("obsolete /12 range included")
	}
	if len(ClientCandidatePool("", nil, nil, false, 0)) != 0 {
		t.Fatal("zero budget ignored")
	}
}
