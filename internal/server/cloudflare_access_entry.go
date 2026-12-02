package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
)

type cfAccessCache struct {
	Screening string
	Network   string
	Completed time.Time
	IPs       []string
	Metrics   map[string]cfAccessMetrics
	Progress  []cf.MeasurementRow
	Selected  string
}
type cfAccessMetrics struct{ Download, Upload float64 }

// Force a new ranking without discarding the incumbent/history used as controls.
func (s *HTTPServer) forceCFAccessRefresh() {
	s.cfEntryMu.Lock()
	s.cfEntryCache.Completed = time.Time{}
	s.cfEntryMu.Unlock()
}

type cfAccessRunKey struct{}
type cfAccessRun struct {
	Network, IP string
	Ranked      []string
}

// Only stable interface/address/default-route data participates; counters and
// temporary tunnel interfaces must not invalidate an otherwise unchanged path.
func cfAccessNetwork() string {
	interfaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	rows := []string{}
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		virtual := false
		for _, prefix := range []string{"wg", "tun", "utun", "fncpn", "docker", "br-", "tailscale"} {
			if strings.HasPrefix(iface.Name, prefix) {
				virtual = true
			}
		}
		if virtual {
			continue
		}
		addresses, e := iface.Addrs()
		if e != nil {
			return ""
		}
		for _, a := range addresses {
			rows = append(rows, iface.Name+":"+iface.HardwareAddr.String()+":"+a.String())
		}
	}
	if len(rows) == 0 {
		return ""
	}
	if routes, e := os.ReadFile("/proc/net/route"); e == nil {
		for _, line := range strings.Split(string(routes), "\n") {
			v := strings.Fields(line)
			if len(v) >= 8 && v[1] == "00000000" {
				rows = append(rows, strings.Join([]string{v[0], v[1], v[2], v[3], v[6], v[7]}, ":"))
			}
		}
	}
	if routes, e := os.ReadFile("/proc/net/ipv6_route"); e == nil {
		for _, line := range strings.Split(string(routes), "\n") {
			v := strings.Fields(line)
			if len(v) == 10 && v[0] == strings.Repeat("0", 32) && v[1] == "00" {
				rows = append(rows, strings.Join([]string{v[0], v[1], v[4], v[5], v[8], v[9]}, ":"))
			}
		}
	}
	slices.Sort(rows)
	sum := sha256.Sum256([]byte(strings.Join(rows, "\n")))
	return hex.EncodeToString(sum[:])
}
func (s *HTTPServer) accessNetwork() string {
	if s.cfEntryNetwork != nil {
		return s.cfEntryNetwork()
	}
	return cfAccessNetwork()
}

