package client

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/rectcircle/fn-connect-private-network/internal/logging"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
	"github.com/rectcircle/fn-connect-private-network/internal/version"
)

// Capability failures originate in connection discovery, never in UI string matching.
type speedPathError struct {
	reason  string
	message string
}

func (e *speedPathError) Error() string { return e.message }

type directPathError struct {
	reason string
	cause  error
}

func (e *directPathError) Error() string { return e.cause.Error() }
func (e *directPathError) Unwrap() error { return e.cause }

type unavailableLinkError struct{ reason, message string }

func (e *unavailableLinkError) Error() string { return e.message }
func (e *unavailableLinkError) Unwrap() error {
	return model.NewError(model.ErrorUnavailable, e.message, true)
}

func speedFailure(err error) (string, string) {
	var unavailable *unavailableLinkError
	if errors.As(err, &unavailable) {
		return "unavailable", unavailable.reason
	}
	var path *speedPathError
	if errors.As(err, &path) {
		return "failed", path.reason
	}
	var direct *directPathError
	if errors.As(err, &direct) {
		switch direct.reason {
		case "no_local_ipv6", "no_server_ipv6", "server_disabled":
			return "unavailable", direct.reason
		default:
			return "failed", direct.reason
		}
	}
	if errors.Is(err, context.Canceled) {
		return "canceled", "canceled"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "failed", "timeout"
	}
	return "failed", string(model.AsError(err).Code)
}

type SpeedTestResult struct {
	Link            string    `json:"link"`
	Outcome         string    `json:"outcome"`
	Reason          string    `json:"reason,omitempty"`
	Message         string    `json:"message,omitempty"`
	LatencyMS       *float64  `json:"latencyMs,omitempty"`
	TimeoutPercent  *float64  `json:"timeoutPercent,omitempty"`
	DownloadMbps    *float64  `json:"downloadMbps,omitempty"`
	UploadMbps      *float64  `json:"uploadMbps,omitempty"`
	DownloadLimited bool      `json:"downloadLimited,omitempty"`
	UploadLimited   bool      `json:"uploadLimited,omitempty"`
	CompletedAt     time.Time `json:"completedAt"`
	Error           string    `json:"error,omitempty"`
}
type SpeedTestStatus struct {
	Topology     MeasurementTopology `json:"topology"`
	FNID         string              `json:"fnId"`
	Active       bool                `json:"active"`
	Stage        string              `json:"stage"`
	Outcome      string              `json:"outcome,omitempty"`
	Link         string              `json:"link"`
	Sequence     uint64              `json:"sequence"`
	Mbps         float64             `json:"mbps"`
	RTTMS        float64             `json:"rttMs"`
	EchoSent     uint64              `json:"echoSent"`
	EchoReceived uint64              `json:"echoReceived"`
	Samples      int                 `json:"samples"`
	// Sampling timestamps exclude warmup; upload timestamps cover the NAS receiver measurement window.
	SampleElapsedMS int64 `json:"sampleElapsedMs"`
	TargetSampleMS  int64 `json:"targetSampleMs"`
	// Progress is the legacy sampling-budget fraction, not transfer completion.
	Progress     float64           `json:"progress"`
	Results      []SpeedTestResult `json:"results"`
	Error        string            `json:"error,omitempty"`
	RestoreError string            `json:"restoreError,omitempty"`
}
type SpeedTestRequest struct {
	Link string `json:"link"`
}

// A measurement lives on the caller's stack. It is not a daemon task and has no
// task ID, status lookup, admission lease or persisted error state.
type speedMeasurement struct {
	*Manager
	status SpeedTestStatus
	report func(SpeedTestStatus) error
}

func (m *speedMeasurement) updateSpeed(update func(*SpeedTestStatus)) {
	update(&m.status)
	m.status.Sequence++
	m.status.Topology = SpeedTestTopology(m.status)
	out := m.status
	out.Results = slices.Clone(out.Results)
	_ = m.report(out)
}

