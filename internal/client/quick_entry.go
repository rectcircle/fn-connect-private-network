package client

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

type pendingEntryMeasurement struct {
	fn, network, ip string
}

type entryRegion struct {
	network string
	area    cf.Area
	expires time.Time
}

func (m *Manager) entryTrace(ctx context.Context, ip string) (cf.Area, error) {
	if m.cfEntryTrace != nil {
		return m.cfEntryTrace(ctx, ip)
	}
	return cf.TraceArea(ctx, cf.PublicSpeedHost, ip, physicalEntryDial)
}

func (m *Manager) referenceArea(ctx context.Context, network string) cf.Area {
	m.smartMu.Lock()
	cached := m.entryRegion
	m.smartMu.Unlock()
	if network != "" && cached.network == network && time.Now().Before(cached.expires) {
		return cached.area
	}
	area, err := m.entryTrace(ctx, "")
	if err == nil && (area.Colo != "" || area.Country != "") && network != "" {
		m.smartMu.Lock()
		m.entryRegion = entryRegion{network: network, area: area, expires: time.Now().Add(30 * time.Minute)}
		m.smartMu.Unlock()
	}
	return area
}

// Screening uses the same per-candidate limit as full measurements.
func (m *Manager) quickSmartEntries(ctx context.Context, network, relay, preferredColo, family string, exclude []string) (CloudflareEntryStatus, error) {
	out := CloudflareEntryStatus{Outcome: "inconclusive", Locations: map[string]string{}}
	metered := m.cellularEnabled()
	pool := cf.ClientCandidatePool("", nil, nil, family != "4", publicEntryPoolSize)
	pool = slices.DeleteFunc(pool, func(ip string) bool {
		return slices.Contains(exclude, ip) || family == "6" && !strings.Contains(ip, ":")
	})
	start := time.Now()
	referenceCtx, stop := context.WithTimeout(ctx, 2*time.Second)
	defer stop()
	reference := make(chan cf.Area, 1)
	go func() { reference <- m.referenceArea(referenceCtx, network) }()

	checked := 0
	type observation struct {
		rtt     time.Duration
		outcome string
	}
	var observations sync.Map
	probes, err := cf.ScreenPublicCandidates(ctx, pool, func(ctx context.Context, ip string) (cf.ClientProbe, error) {
		probe, err := m.probePublicEntry(ctx, ip)
		outcome := "available"
		switch {
		case errors.Is(err, context.Canceled):
			outcome = "canceled"
		case errors.Is(err, context.DeadlineExceeded):
			outcome = "timeout"
		case err != nil:
			outcome = "failed"
		}
		observations.Store(ip, observation{probe.RTT, outcome})
		return probe, err
	}, func(n, available int) error {
		checked = n
		m.setSmartState(fmt.Sprintf("正在快速筛选入口 · 已检查 %d/%d · 可用 %d", checked, len(pool), available))
		return nil
	})
	var shortlist []string
	relayRTTs := map[string]time.Duration{}
	var area cf.Area
	defer func() {
		for _, ip := range pool {
			observed := observation{outcome: "not_attempted"}
			if result, ok := observations.Load(ip); ok {
				observed = result.(observation)
			}
			colo := out.Locations[ip]
			rank := slices.Index(out.Candidates, ip) + 1
			m.logger.Info("quick entry candidate screened",
				"screen_id", start.UnixNano(), "candidate_ip", ip, "probe_outcome", observed.outcome,
				"rtt_ms", observed.rtt.Milliseconds(), "wss_shortlisted", slices.Contains(shortlist, ip),
				"wss_rtt_ms", relayRTTs[ip].Milliseconds(), "candidate_colo", colo, "candidate_country", cf.ColoCountry(colo),
				"candidate_rank", rank)
		}
	}()
	if ctx.Err() != nil {
		return out, ctx.Err()
	}
	if err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return out, err
	}
	if len(probes) == 0 {
		m.logger.Warn("quick entry screening found no candidates", "metered", metered,
			"screen_id", start.UnixNano(), "candidate_count", len(pool), "attempts", checked, "elapsed_ms", time.Since(start).Milliseconds())
		return out, errors.New("快速筛选未找到可用入口，请重试")
	}

	shortlist = cf.SelectEntryProbes(probes, "", 4)
	for _, p := range probes {
		if p.Location != "" {
			out.Locations[p.IP] = p.Location
		}
	}
	geo, finishGeo := context.WithTimeout(ctx, 2*time.Second)
	defer finishGeo()
	locations := make(chan cf.ClientProbe, len(shortlist))
	for _, ip := range shortlist {
		go func(ip string) {
			locations <- m.probeQuickRelay(geo, relay, ip)
		}(ip)
	}
	for remaining := len(shortlist); remaining > 0; {
		select {
		case area = <-reference:
			reference = nil
		case result := <-locations:
			remaining--
			if result.RTT > 0 {
				relayRTTs[result.IP] = result.RTT
			}
			if result.Location != "" {
				out.Locations[result.IP] = result.Location
			}
		case <-geo.Done():
			remaining = 0
		}
	}
	if reference != nil {
		select {
		case area = <-reference:
		case <-referenceCtx.Done():
			select {
			case area = <-reference:
			default:
			}
		}
	}
	if ctx.Err() != nil {
		return out, ctx.Err()
	}
	// Compare actual handshake latencies among verified candidates.
	var verified, fallback []cf.ClientProbe
	for _, probe := range probes {
		if rtt := relayRTTs[probe.IP]; rtt > 0 {
			probe.RTT = rtt
			verified = append(verified, probe)
		} else {
			fallback = append(fallback, probe)
		}
	}
	preferIPv4 := !m.measurementActive.Load()
	out.Candidates = quickDialOrder(verified, fallback, out.Locations, area, preferredColo, preferIPv4)
	ipv6Available := 0
	for _, probe := range probes {
		if strings.Contains(probe.IP, ":") {
			ipv6Available++
		}
	}
	preferredIP := out.Candidates[0]
	m.logger.Info("quick entry screening finished", "metered", metered, "candidate_count", len(pool), "attempts", checked,
		"available_count", len(probes), "ipv4_available", len(probes)-ipv6Available, "ipv6_available", ipv6Available,
		"screen_id", start.UnixNano(), "source_country", area.Country, "reference_colo", area.Colo, "preferred_ip", preferredIP, "selected_colo", out.Locations[preferredIP], "elapsed_ms", time.Since(start).Milliseconds())
	return out, nil
}

