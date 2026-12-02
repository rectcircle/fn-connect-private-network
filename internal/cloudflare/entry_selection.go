package cloudflare

import (
	"net/netip"
	"slices"
	"sort"
	"strings"
)

const EntryCandidatePoolSize = 200

func SelectEntryProbes(probes []ClientProbe, current string, limit int) []string {
	probes = slices.Clone(probes)
	sort.SliceStable(probes, func(i, j int) bool {
		if probes[i].RTT == probes[j].RTT {
			return probes[i].IP < probes[j].IP
		}
		return probes[i].RTT < probes[j].RTT
	})
	var out []string
	seenIP := map[string]bool{}
	seenLocation := map[string]bool{}
	seenFamily := map[bool]bool{}
	seenNetwork := map[string]bool{}
	network := func(ip string) string {
		a, e := netip.ParseAddr(ip)
		if e != nil {
			return ip
		}
		bits := 32
		if a.Is4() {
			bits = 16
		}
		return netip.PrefixFrom(a, bits).Masked().String()
	}
	add := func(p ClientProbe) {
		if len(out) < limit && !seenIP[p.IP] {
			out = append(out, p.IP)
			seenIP[p.IP] = true
			seenNetwork[network(p.IP)] = true
			if p.Location != "" {
				seenLocation[p.Location] = true
			}
			seenFamily[strings.Contains(p.IP, ":")] = true
		}
	}
	for _, p := range probes {
		if p.IP == current {
			add(p)
		}
	}
	for _, p := range probes {
		if !seenFamily[strings.Contains(p.IP, ":")] {
			add(p)
		}
	}
	for _, p := range probes {
		if p.Location != "" && !seenLocation[p.Location] {
			add(p)
		}
	}
	for _, p := range probes {
		if !seenNetwork[network(p.IP)] {
			add(p)
		}
	}
	for _, p := range probes {
		add(p)
	}
	return out
}

// Select six alternatives independently of the incumbent. Always measure the
// incumbent first, even when its screening probe failed: its old score is stale.
func SelectEntryMeasurementIPs(probes []ClientProbe, current string, alternatives int) []string {
	others := make([]ClientProbe, 0, len(probes))
	for _, probe := range probes {
		if probe.IP != current {
			others = append(others, probe)
		}
	}
	selected := SelectEntryProbes(others, "", alternatives)
	if IsClientEdgeIP(current) {
		selected = append([]string{current}, selected...)
	}
	return selected
}