func (m *Manager) RunSpeedTest(parent context.Context, input SpeedTestRequest, report func(SpeedTestStatus) error) error {
	parent = logging.WithLogger(parent, logging.FromContext(parent, m.logger))
	if !m.measurementActive.CompareAndSwap(false, true) {
		return model.NewError(model.ErrorConflict, "a network measurement is already running", true)
	}
	defer m.measurementActive.Store(false)
	parent = context.WithValue(parent, entryMeasurementOwnerKey{}, m)
	parent, stopBudget := context.WithTimeout(parent, 4*time.Minute)
	defer stopBudget()
	links, err := speedTestLinks(input.Link)
	if err != nil {
		return err
	}
	if err := parent.Err(); err != nil {
		return err
	}
	// A raw-only measurement does not suspend or invalidate connection coordination.
	if len(links) == 1 && links[0] == "cloudflare-http" {
		m.operation.Lock()
		defer m.operation.Unlock()
		cfg, err := m.store.Load()
		if err != nil {
			return err
		}
		if cfg == nil || cfg.DeviceID == "" {
			return model.NewError(model.ErrorAuthRequired, "请先登录 NAS", false)
		}
		ctx, cancel := context.WithCancel(parent)
		defer cancel()
		measurement := &speedMeasurement{Manager: m, status: SpeedTestStatus{Active: true, FNID: cfg.FNID, Link: "cloudflare-http", Stage: "checking", Results: []SpeedTestResult{{Link: "cloudflare-http", Outcome: "running"}}}, report: func(s SpeedTestStatus) error {
			e := report(s)
			if e != nil {
				cancel()
			}
			return e
		}}
		measurement.updateSpeed(func(*SpeedTestStatus) {})
		err = measurement.measureCloudflareHTTP(ctx, *cfg, 0)
		measurement.updateSpeed(func(s *SpeedTestStatus) {
			s.Active = false
			s.Stage = "completed"
			s.Outcome = "success"
			if err != nil {
				s.Outcome = "failed"
				s.Error = model.ErrorDetail(err)
				result := &s.Results[0]
				result.Outcome, result.Reason = speedFailure(err)
				result.Message = s.Error
				result.CompletedAt = time.Now().UTC()
				if result.Outcome == "failed" {
					result.Error = s.Error
				}
				if errors.Is(err, context.Canceled) {
					s.Stage = "canceled"
					s.Outcome = "canceled"
					s.Results[0].Outcome = "canceled"
				}
			}
		})
		return nil
	}
	coordinator := m.connectionCoordinator()
	if coordinator == nil {
		return model.NewError(model.ErrorUnavailable, "连接服务尚未就绪", true)
	}
	coordinator.mu.Lock()
	if coordinator.cancel != nil {
		coordinator.cancel()
	}
	coordinator.mu.Unlock()
	m.operation.Lock()
	defer m.operation.Unlock()
	if err := parent.Err(); err != nil {
		return err
	}
	cfg, err := m.store.Load()
	if err != nil {
		return err
	}
	if cfg == nil || cfg.DeviceID == "" {
		return model.NewError(model.ErrorAuthRequired, "请先登录 NAS", false)
	}
	coordinator.mu.Lock()
	previousSuspended := coordinator.suspended
	coordinator.waiters = append(coordinator.waiters, coordinator.activeWaiters...)
	coordinator.activeWaiters = nil
	if coordinator.active&workManual != 0 {
		coordinator.pending |= workManual
	}
	coordinator.invalidateLocked()
	generation := coordinator.epoch
	invalidated := coordinator.epochDone
	coordinator.suspended = true
	if coordinator.cancel != nil {
		coordinator.cancel()
	}
	coordinator.mu.Unlock()
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	ctx = context.WithValue(ctx, connectionAttemptKey{}, connectionAttemptIdentity{coordinator, generation})
	watchDone := make(chan struct{})
	defer close(watchDone)
	go func() {
		select {
		case <-watchDone:
		case <-ctx.Done():
		case <-invalidated:
			cancel()
		}
	}()

	measurement := &speedMeasurement{Manager: m, status: SpeedTestStatus{Active: true, FNID: cfg.FNID, Stage: "preparing"}, report: func(s SpeedTestStatus) error {
		err := report(s)
		if err != nil {
			cancel()
		}
		return err
	}}

	for _, link := range links {
		measurement.status.Results = append(measurement.status.Results, SpeedTestResult{Link: link, Outcome: "pending"})
	}
	networkTouched := false
	for index, link := range links {
		if ctx.Err() != nil {
			break
		}
		measurement.updateSpeed(func(s *SpeedTestStatus) {
			s.Results[index].Outcome = "running"
			s.Link = link
			s.Stage = "checking"
			s.Mbps = 0
			s.Progress = 0
			s.SampleElapsedMS = 0
			s.TargetSampleMS = 0
			s.Samples = 0
			s.RTTMS = 0
			s.EchoSent = 0
			s.EchoReceived = 0
		})
		// Forced tests use the same discovery and destination route check as
		// ordinary connections; interface address classification is advisory.
		err = nil
		if link == "cloudflare-http" {
			err = measurement.measureCloudflareHTTP(ctx, *cfg, index)
		} else if err == nil {
			measurement.updateSpeed(func(s *SpeedTestStatus) { s.Stage = "connecting" })
			m.directRetryAfter = time.Time{}
			networkTouched = true
			err = m.connectWithConfig(context.WithValue(ctx, forcedLinkKey{}, link), *cfg)
			if err == nil {
				current, loadErr := m.store.Load()
				if loadErr != nil {
					err = loadErr
				} else if current == nil || current.FNID != cfg.FNID {
					err = errors.New("NAS 已变更")
				} else {
					err = measurement.measureLink(ctx, *current, index)
				}
			}
		}
		if err != nil {
			message := err.Error()
			measurement.updateSpeed(func(s *SpeedTestStatus) {
				s.Results[index].Outcome, s.Results[index].Reason = speedFailure(err)
				s.Results[index].Message = message
				if s.Results[index].Outcome == "failed" {
					s.Results[index].Error = message
				}
				s.Results[index].CompletedAt = time.Now().UTC()
			})
			if isAdmissionFailure(err) {
				break
			}
		}
	}
	canceled := ctx.Err() != nil
	timedOut := errors.Is(ctx.Err(), context.DeadlineExceeded)
	measurement.updateSpeed(func(s *SpeedTestStatus) { s.Stage = "restoring"; s.Mbps = 0 })
	coordinator.mu.Lock()
	obsolete := coordinator.epoch != generation || coordinator.stopped
	coordinator.mu.Unlock()
	if !obsolete && networkTouched {
		// Cancellation ends I/O immediately, but restoration has its own bounded lifetime.
		restoreCtx, stop := context.WithTimeout(context.Background(), connectionAttemptTimeout)
		restoreCtx = context.WithValue(restoreCtx, connectionAttemptKey{}, connectionAttemptIdentity{coordinator, generation})
		current, restoreErr := m.store.Load()
		if restoreErr == nil && current != nil && current.AutoConnect && !previousSuspended {
			m.resetReconnectCooldown()
			restoreErr = m.connectWithConfig(restoreCtx, *current)
		} else if restoreErr == nil {
			restoreErr = m.disconnect(restoreCtx)
		}
		stop()
		if restoreErr != nil {
			measurement.updateSpeed(func(s *SpeedTestStatus) { s.RestoreError = restoreErr.Error() })
		}
	}
	coordinator.mu.Lock()
	if coordinator.epoch == generation {
		coordinator.suspended = previousSuspended
	}
	coordinator.mu.Unlock()
	coordinator.signal()
	measurement.updateSpeed(func(s *SpeedTestStatus) {
		s.Active = false
		s.Stage = "completed"
		s.Outcome = "unavailable"
		for i := range s.Results {
			if s.Results[i].Outcome == "pending" || s.Results[i].Outcome == "running" {
				s.Results[i].Outcome = "canceled"
			}
			if s.Results[i].Outcome == "success" && s.Outcome == "unavailable" {
				s.Outcome = "success"
			}
			if s.Results[i].Outcome == "failed" {
				s.Outcome = "failed"
			}
		}
		if s.RestoreError != "" {
			s.Outcome = "failed"
		}
		if canceled {
			s.Stage = "canceled"
			s.Outcome = "canceled"
			if timedOut {
				s.Stage = "completed"
				s.Outcome = "failed"
				s.Error = "网络链路测试超时，请重试"
			}
		}
	})
	return nil
}

