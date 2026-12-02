package androidvpn

import (
	"net/netip"
	"slices"
	"strconv"
	"strings"
)

// A coarse cache hint, not proof of Wi-Fi identity. No permission escalation or
// runtime Network handle/DNS/temporary IPv6 prefix belongs in this key. Reused
// entries still pass normal authenticated WSS/WG connection validation.
func entryNetworkIdentity(transports, gateways []string, prefixes []netip.Prefix, subscriptionID *int) string {
	if len(transports) == 0 {
		return ""
	} // Older paired adapters retain their original behavior.
	if slices.Contains(transports, "cellular") {
		if subscriptionID != nil && *subscriptionID >= 0 {
			return "android-cellular-subscription-v1:" + strconv.Itoa(*subscriptionID)
		}
		return "android-cellular-v1"
	}
	values := []string{"android-entry-v1"}
	for _, t := range transports {
		values = append(values, "transport:"+t)
	}
	ipv4 := false
	for _, p := range prefixes {
		if p.Addr().Is4() {
			ipv4 = true
			values = append(values, "prefix:"+p.Masked().String())
		}
	}
	for _, g := range gateways {
		a, err := netip.ParseAddr(g)
		if err != nil || a.IsUnspecified() {
			continue
		}
		if ipv4 && !a.Is4() {
			continue
		}
		values = append(values, "gateway:"+a.String())
	}
	slices.Sort(values)
	values = slices.Compact(values)
	return strings.Join(values, "\n")
}
