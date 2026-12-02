package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"fmt"
	"github.com/coder/websocket"

	"math"
	"math/rand/v2"
	"slices"

	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
	"github.com/rectcircle/fn-connect-private-network/internal/version"
)

type cloudflareMeasurementKey struct{}

func (s *PrivateAPIService) nasSpeedKey() []byte {
	h := hmac.New(sha256.New, s.masterKey)
	h.Write([]byte("cf-nas-speedtest-v1"))
	return h.Sum(nil)
}
func (s *PrivateAPIService) cloudflareSpeedTest(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, no-transform")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if !s.store.Snapshot().Settings.Cloudflare.Enabled && !(s.store.cfOptimizing.Load() && r.Header.Get("X-FnCPN-Device") == "__nas__") {
		writeHTTPError(s.store.logger, w, r, model.NewError(model.ErrorUnavailable, "Cloudflare is disabled", false))
		return
	}
	s.serveSpeedTest(w, r.WithContext(context.WithValue(r.Context(), cloudflareMeasurementKey{}, true)))
}
func measurementHeaders(key []byte, device, path string) http.Header {
	now := time.Now().Unix()
	h := http.Header{}
	h.Set("X-FnCPN-Test-Nonce", model.NewSpeedTestNonce())
	h.Set("X-FnCPN-Client-Version", version.Current)
	h.Set("X-FnCPN-Device", device)
	h.Set("X-FnCPN-Time", strconv.FormatInt(now, 10))
	h.Set("X-FnCPN-Proof", model.SpeedTestProof(key, device, "GET", path, now))
	return h
}
func (s *Service) cfRuntimeSettings() model.CloudflareSettings {
	if v := s.cfOverride.Load(); v != nil {
		return *v
	}
	return s.Snapshot().Settings.Cloudflare.WithDefaults()
}
func (s *Service) waitCloudflare(ctx context.Context, settings model.CloudflareSettings, oldInstance string) (model.CloudflareStatus, error) {
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		v := s.snapshot().cloudflare
		if v.State == "ready" && v.InstanceID != "" && v.InstanceID != oldInstance && s.cfRunning.Load() != nil && *s.cfRunning.Load() == settings {
			return v, nil
		}
		select {
		case <-ctx.Done():
			return v, ctx.Err()
		case <-ticker.C:
		}
	}
}
func (s *HTTPServer) cloudflareCandidates(w http.ResponseWriter, r *http.Request) {
	protocol := r.URL.Query().Get("protocol")
	if protocol == "" {
		protocol = "http2"
	}
	if protocol != "http2" && protocol != "quic" {
		s.writeError(w, r, model.NewError(model.ErrorInvalidArgument, "invalid protocol", false))
		return
	}
	ips, err := cf.ConnectorCandidates(r.Context(), s.cfResolver, r.URL.Query().Get("ipVersion"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	locations := map[string]any{}
	if report := s.cfLastTest.Load(); report != nil {
		for _, sample := range report.Samples {
			if sample.TunnelIP != "" {
				locations[sample.TunnelIP] = map[string]any{"location": sample.Location, "current": false}
			}
		}
	}
	current := s.snapshot().cloudflare
	if current.EdgeIP != "" && len(current.EdgeLocations) > 0 {
		locations[current.EdgeIP] = map[string]any{"location": strings.Join(current.EdgeLocations, ", "), "current": true}
	}
	s.writeJSON(w, 200, map[string]any{"candidates": ips, "host": cf.ConnectorHost(protocol), "locations": locations, "selected": cf.CandidateSubset(shuffled(ips), "", 4)})
}

type CloudflareOptimization struct {
	Direction     string                     `json:"direction,omitempty"`
	UploadSamples []cf.Sample                `json:"uploadSamples,omitempty"`
	ElapsedMS     int64                      `json:"elapsedMs,omitempty"`
	Step          int                        `json:"step,omitempty"`
	Phase         string                     `json:"phase,omitempty"`
	Round         int                        `json:"round,omitempty"`
	Targets       []model.CloudflareSettings `json:"targets,omitempty"`
	ID            string                     `json:"id"`
	Mode          string                     `json:"mode"`
	Previous      string                     `json:"previous"`
	Reason        string                     `json:"reason,omitempty"`
	TestedAt      string                     `json:"testedAt"`
	Stage         string                     `json:"stage"`
	Samples       []cf.Sample                `json:"samples"`
	Settings      model.CloudflareSettings   `json:"settings"`
	Error         string                     `json:"error,omitempty"`
	RestoreError  string                     `json:"restoreError,omitempty"`
	CurrentIP     string                     `json:"currentIP,omitempty"`
	Location      string                     `json:"location,omitempty"`
	Mbps          float64                    `json:"mbps,omitempty"`
	Candidate     int                        `json:"candidate,omitempty"`
	Total         int                        `json:"total,omitempty"`
}
type cfTestRequest struct {
	Settings           *model.CloudflareSettings `json:"settings,omitempty"`
	Mode               string                    `json:"mode"`
	IPs                []string                  `json:"ips"`
	ConfirmOverride    bool                      `json:"confirmOverride"`
	ForceAccessRefresh bool                      `json:"forceAccessRefresh"`
	ConfirmMany        bool                      `json:"confirmMany"`
}

func (s *HTTPServer) probeCF(ctx context.Context, ip, protocol string) error {
	if s.cfProbe != nil {
		return s.cfProbe(ctx, ip, protocol)
	}
	return probeCFEndpoint(ctx, ip, protocol)
}
func actualCFProtocol(settings model.CloudflareSettings, current model.CloudflareStatus) string {
	if settings.Protocol != "auto" {
		return settings.Protocol
	}
	if current.Protocol != "" {
		return current.Protocol
	}
	return "http2"
}
func shuffled(ips []string) []string {
	out := slices.Clone(ips)
	rand.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
	return out
}

func (s *HTTPServer) cloudflareIPv6(w http.ResponseWriter, r *http.Request) {
	protocol := r.URL.Query().Get("protocol")
	if protocol == "" {
		protocol = "http2"
	}
	if protocol != "http2" && protocol != "quic" && protocol != "auto" {
		s.writeError(w, r, model.NewError(model.ErrorInvalidArgument, "invalid protocol", false))
		return
	}
	ctx, stop := context.WithTimeout(r.Context(), 12*time.Second)
	defer stop()
	ips, err := cf.ConnectorCandidates(ctx, s.cfResolver, "6")
	reachable := []string{}
	for _, ip := range shuffled(ips) {
		if ctx.Err() != nil {
			break
		}
		if protocol == "auto" {
			err = s.probeCF(ctx, ip, "quic")
			if err != nil {
				err = s.probeCF(ctx, ip, "http2")
			}
		} else {
			err = s.probeCF(ctx, ip, protocol)
		}
		if err == nil {
			reachable = append(reachable, ip)
			break
		}
	}
	reason := "IPv6 目标不可达，请检查网络后重新检测。"
	if len(reachable) > 0 {
		reason = "IPv6 目标握手成功"
	}
	current := s.snapshot().cloudflare
	if s.cfRuntimeSettings().IPVersion == "6" && current.State == "ready" && ((len(reachable) > 0 && current.IPVersion == "4") || (len(reachable) == 0 && current.IPVersion == "6")) {
		s.cfIPv6Recheck.Store(true)
	}
	s.writeJSON(w, 200, map[string]any{"available": len(reachable) > 0, "reason": reason, "ips": reachable, "protocol": protocol})
}

func (s *HTTPServer) cfTestPlan(ctx context.Context, in cfTestRequest, previous model.CloudflareSettings) ([]model.CloudflareSettings, error) {
	current := s.snapshot().cloudflare
	base := previous
	base.Protocol = actualCFProtocol(previous, current)
	if base.IPVersion == "auto" {
		base.IPVersion = current.IPVersion
		if base.IPVersion == "" {
			base.IPVersion = "4"
		}
	}
	ips, err := cf.ConnectorCandidates(ctx, s.cfResolver, base.IPVersion)
	if err != nil {
		return nil, err
	}
	if base.EdgeIP == "" {
		base.EdgeIP = current.EdgeIP
	}
	if !slices.Contains(ips, base.EdgeIP) {
		base.EdgeIP = shuffled(ips)[0]
	}
	base.EdgeMode = "manual"
	switch in.Mode {
	case "protocol":
		a, b := base, base
		a.Protocol = "http2"
		b.Protocol = "quic"
		return []model.CloudflareSettings{a, b}, nil
	case "family":
		// Same discovery group, not an invented IPv4/IPv6 machine pairing.
		group := "region1.v2.argotunnel.com"
		v, _ := cf.Candidates(ctx, s.cfResolver, group, base.IPVersion)
		if !slices.Contains(v, base.EdgeIP) {
			group = "region2.v2.argotunnel.com"
		}
		plan := []model.CloudflareSettings{}
		for _, family := range []string{"4", "6"} {
			v, err := cf.Candidates(ctx, s.cfResolver, group, family)
			if err != nil {
				return nil, fmt.Errorf("IPv%s candidates: %w", family, err)
			}
			candidate := base
			candidate.IPVersion = family
			if !slices.Contains(v, candidate.EdgeIP) {
				candidate.EdgeIP = shuffled(v)[0]
			}
			plan = append(plan, candidate)
		}
		return plan, nil
	case "ip":
		if len(in.IPs) == 0 || len(in.IPs) > 16 {
			return nil, errors.New("choose between 1 and 16 IPs")
		}
		if len(in.IPs) > 4 && !in.ConfirmMany {
			return nil, errors.New("confirm tunnel creation rate-limit risk for more than four IPs")
		}
		plan := []model.CloudflareSettings{}
		seen := map[string]bool{}
		for _, ip := range in.IPs {
			if !slices.Contains(ips, ip) || seen[ip] {
				return nil, errors.New("invalid or duplicate candidate IP")
			}
			seen[ip] = true
			c := base
			c.EdgeIP = ip
			plan = append(plan, c)
		}
		return plan, nil
	default:
		return nil, errors.New("invalid test mode")
	}
}

func calibratedTCP(rate float64, rtt time.Duration, previous model.CloudflareTCPSettings) model.CloudflareTCPSettings {
	// Preserve default floors while allowing larger measured bandwidth-delay budgets.
	window := uint64(math.Ceil(rate * 1e6 / 8 * rtt.Seconds() * 2))
	window = max(uint64(4<<20), min(uint64(32<<20), window))
	window = (window + 4095) / 4096 * 4096
	pacing := uint64(math.Ceil(rate * 1e6 / 8 * 2))
	pacing = max(uint64(5000000), min(uint64(125000000), pacing))
	return model.CloudflareTCPSettings{Algorithm: "fncpn", Source: "calibrated", Customized: previous.Customized, WindowBytes: window, PacingBPS: pacing, CalibratedAt: time.Now().UTC().Format(time.RFC3339)}
}

func (s *HTTPServer) optimizeCloudflare(w http.ResponseWriter, r *http.Request) {
	var in cfTestRequest
	if err := decodeBody(r, &in); err != nil {
		s.writeError(w, r, err)
		return
	}
	if in.Mode == "" {
		in.Mode = "tcp"
	}
	previous := s.Snapshot().Settings.Cloudflare.WithDefaults()
	if in.Settings != nil {
		previous = in.Settings.WithDefaults()
		// Family changes preserve the user's fixed IP, so a draft can be
		// temporarily cross-family. Validate every value, but let cfTestPlan
		// choose one compatible temporary IP for all controlled comparisons.
		validation := previous
		validation.EdgeIP = ""
		if err := validation.Validate(); err != nil {
			s.writeError(w, r, model.NewError(model.ErrorInvalidArgument, err.Error(), false))
			return
		}
		validation = previous
		validation.IPVersion = "auto"
		if err := validation.Validate(); err != nil {
			s.writeError(w, r, model.NewError(model.ErrorInvalidArgument, err.Error(), false))
			return
		}
	}
	if (in.Mode == "tcp" || in.Mode == "all") && (previous.TCP.Customized || previous.TCP.Source == "manual") && !in.ConfirmOverride {
		s.writeError(w, r, model.NewError(model.ErrorFailedPrecondition, "confirm overriding custom TCP baselines before testing", false))
		return
	}
	if !previous.Enabled {
		s.writeError(w, r, model.NewError(model.ErrorFailedPrecondition, "enable Cloudflare before testing", false))
		return
	}
	if time.Now().Unix() < s.cfCooldown.Load() {
		s.writeError(w, r, model.NewError(model.ErrorUnavailable, "Cloudflare 创建冷却中，请稍后重试。", true))
		return
	}
	if !s.cfOptimizing.CompareAndSwap(false, true) {
		s.writeError(w, r, model.NewError(model.ErrorConflict, "Cloudflare test already running", true))
		return
	}
	defer s.cfOptimizing.Store(false)
	if in.ForceAccessRefresh {
		s.forceCFAccessRefresh()
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-store, no-transform")
	w.Header().Set("X-Accel-Buffering", "no")
	controller := http.NewResponseController(w)
	_ = controller.SetWriteDeadline(time.Now().Add(33 * time.Minute))
	presenter := cfOptimizationPresenter{}
	emit := func(row CloudflareOptimization) error {
		if err := json.NewEncoder(w).Encode(presenter.render(s, row)); err != nil {
			return err
		}
		return controller.Flush()
	}
	var result CloudflareOptimization
	if in.Mode == "all" {
		result = s.runCFAll(r.Context(), in, previous, emit)
	} else {
		result = s.runCFExperiment(r.Context(), in, previous, in.Settings != nil, emit)
	}
	s.saveCloudflareReport(result)
}

func (s *HTTPServer) runCFExperiment(parent context.Context, in cfTestRequest, previous model.CloudflareSettings, staged bool, report func(CloudflareOptimization) error) (result CloudflareOptimization) {
	budget := 8 * time.Minute
	if in.Mode == "ip" {
		budget += time.Duration(max(0, len(in.IPs)-4)) * 40 * time.Second
	}
	ctx, cancel := context.WithTimeout(parent, budget)
	defer cancel()
	if run, _ := ctx.Value(cfAccessRunKey{}).(*cfAccessRun); run == nil {
		ctx = context.WithValue(ctx, cfAccessRunKey{}, &cfAccessRun{})
	}
	cursor := valueCursor(s.Snapshot().Settings)
	var plan []model.CloudflareSettings

	id, _ := newID()
	result = CloudflareOptimization{ID: id, Mode: in.Mode, Previous: cursor, TestedAt: time.Now().UTC().Format(time.RFC3339), Stage: "testing", Settings: previous, Samples: []cf.Sample{}}
	emit := func() error {
		if err := report(result); err != nil {
			cancel()
			return err
		}
		return nil
	}
	_ = emit()
	defer func() {
		if ctx.Err() != nil && result.Stage != "completed" && result.Stage != "recommended" {
			result.Stage = "canceled"
			result.Error = "测试已取消或超时，原配置未修改。"
		}
		if result.Stage == "recommended" || result.Stage == "completed" {
			// Recommendations remain applicable for ten minutes after completion,
			// including longer multi-IP duplex tests.
			result.TestedAt = time.Now().UTC().Format(time.RFC3339)
		}
		_ = emit()
	}()
	fail := func(err error) { result.Stage = "failed"; result.Reason = ""; result.Error = model.ErrorDetail(err) }
	result.Phase = "planning"
	result.Reason = "正在准备测试组合"
	_ = emit()
	if in.Mode != "tcp" || staged {
		var err error
		planning := in
		if in.Mode == "tcp" {
			planning.Mode = "protocol"
		}
		plan, err = s.cfTestPlan(ctx, planning, previous)
		if err != nil {
			fail(err)
			return
		}
	}
	if staged && in.Mode == "tcp" && len(plan) > 0 {
		plan = plan[:1]
		plan[0].Protocol = actualCFProtocol(previous, s.snapshot().cloudflare)
	}
	result.Targets = plan
	result.Phase = "preparing"
	_ = emit()

	accessNetwork := s.accessNetwork()
	if _, err := s.prepareCFAccess(ctx, func(message string) error { result.Phase = "entry"; result.Reason = message; return emit() }); err != nil {
		fail(err)
		return
	}
	result.Phase = "preparing"
	result.Reason = "正在准备测试隧道"

	tunnels := []cfTestTunnel{}
	defer func() {
		for _, t := range tunnels {
			t.Close()
		}
	}()
	if in.Mode == "tcp" && !staged {
		s.cloudflareRequested.Store(true)
		status, err := s.waitCloudflare(ctx, previous, "")
		if err != nil {
			fail(err)
			return
		}
		tunnels = append(tunnels, cfTestTunnel{Status: status, Close: func() {}})
		plan = []model.CloudflareSettings{previous}
	} else {
		for _, candidate := range plan {
			if candidate.IPVersion == "6" {
				if err := s.probeCF(ctx, candidate.EdgeIP, candidate.Protocol); err != nil {
					fail(fmt.Errorf("IPv6 目标握手失败: %w", err))
					return
				}
			}
		}
		for i, candidate := range plan {
			result.Candidate = i + 1
			result.Total = len(plan)
			result.CurrentIP = candidate.EdgeIP
			result.Reason = "正在准备测试隧道"
			_ = emit()
			start := s.cfStart
			if start == nil {
				start = s.startCFTestTunnel
			}
			t, err := start(ctx, candidate)
			if err != nil {
				fail(err)
				return
			}
			tunnels = append(tunnels, t)
		}
	}
	result.Total = len(tunnels)
	result.Targets = plan
	// Select and pin one independently measured access-side entry for every target.
	hosts := []string{}
	for _, t := range tunnels {
		origin, e := cf.Origin(t.Status.RelayURL)
		if e != nil {
			fail(e)
			return
		}
		u, _ := url.Parse(origin)
		hosts = append(hosts, u.Hostname())
	}
	entry, err := s.cfAccessEntry(ctx, hosts, func(message string) error { result.Phase = "entry"; result.Reason = message; return emit() })
	if err != nil {
		fail(err)
		return
	}

	clients := []*http.Client{}
	origins := []string{}
	for i := range tunnels {
		transport, err := cf.Transport(hosts[i], entry)
		if err != nil {
			fail(err)
			return
		}
		defer transport.CloseIdleConnections()
		clients = append(clients, &http.Client{Transport: transport, Timeout: 45 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }})
		origins = append(origins, "https://"+hosts[i])
	}
	samples := make([][]cf.Sample, len(tunnels))
	uploads := make([][]cf.Sample, len(tunnels))
	rtt := time.Duration(0)
	rtts := 0
	for i := range tunnels {
		for round := 0; round < 1; round++ {
			if s.accessNetwork() != accessNetwork {
				s.invalidateCFAccess()
				fail(errors.New("测试期间 NAS 网络已变化，请重新测试"))
				return
			}
			result.Phase = "testing"
			result.Round = round + 1
			t := tunnels[i]
			result.Candidate = i + 1
			result.CurrentIP = t.Status.EdgeIP
			result.Location = strings.Join(t.Status.EdgeLocations, ",")
			result.Mbps = 0
			result.ElapsedMS = 0
			result.Reason = "正在下载测速"
			result.Direction = "download"
			_ = emit()
			// Authenticated latency includes the same complete application path used for the baseline.
			if in.Mode == "tcp" {
				latency := s.cfLatency
				if latency == nil {
					latency = measureCFLatency
				}
				if measured, err := latency(ctx, clients[i], origins[i], s.privateAPI.nasSpeedKey()); err == nil {
					rtt += measured
					rtts++
				}
			}
			h := measurementHeaders(s.privateAPI.nasSpeedKey(), "__nas__", model.SpeedTestPath+"/download")
			download := s.cfDownload
			if download == nil {
				download = measureNASDownload
			}
			sample := download(ctx, clients[i], origins[i], h, entry, func(partial cf.Sample) error {
				result.Mbps = partial.Mbps
				result.ElapsedMS = partial.ElapsedMS
				return emit()
			}, s.privateAPI.nasSpeedKey())
			sample.TunnelIP = t.Status.EdgeIP
			sample.Protocol = t.Status.Protocol
			sample.Location = result.Location
			samples[i] = append(samples[i], sample)
			result.Mbps = sample.Mbps
			result.ElapsedMS = sample.ElapsedMS
			result.Samples = append(result.Samples, sample)
			_ = emit()
			if ctx.Err() != nil {
				return
			}
			if cfRateLimited(sample.Error) {
				s.cfCooldown.Store(time.Now().Add(5 * time.Minute).Unix())
				fail(errors.New("Cloudflare 频控，已停止测试，请稍后重试。"))
				return
			}
			if !sample.Complete {
				if err := s.checkCFAccess(ctx, accessNetwork, entry); err != nil {
					fail(err)
					return
				}
			}
			result.Direction = "upload"
			result.Mbps = 0
			result.ElapsedMS = 0
			result.Reason = "正在上传测速"
			if err := emit(); err != nil {
				return
			}
			uploader := s.cfUpload
			if uploader == nil {
				uploader = measureNASUpload
			}
			// The shared uploader signs a fresh POST proof and nonce for every
			// POST request; the NAS identity stays bound to this target.
			uploaded := uploader(ctx, clients[i], origins[i], h, entry, func(partial cf.Sample) error {
				result.Mbps = partial.Mbps
				result.ElapsedMS = partial.ElapsedMS
				result.Reason = "正在上传测速"
				if partial.ElapsedMS >= 10000 {
					result.Reason = "正在完成最后一块上传"
				}
				return emit()
			}, s.privateAPI.nasSpeedKey())
			uploaded.TunnelIP = t.Status.EdgeIP
			uploaded.Protocol = t.Status.Protocol
			uploaded.Location = result.Location
			uploads[i] = append(uploads[i], uploaded)
			result.UploadSamples = append(result.UploadSamples, uploaded)
			result.Mbps = uploaded.Mbps
			result.ElapsedMS = uploaded.ElapsedMS
			if err := emit(); err != nil {
				return
			}
			if ctx.Err() != nil {
				return
			}
			if cfRateLimited(uploaded.Error) {
				s.cfCooldown.Store(time.Now().Add(5 * time.Minute).Unix())
				fail(errors.New("Cloudflare 频控，已停止测试，请稍后重试。"))
				return
			}

			if !uploaded.Complete {
				if err := s.checkCFAccess(ctx, accessNetwork, entry); err != nil {
					fail(err)
					return
				}
			}
		}
	}
	bestIndex := -1
	bestRate := 0.0
	bestScore := 0.0
	current := s.snapshot().cloudflare
	currentEdge := previous.EdgeIP
	if currentEdge == "" {
		currentEdge = current.EdgeIP
	}
	currentProtocol := actualCFProtocol(previous, current)
	currentFamily := previous.IPVersion
	if currentFamily == "auto" {
		currentFamily = current.IPVersion
	}
	for i, rows := range samples {
		_, rate, err := cf.SelectSingle(rows, "")
		_, uploadRate, uploadErr := cf.SelectSingle(uploads[i], "")
		score := cf.DuplexScore(rate, uploadRate)
		isCurrent := plan[i].EdgeIP == currentEdge && plan[i].Protocol == currentProtocol && plan[i].IPVersion == currentFamily
		if err == nil && uploadErr == nil && (bestIndex < 0 || score > bestScore || isCurrent && score == bestScore) {
			bestIndex = i
			bestRate = rate
			bestScore = score
		}
	}
	if bestIndex < 0 {
		result.Stage = "completed"
		result.Reason = "没有测试目标完成下载和上传，未修改配置。请查看各项失败原因。"
		return
	}
	if valueCursor(s.Snapshot().Settings) != cursor {
		fail(errors.New("测试期间配置已变化，请重新测试"))
		return
	}
	if in.Mode == "tcp" {
		if rtts < 1 {
			fail(errors.New("延迟样本不足，未修改基线"))
			return
		}
		best := previous
		best.TCP = calibratedTCP(bestRate, rtt/time.Duration(rtts), previous.TCP)
		result.Settings = best
		result.Stage = "recommended"
		result.Reason = "两个基线已生成，确认填入表单后，点击保存生效。"
		return
	}
	winner := plan[bestIndex]
	best := previous
	switch in.Mode {
	case "protocol":
		if winner.Protocol != currentProtocol || previous.Protocol != "auto" {
			best.Protocol = winner.Protocol
		}
	case "family":
		if winner.IPVersion != currentFamily {
			best.IPVersion = winner.IPVersion
		}
	case "ip":
		if winner.EdgeIP != currentEdge || previous.EdgeMode != "auto" {
			best.EdgeIP = winner.EdgeIP
			best.EdgeMode = "manual"
		}
	}
	best.TCP = previous.TCP
	result.Settings = best
	result.Stage = "recommended"
	result.Reason = "推荐已生成，确认填入表单后，点击保存生效。"
	return
}

func (s *HTTPServer) applyCFTest(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID string `json:"id"`
	}
	if err := decodeBody(r, &in); err != nil {
		s.writeError(w, r, err)
		return
	}
	if !s.cfOptimizing.CompareAndSwap(false, true) {
		s.writeError(w, r, model.NewError(model.ErrorConflict, "test in progress", true))
		return
	}
	defer s.cfOptimizing.Store(false)
	report := s.cfLastTest.Load()
	if report == nil || report.ID != in.ID || report.Stage != "recommended" || report.Previous != valueCursor(s.Snapshot().Settings) {
		s.writeError(w, r, model.NewError(model.ErrorConflict, "测试结果或配置已变化，请重新测试。", false))
		return
	}
	at, err := time.Parse(time.RFC3339, report.TestedAt)
	if err != nil || time.Since(at) > 10*time.Minute {
		s.writeError(w, r, model.NewError(model.ErrorConflict, "测试结果已过期，请重新测试。", false))
		return
	}
	state, err := s.UpdateNetworks(context.WithValue(r.Context(), optimizationApplyKey{}, true), NetworkUpdate{Cloudflare: &report.Settings})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	updated := *report
	updated.Stage = "completed"
	s.saveCloudflareReport(updated)
	s.writeJSON(w, 200, state)
}

type optimizationApplyKey struct{}

func measureCFLatency(ctx context.Context, client *http.Client, origin string, key []byte) (time.Duration, error) {
	path := model.SpeedTestPath + "/latency"
	headers := measurementHeaders(key, "__nas__", path)
	conn, response, err := websocket.Dial(ctx, "wss://"+strings.TrimPrefix(origin, "https://")+path, &websocket.DialOptions{HTTPClient: client, HTTPHeader: headers, CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		return 0, err
	}
	defer conn.CloseNow()
	if err = model.VerifySpeedTestResponse(key, headers, response.Header, "GET", path); err != nil {
		return 0, err
	}
	readCtx := conn.CloseRead(ctx)
	start := time.Now()
	err = conn.Ping(readCtx)
	return time.Since(start), err
}

// Verify every hostname through the same quality-ranked destination, preserving TLS and SNI.
func selectCFSharedEntry(ctx context.Context, hosts, candidates []string, probe func(context.Context, string, string) error) (string, error) {
	var last error
	for _, ip := range candidates {
		valid := true
		for _, host := range hosts {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			check, stop := context.WithTimeout(ctx, 5*time.Second)
			err := probe(check, host, ip)
			stop()
			if err != nil {
				last = err
				if cfRateLimited(err.Error()) {
					return "", err
				}
				valid = false
				break
			}
		}
		if valid && len(hosts) > 0 {
			return ip, nil
		}
	}
	return "", model.WrapError(model.ErrorUnavailable, "未找到能访问全部测试隧道的统一入口，原配置未修改，请稍后重试。", true, last)
}