type speedHTTP struct {
	requireProof bool
	client       *http.Client
	base, device string
	key          []byte
}

func (h *speedHTTP) headers(method, path string) http.Header {
	now := time.Now().Unix()
	headers := http.Header{}
	headers.Set("X-FnCPN-Test-Nonce", model.NewSpeedTestNonce())
	headers.Set("X-FnCPN-Client-Version", version.Current)
	headers.Set("X-FnCPN-Device", h.device)
	headers.Set("X-FnCPN-Time", strconv.FormatInt(now, 10))
	headers.Set("X-FnCPN-Proof", model.SpeedTestProof(h.key, h.device, method, path, now))
	return headers
}
func (h *speedHTTP) request(ctx context.Context, method, path string, body io.Reader) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, method, h.base+path, body)
	if err != nil {
		return nil, err
	}
	signaturePath, _, _ := strings.Cut(path, "?")
	request.Header = h.headers(method, signaturePath)
	request.Header.Set("Content-Type", "application/octet-stream")
	response, err := h.client.Do(request)
	if err != nil {
		return nil, err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		defer response.Body.Close()
		return nil, HTTPResponseError(response, "speedtest", nil)
	}
	if err := version.Check(version.Current, response.Header.Get("X-FnCPN-Version")); err != nil {
		response.Body.Close()
		return nil, err
	}
	if h.requireProof || response.Header.Get("X-FnCPN-Test-Proof") != "" {
		if err = model.VerifySpeedTestResponse(h.key, request.Header, response.Header, method, signaturePath); err != nil {
			response.Body.Close()
			return nil, err
		}
	}
	return response, nil
}
func (m *speedMeasurement) measureLink(ctx context.Context, cfg LocalConfig, index int) (resultErr error) {
	if m.lastPlan == nil {
		return errors.New("尚未建立隧道")
	}
	snap, err := m.probe.Snapshot()
	if err != nil {
		return err
	}
	fingerprint := snap.Fingerprint()
	ctx, stopPath := m.watchSpeedPath(ctx, fingerprint)
	defer stopPath()
	defer func() {
		if cause := context.Cause(ctx); cause != nil {
			resultErr = cause
		}
	}()
	m.updateSpeed(func(s *SpeedTestStatus) {
		s.Stage = "verifying"
	})
	// Refresh the authenticated private API configuration, including the independent test key.
	cookies, err := m.store.LoadCookies(cfg.FNID)
	if err != nil {
		return err
	}
	remote, err := m.remote(cfg.FNID, cookies, func(updated []Cookie) error { return m.store.MergeCookies(cfg.FNID, cookies, updated) })
	if err != nil {
		return err
	}
	pc, err := remote.PrivateAPIConfiguration(ctx, cfg.DeviceID)
	if err != nil {
		return err
	}
	key, err := base64.RawURLEncoding.DecodeString(pc.SpeedTestKey)
	if err != nil || len(key) != 32 {
		return errors.New("invalid speed test configuration")
	}
	var target string
	for _, endpoint := range pc.Endpoints {
		host, _, e := net.SplitHostPort(endpoint)
		if e != nil {
			continue
		}
		addr, e := netip.ParseAddr(host)
		if e != nil {
			continue
		}
		for _, route := range m.lastPlan.AllowedIPs {
			prefix, e := netip.ParsePrefix(route)
			if e == nil && prefix.Contains(addr) {
				target = endpoint
				break
			}
		}
		if target != "" {
			break
		}
	}
	if target == "" {
		return errors.New("NAS IP is not routed through the selected tunnel (check overlapping LAN subnets)")
	}
	transport, err := tunnelHTTPTransport(cfg.Configuration.ClientAddress)
	if err != nil {
		return err
	}
	transport.DisableCompression = true
	// Four upload streams plus independent status/cleanup requests.
	transport.MaxConnsPerHost = 6
	// Only platforms that explicitly need a userspace dialer override the
	// source-bound system route; normal HarmonyOS VPNs use the latter too.
	if m.speedTestDialContext != nil {
		transport.DialContext = m.speedTestDialContext
	}
	defer transport.CloseIdleConnections()
	h := &speedHTTP{client: &http.Client{Transport: transport, Timeout: 45 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, base: "http://" + target}
	h.device = cfg.DeviceID
	h.key = key
	path := model.SpeedTestPath
	// Verify the existing HMAC-bound NAS identity through this exact transport before trusting measurements.
	pc.Endpoints = []string{target}
	probe := SystemLocalProbe{HTTPClient: h.client}
	ok, err := verifySpeedTunnel(ctx, probe, pc, cfg.DeviceID)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("NAS 身份验证失败")
	}
	if err := m.measureLatency(ctx, h, path, index); err != nil {
		return err
	}
	if err := m.checkSpeedPath(ctx, fingerprint); err != nil {
		return err
	}
	if err := m.measureDownload(ctx, h, path, index, fingerprint); err != nil {
		return err
	}
	if err := m.measureUpload(ctx, h, path, index, fingerprint); err != nil {
		return err
	}
	m.updateSpeed(func(s *SpeedTestStatus) {
		s.Results[index].CompletedAt = time.Now().UTC()
		s.Results[index].Outcome = "success"
	})
	return nil
}