func (s *HTTPServer) prepareCFAccess(ctx context.Context, emit func(string) error) ([]string, error) {
	network := s.accessNetwork()
	if run, _ := ctx.Value(cfAccessRunKey{}).(*cfAccessRun); run != nil && len(run.Ranked) > 0 {
		if network == "" || network != run.Network {
			return nil, errors.New("测试期间 NAS 网络已变化，请重新测试")
		}
		return slices.Clone(run.Ranked), nil
	}
	s.cfEntryMu.Lock()
	cache := s.cfEntryCache
	s.cfEntryMu.Unlock()
	if network != "" && cache.Network == network && time.Since(cache.Completed) >= 0 && time.Since(cache.Completed) < 30*time.Minute && len(cache.IPs) > 0 {
		if err := emit("复用半小时内的访问入口，正在核验"); err != nil {
			return nil, err
		}
		if run, _ := ctx.Value(cfAccessRunKey{}).(*cfAccessRun); run != nil {
			// Validate the cached access side once, before preparing any tunnel.
			// Its actual NAS requests retain their normal authentication/checks.
			if err := s.checkCFAccess(ctx, network, cache.IPs[0]); err == nil {
				run.Network = network
				run.Ranked = slices.Clone(cache.IPs)
				run.IP = cache.IPs[0]
				s.cfEntryMu.Lock()
				s.cfEntryCache.Selected = run.IP
				s.cfEntryMu.Unlock()
				return slices.Clone(cache.IPs), nil
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
		} else {
			return slices.Clone(cache.IPs), nil
		}
	}
	rank := s.cfEntryRank
	if rank == nil {
		rank = s.rankCFAccess
	}
	ips, err := rank(ctx, emit)
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, errors.New("没有找到可用的访问入口，请重新测试")
	}
	if s.accessNetwork() != network {
		return nil, errors.New("筛选期间 NAS 网络已变化，请重新测试")
	}
	s.cfEntryMu.Lock()
	metrics := s.cfEntryCache.Metrics
	s.cfEntryCache = cfAccessCache{Network: network, Completed: time.Now(), IPs: slices.Clone(ips), Metrics: metrics, Progress: s.cfEntryCache.Progress, Selected: s.cfEntryCache.Selected, Screening: s.cfEntryCache.Screening}
	s.cfEntryMu.Unlock()
	if run, _ := ctx.Value(cfAccessRunKey{}).(*cfAccessRun); run != nil {
		run.Network = network
		run.Ranked = slices.Clone(ips)
		run.IP = ips[0] // Fresh public measurements already validated this entry.
		s.cfEntryMu.Lock()
		s.cfEntryCache.Selected = run.IP
		metric, known := s.cfEntryCache.Metrics[run.IP]
		s.cfEntryMu.Unlock()
		message := "已选择测试访问入口 · " + run.IP
		if known {
			message += fmt.Sprintf(" · 下载 %.2f Mbps · 上传 %.2f Mbps", metric.Download, metric.Upload)
		}
		if err := emit(message); err != nil {
			return nil, err
		}
	}
	return ips, nil
}
func (s *HTTPServer) invalidateCFAccess() {
	s.cfEntryMu.Lock()
	s.cfEntryCache = cfAccessCache{}
	s.cfEntryMu.Unlock()
}