func (m *Manager) probeQuickRelay(ctx context.Context, relay, ip string) cf.ClientProbe {
	if m.cfQuickRelayProbe != nil {
		return m.cfQuickRelayProbe(ctx, relay, ip)
	}
	out := cf.ClientProbe{IP: ip}
	if model.ValidateCloudflareRelayURL(relay) != nil {
		return out
	}
	target, err := url.Parse(relay)
	if err != nil {
		return out
	}
	selection := &cfDialSelection{ips: []string{ip}}
	ctx = withSmartDestination(ctx, selection)
	started := time.Now()
	conn, err := dialRelayOnce(ctx, target, nil)
	if err == nil {
		out.RTT, out.Location = time.Since(started), selection.colo
		conn.CloseNow()
	}
	return out
}

func quickDialOrder(verified, fallback []cf.ClientProbe, locations map[string]string, area cf.Area, preferred string, preferIPv4 bool) []string {
	ranked := append(rankQuickEntries(verified, locations, area, preferred),
		rankQuickEntries(fallback, nil, cf.Area{}, "")...)
	if preferIPv4 {
		slices.SortStableFunc(ranked, func(a, b string) int {
			switch {
			case strings.Contains(a, ":") == strings.Contains(b, ":"):
				return 0
			case strings.Contains(a, ":"):
				return 1
			default:
				return -1
			}
		})
	}
	return limitQuickCandidates(ranked, 24)
}