// Allow the newly installed route to settle, without changing the selected link.
// Invalid identity/version responses are definitive and must never be retried.
func verifySpeedTunnel(ctx context.Context, probe SystemLocalProbe, pc model.PrivateAPIConfiguration, deviceID string) (bool, error) {
	var failure error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return false, ctx.Err()
			case <-time.After(300 * time.Millisecond):
			}
		}
		check, cancel := context.WithTimeout(ctx, 3*time.Second)
		ok, err := probe.Reachable(check, pc, deviceID, NetworkSnapshot{})
		cancel()
		if ok {
			return true, nil
		}
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if err == nil || isAdmissionFailure(err) || !model.AsError(err).Retryable || model.AsError(err).Code == model.ErrorProtocol {
			return false, err
		}
		failure = err
	}
	return false, fmt.Errorf("NAS tunnel verification failed: %s", model.ErrorDetail(failure))
}

func (m *speedMeasurement) checkSpeedPath(ctx context.Context, fingerprint string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	snap, err := m.probe.Snapshot()
	if err != nil {
		return err
	}
	if snap.Fingerprint() != fingerprint {
		return &speedPathError{reason: "network_changed", message: "测试期间网络发生变化，请重试"}
	}
	if m.status.Link == "cloudflare-http" {
		return nil
	}
	status, err := m.networkStatus(ctx)
	if err != nil {
		return err
	}
	return clientNetworkHealthError(m.Status().State, status, nil, m.bridge.Connected())
}
func (m *speedMeasurement) measureDownload(ctx context.Context, h *speedHTTP, path string, index int, fingerprint string) error {
	return m.measureThroughput(ctx, h, path, index, fingerprint, false)
}

