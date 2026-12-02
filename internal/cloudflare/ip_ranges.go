package cloudflare

import (
	"crypto/rand"
	mathrand "math/rand/v2"
	"net/netip"
	"strings"
)

// Official proxy ranges, verified 2026-11-18. Update with a product release.
// Sources: https://www.cloudflare.com/ips-v4/ and /ips-v6/ .
// These are candidate ranges, not a list of guaranteed Tunnel endpoints.
const clientIPv4CIDRs = `173.245.48.0/20
103.21.244.0/22
103.22.200.0/22
103.31.4.0/22
141.101.64.0/18
108.162.192.0/18
190.93.240.0/20
188.114.96.0/20
197.234.240.0/22
198.41.128.0/17
162.158.0.0/15
104.16.0.0/13
104.24.0.0/14
172.64.0.0/13
131.0.72.0/22`
const clientIPv6CIDRs = `2400:cb00::/32
2606:4700::/32
2803:f800::/32
2405:b500::/32
2405:8100::/32
2a06:98c0::/29
2c0f:f248::/32`

var clientIPv4Ranges = parseClientRanges(clientIPv4CIDRs)
var clientIPv6Ranges = parseClientRanges(clientIPv6CIDRs)

func parseClientRanges(text string) []netip.Prefix {
	var out []netip.Prefix
	for _, s := range strings.Fields(text) {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}
func IsClientEdgeIP(value string) bool {
	ip, err := netip.ParseAddr(value)
	if err != nil || ip.Is4In6() || ip.Zone() != "" {
		return false
	}
	ranges := clientIPv6Ranges
	if ip.Is4() {
		ranges = clientIPv4Ranges
	}
	for _, p := range ranges {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}
func randomClientIP(p netip.Prefix) string {
	b := p.Masked().Addr().AsSlice()
	random := make([]byte, len(b))
	if _, err := rand.Read(random); err != nil {
		return ""
	}
	for bit := p.Bits(); bit < len(b)*8; bit++ {
		mask := byte(1 << uint(7-bit%8))
		b[bit/8] = (b[bit/8] &^ mask) | (random[bit/8] & mask)
	}
	ip, _ := netip.AddrFromSlice(b)
	return ip.String()
}

// Spread samples over ranges; cap preferred entries so history cannot consume
// the whole discovery budget. Each invocation refreshes random addresses.
func ClientCandidatePool(current string, dns, history []string, ipv6 bool, limit int) []string {
	var out []string
	seen := map[string]bool{}
	add := func(ip string) {
		a, e := netip.ParseAddr(ip)
		if e == nil && IsClientEdgeIP(ip) && (ipv6 || a.Is4()) && !seen[ip] && len(out) < limit {
			seen[ip] = true
			out = append(out, ip)
		}
	}
	add(current)
	if ipv6 {
		add("2606:4700::6810:e684")
		add("2606:4700::6810:e784")
	}
	for _, list := range [][]string{dns, history} {
		for _, ip := range list {
			if len(out) >= min(limit, 6) {
				break
			}
			add(ip)
		}
	}
	v4 := append([]netip.Prefix(nil), clientIPv4Ranges...)
	v6 := append([]netip.Prefix(nil), clientIPv6Ranges...)
	mathrand.Shuffle(len(v4), func(i, j int) { v4[i], v4[j] = v4[j], v4[i] })
	mathrand.Shuffle(len(v6), func(i, j int) { v6[i], v6[j] = v6[j], v6[i] })
	subnets := map[netip.Prefix]bool{}
	for _, value := range out {
		ip, _ := netip.ParseAddr(value)
		if ip.Is4() {
			subnets[netip.PrefixFrom(ip, 24).Masked()] = true
		}
	}
	for i := 0; len(out) < limit && i < limit*6; i++ {
		value := randomClientIP(v4[i%len(v4)])
		ip, _ := netip.ParseAddr(value)
		if ip.Is4() {
			subnet := netip.PrefixFrom(ip, 24).Masked()
			if !subnets[subnet] {
				add(value)
				subnets[subnet] = true
			}
		}
		if ipv6 {
			add(randomClientIP(v6[i%len(v6)]))
		}
	}
	return out
}