func rankQuickEntries(probes []cf.ClientProbe, locations map[string]string, area cf.Area, preferred string) []string {
	if len(probes) == 0 {
		return nil
	}
	slices.SortFunc(probes, func(a, b cf.ClientProbe) int {
		if a.RTT == b.RTT {
			return strings.Compare(a.IP, b.IP)
		}
		if a.RTT < b.RTT {
			return -1
		}
		return 1
	})
	threshold := probes[0].RTT + max(30*time.Millisecond, probes[0].RTT/4)
	competitive := 0
	for competitive < len(probes) && probes[competitive].RTT <= threshold {
		competitive++
	}
	slices.SortStableFunc(probes[:competitive], func(a, b cf.ClientProbe) int {
		ca, cb := locations[a.IP], locations[b.IP]
		if preferred != "" && (ca == preferred) != (cb == preferred) {
			if ca == preferred {
				return -1
			}
			return 1
		}
		regionRank := func(colo string) int {
			if area.Country == "" || colo == "" {
				return 2
			}
			country := cf.ColoCountry(colo)
			if country == area.Country {
				return 0
			}
			if area.Country == "CN" && (country == "SG" || country == "HK" || country == "JP" ||
				country == "KR" || country == "TW" || country == "MO") {
				return 1
			}
			return 2
		}
		if a, b := regionRank(ca), regionRank(cb); a != b {
			return a - b
		}
		return 0
	})
	ips := make([]string, 0, len(probes))
	for _, p := range probes {
		ips = append(ips, p.IP)
	}
	return ips
}

// Keep an alternate address family inside the bounded dial list when possible.
func limitQuickCandidates(ips []string, limit int) []string {
	if len(ips) <= limit {
		return ips
	}
	firstFamilyIPv6 := strings.Contains(ips[0], ":")
	otherFamily := slices.IndexFunc(ips, func(ip string) bool {
		return strings.Contains(ip, ":") != firstFamilyIPv6
	})
	if otherFamily >= limit {
		return append(slices.Clone(ips[:limit-1]), ips[otherFamily])
	}
	return ips[:limit]
}

// WSS can fail before WireGuard sees a packet, or WSS can open and the
// downstream handshake still fail. Keep the remaining candidates in both cases.
func (m *Manager) connectCloudflareCandidates(ctx context.Context, config LocalConfig, snapshot NetworkSnapshot, key string, allowedIPs []string, status model.CloudflareStatus) error {
	identity := status.InstanceID + ":" + status.RelayURL + ":"
	selection, _ := ctx.Value(cloudflareDestinationKey{}).(*cfDialSelection)
	_, smart := ctx.Value(sharedRelayDialKey{}).(sharedRelayDial)
	if selection == nil || !smart && selection.quick == nil {
		return m.establishRelayPath(ctx, config, snapshot, key, allowedIPs, status.RelayURL, "cloudflare", identity+relayDestination(ctx), false)
	}
	tried := selection.ips
	var err error
	for {
		err = m.establishRelayPath(ctx, config, snapshot, key, allowedIPs, status.RelayURL, "cloudflare", identity+relayDestination(ctx), false)
		if err == nil {
			m.recordConnectedEntry(ctx, config.FNID, selection, smart)
			return nil
		}
		if ctx.Err() != nil || isAdmissionFailure(err) {
			return err
		}

		actual := actualRelayDestination(ctx)
		if index := slices.Index(selection.ips, actual); index >= 0 && index+1 < len(selection.ips) {
			selection = &cfDialSelection{ips: selection.ips[index+1:], network: selection.network, quick: selection.quick}
			ctx = context.WithValue(ctx, cloudflareDestinationKey{}, selection)
			continue
		}
		if !smart || selection.quick != nil || m.smartNetwork() != selection.network {
			return err
		}

		profile, profileErr := m.smartProfile(config.FNID, selection.network)
		if profileErr != nil {
			return errors.Join(err, profileErr)
		}
		m.logger.Info("cached entry connection failed; screening again", "network_tag", entryNetworkTag(selection.network))
		next, quickErr := m.prepareQuickEntry(ctx, selection.network, status.RelayURL, profile.Locations[profile.IP], "auto", tried, true)
		if quickErr != nil {
			return errors.Join(err, quickErr)
		}
		ctx = next
		selection = ctx.Value(cloudflareDestinationKey{}).(*cfDialSelection)
	}
}