func (m *speedMeasurement) measureThroughput(ctx context.Context, h *speedHTTP, path string, index int, fingerprint string, upload bool) error {
	const budget = 10 * time.Second
	stage := "download"
	if upload {
		stage = "upload"
	}
	m.updateSpeed(func(s *SpeedTestStatus) {
		s.Stage, s.Mbps, s.Progress, s.SampleElapsedMS, s.TargetSampleMS = stage, 0, 0, 0, budget.Milliseconds()
	})
	signed := *h
	signed.requireProof = true
	result := cf.WindowThroughput(ctx, signed.request, cf.NASRampTarget(path), "", upload, budget, func(partial cf.Sample) error {
		if err := m.checkSpeedPath(ctx, fingerprint); err != nil {
			return err
		}
		m.updateSpeed(func(s *SpeedTestStatus) {
			s.Mbps, s.SampleElapsedMS = partial.Mbps, partial.ElapsedMS
			if upload {
				s.Stage = "upload"
				if partial.ElapsedMS == 0 {
					s.Stage = "upload-warmup"
				} else if partial.ElapsedMS >= budget.Milliseconds() {
					s.Stage = "upload-confirming"
				} else if partial.Bytes == 0 {
					s.Stage = "upload-waiting"
				}
			}
			s.Progress = min(1, float64(partial.ElapsedMS)/float64(budget.Milliseconds()))
		})
		return nil
	})
	if !result.Complete {
		return errors.New(result.Error)
	}
	if err := m.checkSpeedPath(ctx, fingerprint); err != nil {
		return err
	}
	m.updateSpeed(func(s *SpeedTestStatus) {
		s.Mbps, s.Progress, s.SampleElapsedMS = result.Mbps, 1, result.ElapsedMS
		if upload {
			s.Stage = "upload-complete"
			s.Results[index].UploadMbps = &result.Mbps
		} else {
			s.Results[index].DownloadMbps = &result.Mbps
		}
	})
	return nil
}

