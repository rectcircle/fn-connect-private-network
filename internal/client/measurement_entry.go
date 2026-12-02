package client

import (
	"context"
	"errors"
	"slices"
	"strings"

	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

// Reuse the effective entry without DNS membership checks, reconnection or a
// second throughput test. The HTTP request still authenticates the NAS proof.
func (m *Manager) measurementEntryIP(ctx context.Context, fn string, tunnel model.CloudflareStatus) (string, error) {
	if m.Status().Path == "cloudflare" {
		if b, ok := m.bridge.(interface{ CloudflareDestination() string }); ok {
			if ip := b.CloudflareDestination(); cf.IsClientEdgeIP(ip) {
				return ip, nil
			}
		}
	}
	entry, err := m.store.loadEntry(fn)
	if err != nil {
		return "", err
	}
	family, ip := entry.IPVersion, entry.IP
	var candidates []string
	if m.smartSupported {
		mode, e := m.smartMode(fn)
		if e != nil {
			return "", e
		}
		if mode == "dns" {
			chosen, err := m.dnsDestination(ctx, tunnel.RelayURL)
			if err != nil {
				return "", err
			}
			return chosen.Value(cloudflareDestinationKey{}).(*cfDialSelection).ips[0], nil
		}
		if mode == "smart" {
			profile, e := m.smartProfile(fn, m.smartNetwork())
			if e != nil {
				return "", e
			}
			family = "auto"
			ip = profile.IP
			candidates = profile.Candidates
		}
	}
	if ip != "" && !cf.IsClientEdgeIP(ip) {
		return "", errors.New("Cloudflare 入口不在官方地址范围内，请重新选择")
	}
	ipv6 := false
	if family == "6" || strings.Contains(ip, ":") {
		ipv6 = m.entryIPv6Available(ctx, "")
		if !ipv6 {
			family = "4"
			ip = ""
		}
	}
	if ip != "" {
		return ip, nil
	}
	candidates = append(candidates, m.cachedEntryIPs(fn, "", family)...)
	candidates = append(candidates, m.cachedEntryIPs(fn, tunnel.InstanceID, family)...)
	for _, value := range candidates {
		if cf.IsClientEdgeIP(value) && (family == "auto" || ((family == "6") == strings.Contains(value, ":"))) {
			if !strings.Contains(value, ":") || m.entryIPv6Available(ctx, "") {
				return value, nil
			}
		}
	}
	// No entry exists yet: bounded TLS screening only, no upload/download score
	// run and no change to the user's saved entry or active connection.
	if family == "auto" {
		ipv6 = m.entryIPv6Available(ctx, "")
	}
	pool := cf.ClientCandidatePool("", nil, nil, ipv6, 8)
	pool = slices.DeleteFunc(pool, func(value string) bool { return family != "auto" && ((family == "6") != strings.Contains(value, ":")) })
	probes, err := m.screenPublicEntries(ctx, pool, func(int, int) error { return nil })
	if err != nil {
		return "", err
	}
	ips := selectEntryProbes(probes, "", 1)
	if len(ips) == 0 {
		return "", errors.New("没有找到可用的 Cloudflare 入口，请先配置入口后重试")
	}
	return ips[0], nil
}