func (m *Manager) recordConnectedEntry(ctx context.Context, fn string, selection *cfDialSelection, smart bool) {
	if ctx.Err() != nil {
		return
	}
	selection.mu.Lock()
	actual, colo := selection.actual, selection.colo
	selection.mu.Unlock()
	if smart {
		current := m.smartNetwork()
		if selection.network == "" || current != selection.network {
			m.logger.Info("entry network cache write skipped",
				"network_tag", entryNetworkTag(selection.network), "current_network_tag", entryNetworkTag(current),
				"entry_observed", actual != "")
			return
		}
	}
	metered := m.cellularEnabled()
	if actual != "" {
		family := "IPv4"
		if strings.Contains(actual, ":") {
			family = "IPv6"
		}
		m.logger.Info("Cloudflare entry connected", "entry_ip", actual, "address_family", family, "entry_colo", colo, "metered", metered)
		var err error
		switch {
		case smart && selection.quick != nil:
			if colo != "" {
				selection.quick.Locations[actual] = colo
			}
			err = m.saveSmartProfile(fn, selection.network, actual, *selection.quick, false)
			if err == nil {
				reason, outcome := "新网络首次连接", "已连接，待优化"
				if metered {
					reason, outcome = "节省流量首次连接", "已选择可用入口"
				}
				m.smartRecord(fn, reason, "", actual, outcome, *selection.quick)
			}
		case smart:
			err = m.updateSmart(fn, func(n *smartNAS) {
				p := n.Profiles[selection.network]
				if p.IP != actual {
					if p.PreferredIP == "" && p.Optimized != "" {
						p.PreferredIP = p.IP
					}
					p.IP = actual
					p.Optimized = ""
				}
				if colo != "" {
					if p.Locations == nil {
						p.Locations = map[string]string{}
					}
					p.Locations[actual] = colo
				}
				p.LastUsed = time.Now().UTC().Format(time.RFC3339)
				n.Profiles[selection.network] = p
			})
		default:
			family := "4"
			if strings.Contains(actual, ":") {
				family = "6"
			}
			entry := model.CloudflareEntry{IP: actual, IPVersion: family, Source: "manual"}
			err = m.store.saveEntry(fn, entry)
			m.setSmartState("")
			if err == nil {
				m.lastRelayIdentity = strings.TrimSuffix(m.lastRelayIdentity, relayDestination(ctx)) + actual
				m.smartRecord(fn, "手动入口首次配置", "", actual, "已选择", *selection.quick)
			}
		}
		if err != nil {
			m.logger.Warn("save connected entry failed", "network_tag", entryNetworkTag(selection.network), "error", err)
		} else if smart {
			m.logger.Info("entry network cache saved", "network_tag", entryNetworkTag(selection.network), "metered", metered)
		}
	}
	if smart {
		state := "正在使用智能入口"
		if p, err := m.smartProfile(fn, selection.network); err == nil && p.Optimized == "" {
			if actual != "" && p.IP == actual {
				m.smartMu.Lock()
				m.pendingEntry = pendingEntryMeasurement{fn: fn, network: selection.network, ip: actual}
				m.smartMu.Unlock()
			}
			state = "已连接，等待空闲优化"
			if metered {
				state = "已连接，节省流量下不自动优化"
			}
		}
		m.setSmartState(state)
	}
}