func (m *speedMeasurement) measureLatency(ctx context.Context, h *speedHTTP, path string, index int) error {
	m.updateSpeed(func(s *SpeedTestStatus) { s.Stage = "latency" })
	endpoint := strings.Replace(strings.Replace(h.base, "https://", "wss://", 1), "http://", "ws://", 1) + path + "/latency"
	requestHeaders := h.headers(http.MethodGet, path+"/latency")
	connection, response, err := websocket.Dial(ctx, endpoint, &websocket.DialOptions{HTTPClient: h.client, HTTPHeader: requestHeaders, CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		if response != nil && response.StatusCode != http.StatusSwitchingProtocols {
			if response.Body != nil {
				defer response.Body.Close()
			}
			// Keep the server's bounded, structured rejection (for example an
			// expired timestamp) instead of losing it in the WS upgrade error.
			return fmt.Errorf("延迟测试连接失败：%w", HTTPResponseError(response, "speedtest.latency", err))
		}
		if response != nil && response.Body != nil {
			response.Body.Close()
		}
		return fmt.Errorf("延迟测试连接失败：%w", err)
	}
	defer connection.CloseNow()
	if err := version.Check(version.Current, response.Header.Get("X-FnCPN-Version")); err != nil {
		return err
	}
	if h.requireProof || response.Header.Get("X-FnCPN-Test-Proof") != "" {
		if err = model.VerifySpeedTestResponse(h.key, requestHeaders, response.Header, http.MethodGet, path+"/latency"); err != nil {
			return err
		}
	}
	readCtx := connection.CloseRead(ctx) // Process control Pong frames while Ping waits.
	var samples []float64
	for i := 0; i < 11; i++ {
		probeCtx, cancel := context.WithTimeout(readCtx, 2*time.Second)
		m.updateSpeed(func(s *SpeedTestStatus) { s.EchoSent++ })
		started := time.Now()
		err := connection.Ping(probeCtx)
		elapsed := float64(time.Since(started).Microseconds()) / 1000
		cancel()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil {
			if i > 0 {
				samples = append(samples, elapsed)
			}
			m.updateSpeed(func(s *SpeedTestStatus) { s.EchoReceived = s.EchoSent; s.RTTMS = elapsed })
		}
		m.updateSpeed(func(s *SpeedTestStatus) { s.Samples = i; s.Progress = float64(i) / 10 })
		timer := time.NewTimer(900 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	if len(samples) == 0 {
		return errors.New("延迟测试未收到 NAS 响应")
	}
	slices.Sort(samples)
	median := samples[len(samples)/2]
	if len(samples)%2 == 0 {
		median = (median + samples[len(samples)/2-1]) / 2
	}
	timeouts := float64(10-len(samples)) * 10
	m.updateSpeed(func(s *SpeedTestStatus) {
		s.Results[index].LatencyMS = &median
		s.Results[index].TimeoutPercent = &timeouts
	})
	return nil
}

func (m *speedMeasurement) measureUpload(ctx context.Context, h *speedHTTP, path string, index int, fingerprint string) error {
	return m.measureThroughput(ctx, h, path, index, fingerprint, true)
}

// Observe the selected session for the full measurement, including blocked body
// reads. An epoch catches even a disconnect followed by a quick reconnect.
func (m *speedMeasurement) watchSpeedPath(parent context.Context, fingerprint string) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancelCause(parent)
	var epoch uint64
	link := m.status.Link
	bridge, relay := m.bridge.(interface{ SessionEpoch() uint64 })
	if relay {
		epoch = bridge.SessionEpoch()
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if (link == "fn-connect" || link == "cloudflare") && relay && bridge.SessionEpoch() != epoch {
					cancel(&speedPathError{reason: "relay_interrupted", message: "测试期间中转连接已中断，请重试"})
					return
				}
				// Network checks also run while HTTP is blocked waiting for a response.
				if err := m.checkSpeedPath(ctx, fingerprint); err != nil {
					cancel(err)
					return
				}
			}
		}
	}()
	return ctx, func() { cancel(context.Canceled); <-done }
}