func (s *HTTPServer) rankCFAccess(ctx context.Context, emit func(string) error) ([]string, error) {
	if err := emit("正在筛选访问入口 · 0/200"); err != nil {
		return nil, err
	}
	s.cfEntryMu.Lock()
	old := s.cfEntryCache
	s.cfEntryMu.Unlock()
	history := []string{}
	current := ""
	if old.Network == s.accessNetwork() && len(old.IPs) > 0 {
		history = old.IPs
		current = old.IPs[0]
	}
	pool := cf.ClientCandidatePool(current, nil, history, true, cf.EntryCandidatePoolSize)
	s.cfEntryMu.Lock()
	s.cfEntryCache.Screening = ""
	s.cfEntryCache.Progress = nil
	s.cfEntryCache.Selected = ""
	s.cfEntryMu.Unlock()
	checks, err := cf.ScreenPublicCandidates(ctx, pool, func(check context.Context, ip string) (cf.ClientProbe, error) {
		began := time.Now()
		err := cf.HTTPSReachable(check, cf.PublicSpeedHost, ip)
		return cf.ClientProbe{IP: ip, RTT: time.Since(began)}, err
	}, func(done, valid int) error {
		return emit(fmt.Sprintf("正在筛选访问入口 · %d/%d · 可用 %d", done, len(pool), valid))
	})
	if err != nil {
		return nil, err
	}

	selected := cf.SelectEntryMeasurementIPs(checks, current, 6)
	s.cfEntryMu.Lock()
	s.cfEntryCache.Screening = fmt.Sprintf("筛选完成：已检查 %d 个入口，可用 %d 个，进入测试 %d 个", len(pool), len(checks), len(selected))
	s.cfEntryMu.Unlock()
	s.Service.logger.InfoContext(ctx, "access entry screening finished", "pool", len(pool), "available", len(checks), "selected", len(selected))
	if err := emit(fmt.Sprintf("访问入口筛选完成 · %d 个候选中 %d 个通过快筛 · 测速 %d 个（最多 6 个新入口加已有入口）", len(pool), len(checks), len(selected))); err != nil {
		return nil, err
	}
	metrics := map[string]cfAccessMetrics{}
	s.cfEntryMu.Lock()
	s.cfEntryCache.Progress = nil
	s.cfEntryCache.Selected = ""
	s.cfEntryMu.Unlock()
	rtts := map[string]time.Duration{}
	for _, p := range checks {
		rtts[p.IP] = p.RTT
	}
	type scored struct {
		ip    string
		speed float64
		rtt   time.Duration
	}
	scores := []scored{}
	for i, ip := range selected {
		location := ""
		updateRow := func(d, u []cf.Sample, active bool, dir string, part cf.Sample) {
			value := cf.TargetRow(cf.MeasurementRow{ID: "access:" + ip, IP: ip, Family: "4", Location: location}, d, u, 1, active, !active, dir, part.Mbps, part.ElapsedMS, 10000)
			if strings.Contains(ip, ":") {
				value.Family = "6"
			}
			s.cfEntryMu.Lock()
			found := false
			for j, r := range s.cfEntryCache.Progress {
				if r.ID == value.ID {
					s.cfEntryCache.Progress[j] = value
					found = true
					break
				}
			}
			if !found {
				s.cfEntryCache.Progress = append(s.cfEntryCache.Progress, value)
			}
			s.cfEntryMu.Unlock()
		}

		transport, e := cf.Transport(cf.PublicSpeedHost, ip)
		if e != nil {
			continue
		}
		client := &http.Client{Transport: transport, Timeout: 45 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		samples := [2]cf.Sample{}
		for direction := 0; direction < 2; direction++ {
			upload := direction == 1
			label := "下载"
			if upload {
				label = "上传"
			}
			if err := emit(fmt.Sprintf("测速访问入口 %d/%d · %s · %s · 等待响应", i+1, len(selected), ip, label)); err != nil {
				transport.CloseIdleConnections()
				return nil, err
			}
			samples[direction] = cf.WindowThroughput(ctx, cf.PublicRampRequest(client), cf.PublicRampTarget, ip, upload, 10*time.Second, func(part cf.Sample) error {
				down, up := []cf.Sample{}, []cf.Sample{}
				if direction == 1 {
					down = append(down, samples[0])
				}
				if part.Location != "" {
					location = part.Location
				}
				updateRow(down, up, true, map[bool]string{true: "upload", false: "download"}[upload], part)
				state := fmt.Sprintf("%.2f Mbps · %.1f/10 s", part.Mbps, float64(part.ElapsedMS)/1000)
				if upload && part.ElapsedMS >= 10000 {
					state = "正在完成最后一块上传"
				}
				return emit(fmt.Sprintf("测速访问入口 %d/%d · %s · %s %s", i+1, len(selected), ip, label, state))
			})
			if ctx.Err() != nil {
				transport.CloseIdleConnections()
				return nil, ctx.Err()
			}
			if cfRateLimited(samples[direction].Error) {
				transport.CloseIdleConnections()
				s.cfCooldown.Store(time.Now().Add(5 * time.Minute).Unix())
				return nil, errors.New("Cloudflare 公共测速暂时受限，请稍后重试")
			}
		}
		transport.CloseIdleConnections()
		if samples[0].Location != "" {
			location = samples[0].Location
		}
		if location == "" {
			traceCtx, stop := context.WithTimeout(ctx, 2*time.Second)
			location, _ = cf.Trace(traceCtx, cf.PublicSpeedHost, ip)
			stop()
		}
		updateRow([]cf.Sample{samples[0]}, []cf.Sample{samples[1]}, false, "", cf.Sample{})
		complete := samples[0].Complete && samples[1].Complete
		if err := emit(fmt.Sprintf("测速访问入口 %d/%d · %s · 下载 %.2f Mbps · 上传 %.2f Mbps · %s", i+1, len(selected), ip, samples[0].Mbps, samples[1].Mbps, map[bool]string{true: "已完成", false: "未完成"}[complete])); err != nil {
			return nil, err
		}
		if complete {
			metrics[ip] = cfAccessMetrics{Download: samples[0].Mbps, Upload: samples[1].Mbps}
			scores = append(scores, scored{ip, cf.DuplexScore(samples[0].Mbps, samples[1].Mbps), rtts[ip]})
		}
	}
	sort.SliceStable(scores, func(i, j int) bool {
		if scores[i].speed == scores[j].speed {
			return scores[i].rtt < scores[j].rtt
		}
		return scores[i].speed > scores[j].speed
	})
	ips := []string{}
	for _, p := range scores {
		ips = append(ips, p.ip)
	}
	s.cfEntryMu.Lock()
	s.cfEntryCache.Metrics = metrics
	s.cfEntryMu.Unlock()
	return ips, nil
}

func (s *HTTPServer) cfAccessEntry(ctx context.Context, hosts []string, emit func(string) error) (string, error) {
	verify := func(check context.Context, host, ip string) error {
		transport, err := cf.Transport(host, ip)
		if err != nil {
			return err
		}
		defer transport.CloseIdleConnections()
		client := &http.Client{Transport: transport, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		latency := s.cfLatency
		if latency == nil {
			latency = measureCFLatency
		}
		_, err = latency(check, client, "https://"+host, s.privateAPI.nasSpeedKey())
		return err
	}
	ips, err := s.prepareCFAccess(ctx, emit)
	if err != nil {
		return "", err
	}
	run, _ := ctx.Value(cfAccessRunKey{}).(*cfAccessRun)
	if run != nil && run.IP != "" {
		s.cfEntryMu.Lock()
		s.cfEntryCache.Selected = run.IP
		s.cfEntryMu.Unlock()
		return run.IP, nil
	}
	var last error
	for pass := 0; pass < 2; pass++ {
		check, stop := context.WithTimeout(ctx, 60*time.Second)
		for {
			if err = emit("正在验证测试隧道的统一访问入口"); err != nil {
				stop()
				return "", err
			}
			var entry string
			entry, last = selectCFSharedEntry(check, hosts, ips, verify)
			if last == nil {
				stop()
				if run != nil {
					run.IP = entry
				}
				s.cfEntryMu.Lock()
				s.cfEntryCache.Selected = entry
				metric, known := s.cfEntryCache.Metrics[entry]
				s.cfEntryMu.Unlock()
				message := "已选择测试访问入口 · " + entry
				if known {
					message += fmt.Sprintf(" · 下载 %.2f Mbps · 上传 %.2f Mbps", metric.Download, metric.Upload)
				}
				if err := emit(message); err != nil {
					return "", err
				}
				return entry, nil
			}
			if ctx.Err() != nil {
				stop()
				return "", ctx.Err()
			}
			if cfRateLimited(last.Error()) {
				stop()
				s.cfCooldown.Store(time.Now().Add(5 * time.Minute).Unix())
				return "", last
			}
			select {
			case <-check.Done():
			case <-time.After(2 * time.Second):
				continue
			}
			break
		}
		stop()
		s.invalidateCFAccess()
		if pass == 1 {
			break
		}
		if run != nil {
			run.Ranked = nil
		}
		ips, err = s.prepareCFAccess(ctx, emit)
		if err != nil {
			return "", err
		}
	}
	return "", last
}

// A failed target may be a connector failure. Stop the comparison only when
// the fixed access-side endpoint itself is also unavailable, keeping both sides separate.
func (s *HTTPServer) checkCFAccess(ctx context.Context, network, ip string) error {
	if s.accessNetwork() != network {
		s.invalidateCFAccess()
		return errors.New("测试期间 NAS 网络已变化，请重新测试")
	}
	check, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	health := s.cfEntryHealth
	if health == nil {
		health = func(ctx context.Context, ip string) error { return cf.HTTPSReachable(ctx, cf.PublicSpeedHost, ip) }
	}
	if err := health(check, ip); err != nil {
		s.invalidateCFAccess()
		return fmt.Errorf("统一访问入口已不可用，已停止比较，请重新测试: %w", err)
	}
	return nil
}
