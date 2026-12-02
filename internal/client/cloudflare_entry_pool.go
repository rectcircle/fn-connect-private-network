package client

import (
	"context"
	"errors"
	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"
)

func (m *Manager) cachedEntryIPs(fn, tunnel, family string) []string {
	snapshot, err := m.probe.Snapshot()
	if err != nil {
		return nil
	}
	reports, err := m.store.loadEntries()
	if err != nil {
		return nil
	}
	r := reports.Reports[fn]
	if r.TunnelID != tunnel || r.NetworkFingerprint == "" || r.NetworkFingerprint != snapshot.Fingerprint() {
		return nil
	}
	tested, err := time.Parse(time.RFC3339, r.TestedAt)
	if err != nil || time.Since(tested) > 24*time.Hour || time.Since(tested) < 0 {
		return nil
	}
	var out []string
	for _, ip := range r.Candidates {
		if cf.IsClientEdgeIP(ip) && (family == "auto" || (family == "6") == strings.Contains(ip, ":")) {
			out = append(out, ip)
		}
	}
	return out
}
func (m *Manager) probeEntryIP(ctx context.Context, host, ip, device string, key []byte) (cf.ClientProbe, error) {
	if m.cfEntryProbe != nil {
		return m.cfEntryProbe(ctx, host, ip, device, key)
	}
	transport, err := cf.Transport(host, ip, physicalEntryDial)
	if err != nil {
		return cf.ClientProbe{}, err
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	headers := (&speedHTTP{device: device, key: key}).headers("GET", "/api/v1/speedtest/download")
	return cf.ProbeClientEntry(ctx, client, "https://"+host, headers, ip, key)
}

// At most three bounded probes at a time. Reporting occurs only in the caller's
// goroutine; cancellation joins workers and does not leave sockets or WS sessions.
func screenEntryPool(ctx context.Context, ips []string, probe func(context.Context, string) (cf.ClientProbe, error), report func(int, int) error) ([]cf.ClientProbe, error) {
	return cf.ScreenClientCandidates(ctx, ips, probe, report)
}
func selectEntryProbes(probes []cf.ClientProbe, current string, limit int) []string {
	return cf.SelectEntryProbes(probes, current, limit)
}
func selectEntryMeasurementIPs(probes []cf.ClientProbe, current string, alternatives int) []string {
	return cf.SelectEntryMeasurementIPs(probes, current, alternatives)
}

// The candidate IP is pinned while TLS authenticates the public speed host.
func (m *Manager) probePublicEntry(ctx context.Context, ip string) (cf.ClientProbe, error) {
	if m.cfPublicProbe != nil {
		return m.cfPublicProbe(ctx, ip)
	}
	started := time.Now()
	if err := cf.HTTPSReachable(ctx, cf.PublicSpeedHost, ip, physicalEntryDial); err != nil {
		return cf.ClientProbe{}, err
	}
	out := cf.ClientProbe{IP: ip, RTT: time.Since(started)}

	return out, nil
}

func (m *Manager) refreshPublicEntries(ctx context.Context, family string) (CloudflareEntryStatus, error) {
	cfg, err := m.store.Load()
	if err != nil {
		return CloudflareEntryStatus{}, err
	}
	if cfg == nil {
		return CloudflareEntryStatus{}, errors.New("请先登录 NAS")
	}
	settings, err := m.store.loadEntry(cfg.FNID)
	if err != nil {
		return CloudflareEntryStatus{}, err
	}
	if family == "" {
		family = settings.IPVersion
	}
	if family != "4" && family != "6" && family != "auto" {
		return CloudflareEntryStatus{}, errors.New("invalid entry IP version")
	}
	settings.IPVersion = family
	ctx, stop := m.watchEntryIdentity(ctx, cfg.FNID)
	defer stop()
	snapshot, err := m.probe.Snapshot()
	if err != nil {
		return CloudflareEntryStatus{}, err
	}
	pool := cf.ClientCandidatePool(settings.IP, nil, m.cachedEntryIPs(cfg.FNID, "", "auto"), true, publicEntryPoolSize)
	probes, err := m.screenPublicEntries(ctx, pool, func(int, int) error { return nil })
	if err != nil {
		return CloudflareEntryStatus{}, err
	}
	out := CloudflareEntryStatus{FNID: cfg.FNID, Settings: settings, NetworkFingerprint: snapshot.Fingerprint(),
		Stage: "ready", TestedAt: time.Now().UTC().Format(time.RFC3339), Locations: map[string]string{}}
	all := selectEntryProbes(probes, settings.IP, 24)
	ipv6 := slices.ContainsFunc(all, func(ip string) bool { return strings.Contains(ip, ":") })
	out.IPv6Available = &ipv6
	for _, probe := range probes {
		if probe.Location != "" {
			out.Locations[probe.IP] = probe.Location
		}
	}
	out.Candidates = all
	if err = m.store.saveEntryReport(cfg.FNID, out); err != nil {
		return out, err
	}
	out.Candidates = slices.DeleteFunc(slices.Clone(all), func(ip string) bool {
		return family != "auto" && (family == "6") != strings.Contains(ip, ":")
	})
	if len(out.Candidates) == 0 {
		out.Message = "没有找到可用入口，请刷新重试"
	}
	return out, nil
}

const publicEntryPoolSize = cf.EntryCandidatePoolSize

func (m *Manager) screenPublicEntries(ctx context.Context, pool []string, report func(int, int) error) ([]cf.ClientProbe, error) {
	return cf.ScreenPublicCandidates(ctx, pool, m.probePublicEntry, report)
}

// Public CF measurements must use the same native physical-socket adapter as
// normal relay/control traffic (Android/HarmonyOS protect and network binding).
func physicalEntryDial(ctx context.Context, network, address string) (net.Conn, error) {
	transport := &http.Transport{}
	configurePlatformTransport(transport)
	if transport.DialContext != nil {
		return transport.DialContext(ctx, network, address)
	}
	return (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext(ctx, network, address)
}