func speedTestLinks(value string) ([]string, error) {
	if value == "all" {
		return []string{"ipv6", "fn-connect", "cloudflare"}, nil
	}
	links := strings.Split(value, ",")
	seen := map[string]bool{}
	if len(links) > 4 {
		return nil, model.NewError(model.ErrorInvalidArgument, "invalid speed test links", false)
	}
	for _, link := range links {
		if (link != "ipv6" && link != "fn-connect" && link != "cloudflare" && link != "cloudflare-http") || seen[link] {
			return nil, model.NewError(model.ErrorInvalidArgument, "invalid speed test links", false)
		}
		seen[link] = true
	}
	return links, nil
}

func (m *speedMeasurement) measureCloudflareHTTP(ctx context.Context, cfg LocalConfig, index int) error {
	_, remote, err := m.entryConfig(ctx, true)
	if err != nil {
		return err
	}
	if err = checkRemoteVersion(ctx, remote); err != nil {
		return err
	}
	status, err := prepareCloudflare(ctx, remote, cfg.DeviceID)
	if err != nil {
		return err
	}
	origin, err := cf.Origin(status.RelayURL)
	if err != nil {
		return err
	}
	u, _ := url.Parse(origin)
	ip, err := m.measurementEntryIP(ctx, cfg.FNID, status)
	if err != nil {
		return err
	}
	pc, err := remote.PrivateAPIConfiguration(ctx, cfg.DeviceID)
	if err != nil {
		return err
	}
	key, err := base64.RawURLEncoding.DecodeString(pc.SpeedTestKey)
	if err != nil || len(key) != 32 {
		return errors.New("invalid speed test key")
	}
	t, err := cf.Transport(u.Hostname(), ip, physicalEntryDial)
	if err != nil {
		return err
	}
	defer t.CloseIdleConnections()
	h := &speedHTTP{requireProof: true, client: &http.Client{Transport: t, Timeout: 45 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, base: origin, device: cfg.DeviceID, key: key}
	snap, err := m.probe.Snapshot()
	if err != nil {
		return err
	}
	fingerprint := snap.Fingerprint()
	ctx, stop := m.watchSpeedPath(ctx, fingerprint)
	defer stop()
	if err = m.measureLatency(ctx, h, model.SpeedTestPath, index); err != nil {
		return err
	}
	if err = m.measureDownload(ctx, h, model.SpeedTestPath, index, fingerprint); err != nil {
		return err
	}
	if err = m.measureUpload(ctx, h, model.SpeedTestPath, index, fingerprint); err != nil {
		return err
	}
	latest, err := remote.Configuration(ctx, cfg.DeviceID)
	if err != nil {
		return err
	}
	if latest.Cloudflare.InstanceID != status.InstanceID || latest.Cloudflare.RelayURL != status.RelayURL {
		return errors.New("tunnel changed during measurement")
	}
	m.updateSpeed(func(s *SpeedTestStatus) {
		s.Results[index].Outcome = "success"
		s.Results[index].CompletedAt = time.Now().UTC()
	})
	return nil
}
