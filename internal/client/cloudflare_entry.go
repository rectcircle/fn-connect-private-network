package client

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"github.com/rectcircle/fn-connect-private-network/internal/logging"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

type CloudflareEntryStatus struct {
	TargetSampleMS     int64                  `json:"targetSampleMs,omitempty"`
	Rounds             int                    `json:"rounds,omitempty"`
	Smart              *SmartEntryView        `json:"smart,omitempty"`
	NetworkFingerprint string                 `json:"networkFingerprint,omitempty"`
	ScreenChecked      int                    `json:"screenChecked,omitempty"`
	ScreenTotal        int                    `json:"screenTotal,omitempty"`
	ScreenAvailable    int                    `json:"screenAvailable,omitempty"`
	ApplyBlocked       bool                   `json:"applyBlocked,omitempty"`
	Direction          string                 `json:"direction,omitempty"`
	UploadSamples      []cf.Sample            `json:"uploadSamples,omitempty"`
	ElapsedMS          int64                  `json:"elapsedMs,omitempty"`
	IPv6Available      *bool                  `json:"ipv6Available,omitempty"`
	EffectiveIPVersion string                 `json:"effectiveIPVersion,omitempty"`
	Locations          map[string]string      `json:"locations,omitempty"`
	Outcome            string                 `json:"outcome,omitempty"`
	PreviousSettings   *model.CloudflareEntry `json:"previousSettings,omitempty"`
	CurrentIP          string                 `json:"currentIP,omitempty"`
	Mbps               float64                `json:"mbps,omitempty"`
	Candidate          int                    `json:"candidate,omitempty"`
	Total              int                    `json:"total,omitempty"`
	Round              int                    `json:"round,omitempty"`
	Message            string                 `json:"message,omitempty"`
	TestedAt           string                 `json:"testedAt,omitempty"`
	FNID               string                 `json:"fnId"`
	Settings           model.CloudflareEntry  `json:"settings"`
	Candidates         []string               `json:"candidates"`
	ActualIP           string                 `json:"actualIP,omitempty"`
	TunnelID           string                 `json:"tunnelId,omitempty"`
	Samples            []cf.Sample            `json:"samples,omitempty"`
	Stage              string                 `json:"stage,omitempty"`
	Error              string                 `json:"error,omitempty"`
}
type CloudflareEntryRequest struct {
	ExpectedReportAt string                 `json:"expectedReportAt,omitempty"`
	ManualAddress    bool                   `json:"manualAddress,omitempty"`
	Mode             string                 `json:"mode,omitempty"`
	ExpectedTunnelID string                 `json:"expectedTunnelId,omitempty"`
	ExpectedSettings *model.CloudflareEntry `json:"expectedSettings,omitempty"`
	FNID             string                 `json:"fnId"`
	Settings         model.CloudflareEntry  `json:"settings"`
}
type entryFile struct {
	Reports map[string]CloudflareEntryStatus `json:"reports,omitempty"`
	Version int                              `json:"version"`
	NAS     map[string]model.CloudflareEntry `json:"nas"`
}

func (s *ConfigStore) entryPath() string {
	return filepath.Join(filepath.Dir(s.linksPath()), "cloudflare-entry.json")
}
func (s *ConfigStore) loadEntries() (entryFile, error) {
	f := entryFile{Version: 1, NAS: map[string]model.CloudflareEntry{}}
	data, err := os.ReadFile(s.entryPath())
	if os.IsNotExist(err) {
		return f, nil
	}
	if err != nil {
		return f, err
	}
	if len(data) > maxLocalConfigSize {
		return f, errors.New("entry settings exceed size limit")
	}
	if err = model.DecodeStrict(data, &f); err != nil {
		return f, err
	}
	if f.Version != 1 || f.NAS == nil {
		return f, errors.New("unsupported Cloudflare entry schema")
	}
	for _, v := range f.NAS {
		if err = v.Validate(); err != nil {
			return f, err
		}
	}
	return f, nil
}
func (s *ConfigStore) loadEntry(fn string) (model.CloudflareEntry, error) {
	linkFileMu.Lock()
	defer linkFileMu.Unlock()
	f, err := s.loadEntries()
	return f.NAS[fn].WithDefaults(), err
}
func (s *ConfigStore) saveEntry(fn string, v model.CloudflareEntry) error {
	if err := v.Validate(); err != nil {
		return err
	}
	linkFileMu.Lock()
	defer linkFileMu.Unlock()
	unlock, err := s.lockSharedLinks()
	if err != nil {
		return err
	}
	defer unlock()
	f, err := s.loadEntries()
	if err != nil {
		return err
	}
	f.NAS[fn] = v.WithDefaults()
	data, err := json.Marshal(f)
	if err != nil {
		return err
	}
	return writeClientFileAtomic(s.entryPath(), data)
}
func (m *Manager) entryConfig(ctx context.Context, operationHeld ...bool) (LocalConfig, RemoteService, error) {
	if len(operationHeld) == 0 || !operationHeld[0] {
		m.operation.Lock()
		defer m.operation.Unlock()
	}
	if err := ctx.Err(); err != nil {
		return LocalConfig{}, nil, err
	}
	cfg, err := m.store.Load()
	if err != nil {
		return LocalConfig{}, nil, err
	}
	if cfg == nil || cfg.DeviceID == "" {
		return LocalConfig{}, nil, model.NewError(model.ErrorAuthRequired, "请先登录 NAS", false)
	}
	cookies, err := m.store.LoadCookies(cfg.FNID)
	if err != nil {
		return *cfg, nil, err
	}
	remote, err := m.remote(cfg.FNID, cookies, func(updated []Cookie) error { return m.store.MergeCookies(cfg.FNID, cookies, updated) })
	if err != nil {
		return *cfg, nil, err
	}
	if err = checkRemoteVersion(ctx, remote); err != nil {
		if model.AsError(err).Code != model.ErrorAuthRequired {
			return *cfg, nil, err
		}
		recovered, recoveryErr := m.recoverNativeSession(ctx, cfg.FNID, true, err)
		if recoveryErr != nil {
			return *cfg, nil, recoveryErr
		}
		if !recovered {
			return *cfg, nil, err
		}
		cookies, err = m.store.LoadCookies(cfg.FNID)
		if err != nil {
			return *cfg, nil, err
		}
		remote, err = m.remote(cfg.FNID, cookies, func(updated []Cookie) error { return m.store.MergeCookies(cfg.FNID, cookies, updated) })
		if err != nil {
			return *cfg, nil, err
		}
		if err = checkRemoteVersion(ctx, remote); err != nil {
			return *cfg, nil, err
		}
	}
	return *cfg, remote, nil
}
func (m *Manager) CloudflareEntry(ctx context.Context) (CloudflareEntryStatus, error) {
	return m.cloudflareEntryStatus(ctx, false)
}

// Local form reads use persisted settings without fetching NAS tunnel metadata.
func (m *Manager) cloudflareEntryStatus(ctx context.Context, localOnly bool) (CloudflareEntryStatus, error) {
	if m.store.entryOnly {
		return m.entryOnlyStatus(ctx)
	}
	if m.smartSupported {
		cfg, err := m.store.Load()
		if err != nil {
			return CloudflareEntryStatus{}, err
		}
		if cfg != nil {
			view, err := m.smartView(cfg.FNID)
			if err != nil {
				return CloudflareEntryStatus{}, err
			}
			if localOnly || view.Mode == "smart" || view.Mode == "dns" {
				settings, err := m.store.loadEntry(cfg.FNID)
				out := CloudflareEntryStatus{FNID: cfg.FNID, Settings: settings, Smart: &view}
				if m.Status().Path == "cloudflare" {
					if bridge, ok := m.bridge.(interface{ CloudflareDestination() string }); ok {
						out.ActualIP = bridge.CloudflareDestination()
					}
				}
				return out, err
			}
		}
	}
	out, err := m.PreviewCloudflareEntry(ctx, "")
	if err == nil && m.smartSupported {
		view, e := m.smartView(out.FNID)
		if e != nil {
			return out, e
		}
		out.Smart = &view
	}
	return out, err
}
func (m *Manager) PreviewCloudflareEntry(ctx context.Context, family string) (CloudflareEntryStatus, error) {
	if m.store.entryOnly {
		return m.entryOnlyStatus(ctx)
	}
	return m.cloudflareEntry(ctx, family, false)
}

// RefreshCloudflareEntry prepares an enabled tunnel only on an explicit refresh.
func (m *Manager) RefreshCloudflareEntry(ctx context.Context, family string) (CloudflareEntryStatus, error) {
	if m.smartSupported {
		return m.refreshPublicEntries(ctx, family)
	}
	return m.cloudflareEntry(ctx, family, true)
}

func (m *Manager) cloudflareEntry(ctx context.Context, family string, activate bool, details ...bool) (CloudflareEntryStatus, error) {
	cfg, remote, err := m.entryConfig(ctx)
	if err != nil {
		return CloudflareEntryStatus{}, err
	}
	settings, err := m.store.loadEntry(cfg.FNID)
	if err != nil {
		return CloudflareEntryStatus{}, err
	}
	if family != "" {
		settings.IPVersion = family
	}
	out := CloudflareEntryStatus{FNID: cfg.FNID, Settings: settings, Candidates: []string{}}
	if m.smartSupported {
		view, e := m.smartView(cfg.FNID)
		if e != nil {
			return out, e
		}
		out.Smart = &view
	}
	linkFileMu.Lock()
	history, readErr := m.store.loadEntries()
	linkFileMu.Unlock()
	if readErr == nil {
		out.Locations = map[string]string{}
		for _, sample := range history.Reports[cfg.FNID].Samples {
			if sample.Location != "" {
				out.Locations[sample.IP] = sample.Location
			}
		}
	}

	if err = checkRemoteVersion(ctx, remote); err != nil {
		return out, err
	}
	configuration, err := remote.Configuration(ctx, cfg.DeviceID)
	if err != nil {
		return out, err
	}
	if !configuration.Cloudflare.Enabled {
		out.Stage = "disabled"
		out.Message = "NAS 已禁用 Cloudflare 隧道，请管理员启用后刷新候选"
		return out, nil
	}
	if activate && configuration.Cloudflare.State != "ready" {
		configuration.Cloudflare, err = prepareCloudflare(ctx, remote, cfg.DeviceID)
		if err != nil {
			return out, err
		}
	}
	out.Stage = configuration.Cloudflare.State
	if out.Stage != "ready" {
		out.Message = "隧道尚未就绪，点击刷新候选将准备隧道并读取入口"
		if configuration.Cloudflare.LastError != nil {
			out.Message = model.ErrorDetail(configuration.Cloudflare.LastError)
		}
		return out, nil
	}
	origin, err := cf.Origin(configuration.Cloudflare.RelayURL)
	if err != nil {
		return out, err
	}
	u, _ := url.Parse(origin)
	out.TunnelID = configuration.Cloudflare.InstanceID
	out.Locations = map[string]string{}
	if snapshot, e := m.probe.Snapshot(); e == nil && readErr == nil {
		old := history.Reports[cfg.FNID]
		if old.TunnelID == out.TunnelID && old.NetworkFingerprint == snapshot.Fingerprint() {
			out.Locations = maps.Clone(old.Locations)
			if out.Locations == nil {
				out.Locations = map[string]string{}
			}
		}
	}
	if m.Status().Path == "cloudflare" {
		if b, ok := m.bridge.(interface{ CloudflareDestination() string }); ok {
			out.ActualIP = b.CloudflareDestination()
		}
	}
	enrich := len(details) == 0 || details[0]
	available := false
	if (out.Smart == nil || out.Smart.Mode != "smart") && (enrich || settings.IPVersion == "6") {
		available = m.entryIPv6Available(ctx, u.Hostname())
	}
	out.IPv6Available = &available
	family = settings.IPVersion
	if family == "6" && !available {
		family = "4"
		out.Message = "IPv6 不支持，已降级 IPv4"
	}
	out.EffectiveIPVersion = family
	out.Candidates = m.cachedEntryIPs(cfg.FNID, out.TunnelID, family)
	for _, ip := range m.cachedEntryIPs(cfg.FNID, "", family) {
		if !slices.Contains(out.Candidates, ip) {
			out.Candidates = append(out.Candidates, ip)
		}
	}
	if activate {
		pc, e := remote.PrivateAPIConfiguration(ctx, cfg.DeviceID)
		if e != nil {
			return out, e
		}
		key, e := base64.RawURLEncoding.DecodeString(pc.SpeedTestKey)
		if e != nil || len(key) != 32 {
			return out, errors.New("invalid measurement credential")
		}
		pool := cf.ClientCandidatePool(settings.IP, nil, m.cachedEntryIPs(cfg.FNID, out.TunnelID, "auto"), available, 24)
		pool = slices.DeleteFunc(pool, func(ip string) bool { return family != "auto" && (family == "6") != strings.Contains(ip, ":") })
		probes, e := screenEntryPool(ctx, pool, func(check context.Context, ip string) (cf.ClientProbe, error) {
			return m.probeEntryIP(check, u.Hostname(), ip, cfg.DeviceID, key)
		}, func(int, int) error { return nil })
		if e != nil {
			return out, e
		}
		out.Candidates = selectEntryProbes(probes, settings.IP, 24)
		out.Locations = map[string]string{}
		for _, p := range probes {
			if p.Location != "" {
				out.Locations[p.IP] = p.Location
			}
		}
		if snapshot, e := m.probe.Snapshot(); e == nil {
			out.NetworkFingerprint = snapshot.Fingerprint()
		}
		out.TestedAt = time.Now().UTC().Format(time.RFC3339)
		if e = m.store.saveEntryReport(cfg.FNID, out); e != nil {
			return out, e
		}
	}
	if len(out.Candidates) == 0 && out.Message == "" {
		out.Message = "没有找到可用入口，请刷新重试"
	}
	if settings.IP != "" && !slices.Contains(out.Candidates, settings.IP) {
		out.Candidates = append(out.Candidates, settings.IP)
		if out.Message != "" {
			out.Message += " · "
		}
		out.Message += "当前入口暂未验证，请刷新重试"
	}
	if activate && settings.IPVersion == "6" && out.ActualIP != "" && available != strings.Contains(out.ActualIP, ":") {
		if e := m.reconcileCFEntry(ctx, cfg.FNID); e != nil {
			return out, e
		}
	}
	return out, err
}
func (m *Manager) SetCloudflareEntry(ctx context.Context, in CloudflareEntryRequest) (CloudflareEntryStatus, error) {
	if in.Mode != "" {
		return m.setSmartMode(ctx, in.FNID, in.Mode)
	}
	m.cfEntryEdit.Lock()
	defer m.cfEntryEdit.Unlock()
	if m.measurementActive.Load() {
		return CloudflareEntryStatus{}, errors.New("network measurement is in progress")
	}
	if in.ExpectedReportAt != "" {
		preview, err := m.PrepareEntryApplication(ctx, EntryApplicationSelection{FNID: in.FNID, IP: in.Settings.IP, TestedAt: in.ExpectedReportAt})
		if err != nil {
			return CloudflareEntryStatus{}, err
		}
		if !preview.Changed {
			return CloudflareEntryStatus{FNID: in.FNID, Settings: *preview.Request.ExpectedSettings}, nil
		}
		in = preview.Request
	}
	if err := in.Settings.Validate(); err != nil {
		return CloudflareEntryStatus{}, err
	}
	cfg, err := m.store.Load()
	if err != nil {
		return CloudflareEntryStatus{}, err
	}
	if cfg == nil || cfg.FNID != in.FNID {
		return CloudflareEntryStatus{}, errors.New("NAS changed")
	}
	status := CloudflareEntryStatus{FNID: cfg.FNID}
	saved, readErr := m.store.loadEntry(cfg.FNID)
	if readErr != nil {
		return status, readErr
	}
	if in.ExpectedSettings != nil && saved != *in.ExpectedSettings {
		return status, errors.New("入口设置已变化，请重新测试")
	}
	if in.ManualAddress && saved.WithDefaults().IP == in.Settings.WithDefaults().IP && saved.WithDefaults().IPVersion == in.Settings.WithDefaults().IPVersion {
		return CloudflareEntryStatus{FNID: cfg.FNID, Settings: saved.WithDefaults()}, nil
	}

	public := in.Settings.IP != "" && in.ExpectedTunnelID == "" &&
		slices.Contains(m.cachedEntryIPs(cfg.FNID, "", in.Settings.WithDefaults().IPVersion), in.Settings.IP)
	if m.store.entryOnly && in.Settings.IP == "" && in.ExpectedTunnelID == "" {
		public = true
	}
	if in.ManualAddress {
		if !cf.IsClientEdgeIP(in.Settings.IP) {
			return status, errors.New("入口 IP 不属于 Cloudflare 官方网段")
		}
		check, stop := context.WithTimeout(ctx, 8*time.Second)
		_, e := m.probePublicEntry(check, in.Settings.IP)
		stop()
		if e != nil {
			return status, e
		}
		public = true
	}

	if !public {
		status, err = m.cloudflareEntry(ctx, in.Settings.WithDefaults().IPVersion, false, false)
		if err != nil {
			return status, err
		}
		if in.Settings.IP != "" && !slices.Contains(status.Candidates, in.Settings.IP) {
			return status, errors.New("入口未经验证或已过期，请刷新重试")
		}
		if in.Settings.IP != "" {
			_, remote, e := m.entryConfig(ctx)
			if e != nil {
				return status, e
			}
			pc, e := remote.PrivateAPIConfiguration(ctx, cfg.DeviceID)
			if e != nil {
				return status, e
			}
			key, e := base64.RawURLEncoding.DecodeString(pc.SpeedTestKey)
			if e != nil || len(key) != 32 {
				return status, errors.New("invalid measurement credential")
			}
			configuration, e := remote.Configuration(ctx, cfg.DeviceID)
			if e != nil {
				return status, e
			}
			if configuration.Cloudflare.InstanceID != status.TunnelID {
				return status, errors.New("tunnel changed")
			}
			origin, e := cf.Origin(configuration.Cloudflare.RelayURL)
			if e != nil {
				return status, e
			}
			u, _ := url.Parse(origin)
			check, stop := context.WithTimeout(ctx, 8*time.Second)
			defer stop()
			if _, e = m.probeEntryIP(check, u.Hostname(), in.Settings.IP, cfg.DeviceID, key); e != nil {
				return status, e
			}
		}
	}
	if in.ExpectedSettings != nil && in.ExpectedTunnelID == "" && !public {
		return status, errors.New("入口测速结果已过期，请重新测试")
	}
	previous, err := m.store.loadEntry(cfg.FNID)
	if err != nil {
		return status, err
	}
	if in.ExpectedTunnelID != "" && (status.TunnelID != in.ExpectedTunnelID || in.ExpectedSettings == nil || previous != *in.ExpectedSettings) {
		return status, errors.New("tunnel or entry settings changed after testing; test again")
	}
	if public && in.ExpectedSettings != nil && previous != *in.ExpectedSettings {
		return status, errors.New("入口设置已变化，请重新测试")
	}
	if err := ctx.Err(); err != nil {
		return status, err
	}
	latest, loadErr := m.store.Load()
	if loadErr != nil {
		return status, loadErr
	}
	if latest == nil || latest.FNID != cfg.FNID {
		return status, errors.New("NAS 已变化")
	}
	in.Settings.Source = "manual"
	if in.ExpectedTunnelID != "" || in.ExpectedReportAt != "" {
		in.Settings.Source = "calibrated"
	}
	oldMode := ""
	if m.smartSupported {
		oldMode, err = m.smartMode(cfg.FNID)
		if err != nil {
			return status, err
		}
		if err = m.persistSmartMode(cfg.FNID, "manual"); err != nil {
			return status, err
		}
	}
	if err = m.store.saveEntry(cfg.FNID, in.Settings); err != nil {
		if oldMode != "" {
			_ = m.persistSmartMode(cfg.FNID, oldMode)
		}
		return status, err
	}
	if m.Status().Path == "cloudflare" {
		if err = m.reconcileCFEntry(ctx, cfg.FNID); err != nil {
			if oldMode != "" {
				_ = m.persistSmartMode(cfg.FNID, oldMode)
			}
			restoreCtx, stop := context.WithTimeout(context.Background(), 30*time.Second)
			defer stop()
			return status, errors.Join(err, m.store.saveEntry(cfg.FNID, previous), m.reconcileCFEntry(restoreCtx, cfg.FNID))
		}
	}

	status.Settings = in.Settings.WithDefaults()
	if m.smartSupported && previous.IP != in.Settings.IP {
		m.smartRecord(cfg.FNID, "手动配置", previous.IP, in.Settings.IP, "已应用")
	}
	return status, err
}

// A pinned dial destination is carried only on the current relay attempt.
type cloudflareDestinationKey struct{}
type cfDialSelection struct {
	mu      sync.Mutex
	ips     []string
	actual  string
	colo    string
	network string
	quick   *CloudflareEntryStatus
}

func (m *Manager) cloudflareDestination(ctx context.Context, fn, relay string) (context.Context, error) {
	if m.smartSupported {
		mode, e := m.smartMode(fn)
		if e != nil {
			return ctx, e
		}
		if mode == "dns" {
			return m.dnsDestination(ctx, relay)
		}
		if mode == "smart" {
			return m.smartDestination(ctx, fn, relay)
		}
	}
	entry, err := m.store.loadEntry(fn)
	if err != nil {
		return ctx, err
	}
	if entry.IP == "" {
		return m.prepareQuickEntry(ctx, m.smartNetwork(), relay, "", "auto", nil, false)
	}
	origin, err := cf.Origin(relay)
	if err != nil {
		return ctx, err
	}
	u, _ := url.Parse(origin)
	family := entry.IPVersion
	fallback := family == "6" && !m.entryIPv6Available(ctx, u.Hostname())
	if fallback {
		family = "4"
	}
	var ips []string
	if local, e := m.store.Load(); e == nil && local.FNID == fn && local.Configuration.Cloudflare.RelayURL == relay {
		ips = m.cachedEntryIPs(fn, local.Configuration.Cloudflare.InstanceID, family)
	}
	ip := entry.IP
	if fallback {
		ip = ""
	}
	if ip != "" && !cf.IsClientEdgeIP(ip) {
		return ctx, errors.New("Cloudflare 入口不在官方地址范围内，请重新选择")
	}
	if fallback {
		quick, err := m.quickSmartEntries(ctx, m.smartNetwork(), relay, "", "4", nil)
		if err == nil {
			ips = quick.Candidates
		} else if len(ips) == 0 || ctx.Err() != nil {
			return ctx, err
		}
	}
	if ip == "" {
		if len(ips) == 0 {
			return ctx, errors.New("没有找到可用的 Cloudflare 入口，请刷新重试")
		}
		ip = ips[0]
	}
	ordered := []string{ip}
	if fallback || entry.Source != "manual" || entry.IP == "" {
		for _, candidate := range ips {
			if candidate != ip {
				ordered = append(ordered, candidate)
			}
		}
	}
	return context.WithValue(ctx, cloudflareDestinationKey{}, &cfDialSelection{ips: ordered}), nil
}

const cloudflareEntryMeasurementTimeout = 8 * time.Minute

func (m *Manager) OptimizeCloudflareEntry(ctx context.Context, report func(CloudflareEntryStatus) error) error {
	return m.optimizeCFEntry(ctx, report, false, "")
}

type entryMeasurementOwnerKey struct{}

func (m *Manager) optimizeCFEntry(ctx context.Context, report func(CloudflareEntryStatus) error, quick bool, current string) (resultErr error) {
	ctx = logging.WithLogger(ctx, logging.FromContext(ctx, m.logger))
	logger := logging.FromContext(ctx, m.logger)
	started := time.Now()
	logger.Info("entry optimization started")
	defer func() {
		logger.Info("entry optimization finished", "elapsed_ms", time.Since(started).Milliseconds(), "healthy", resultErr == nil)
	}()

	// Connection preparation inside a link test shares that test's lease.
	// Unrelated concurrent callers must still be rejected.
	if ctx.Value(entryMeasurementOwnerKey{}) != m {
		if !m.measurementActive.CompareAndSwap(false, true) {
			return model.NewError(model.ErrorConflict, "a network measurement is already running", true)
		}
		defer m.measurementActive.Store(false)
	}
	budget := cloudflareEntryMeasurementTimeout
	limit, rounds := 6, 1
	downloadTime, uploadTime := 10*time.Second, 10*time.Second
	if quick {
		budget = 35 * time.Second
		uploadTime = 3 * time.Second
	}
	ctx, stop := context.WithTimeout(ctx, budget)
	defer stop()
	cfg, err := m.store.Load()
	if err != nil {
		return err
	}
	if cfg == nil {
		return errors.New("请先登录 NAS")
	}
	ctx, stopIdentity := m.watchEntryIdentity(ctx, cfg.FNID)
	defer stopIdentity()
	previous, err := m.store.loadEntry(cfg.FNID)
	if err != nil {
		return err
	}
	out := CloudflareEntryStatus{Locations: map[string]string{}, TestedAt: time.Now().UTC().Format(time.RFC3339), FNID: cfg.FNID, Settings: previous, Candidates: []string{}, Stage: "screening", Rounds: rounds}
	defer func() {
		if resultErr != nil {
			out.Error = resultErr.Error()
			out.Stage = "failed"
			if ctx.Err() != nil {
				out.Stage = "canceled"
			}
		}
		_ = m.store.saveEntryReport(cfg.FNID, out)
	}()
	emit := func() error {
		copy := out
		copy.Samples = slices.Clone(out.Samples)
		copy.UploadSamples = slices.Clone(out.UploadSamples)
		copy.Locations = maps.Clone(out.Locations)
		if copy.Stage == "completed" {
			if err := m.store.saveEntryReport(cfg.FNID, copy); err != nil {
				return err
			}
		}
		return report(copy)
	}
	if err = emit(); err != nil {
		return err
	}
	if snapshot, e := m.probe.Snapshot(); e == nil {
		out.NetworkFingerprint = snapshot.Fingerprint()
	}
	history := m.cachedEntryIPs(cfg.FNID, "", "auto")
	if current == "" {
		if bridge, ok := m.bridge.(*RelayBridge); ok {
			current = bridge.CloudflareDestination()
		}
		if current == "" {
			current = previous.IP
		}
	}
	pool := cf.ClientCandidatePool(current, nil, history, true, publicEntryPoolSize)
	out.ScreenTotal = len(pool)
	out.PreviousSettings = &previous
	if err = emit(); err != nil {
		return err
	}
	screened, e := m.screenPublicEntries(ctx, pool, func(checked, available int) error {
		out.ScreenChecked = checked
		out.ScreenAvailable = available
		return emit()
	})
	if e != nil {
		return e
	}
	for _, p := range screened {
		out.Candidates = append(out.Candidates, p.IP)
		if p.Location != "" {
			out.Locations[p.IP] = p.Location
		}
	}
	out.Candidates = selectEntryProbes(screened, current, publicEntryPoolSize)
	subset := selectEntryMeasurementIPs(screened, current, limit)
	if cf.IsClientEdgeIP(current) && !slices.Contains(out.Candidates, current) {
		out.Candidates = append(out.Candidates, current)
	}
	if len(subset) == 0 {
		out.Stage = "completed"
		out.Outcome = "inconclusive"
		out.Message = "没有找到可用入口，原配置未修改。"
		out.Settings = previous
		return emit()
	}
	out.Stage = "testing"
	out.Total = len(subset)
	for candidate, ip := range subset {
		out.Candidate = candidate + 1
		out.CurrentIP = ip
		traceCtx, stopTrace := context.WithTimeout(ctx, time.Second)
		if colo, _ := cf.Trace(traceCtx, cf.PublicSpeedHost, ip); colo != "" {
			out.Locations[ip] = colo
		}
		stopTrace()
		transport, e := cf.Transport(cf.PublicSpeedHost, ip, physicalEntryDial)
		if e != nil {
			return e
		}
		client := &http.Client{Transport: transport, Timeout: 45 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		for i := 0; i < rounds; i++ {
			if ctx.Err() != nil {
				break
			}
			out.Round = i + 1
			out.Direction = "download"
			out.TargetSampleMS = downloadTime.Milliseconds()
			out.Mbps = 0
			out.ElapsedMS = 0
			if err = emit(); err != nil {
				transport.CloseIdleConnections()
				return err
			}
			sample := cf.WindowThroughput(ctx, cf.PublicRampRequest(client), cf.PublicRampTarget, ip, false, downloadTime, func(partial cf.Sample) error {
				out.Mbps = partial.Mbps
				out.ElapsedMS = partial.ElapsedMS
				if partial.Location != "" {
					out.Locations[ip] = partial.Location
				}
				return emit()
			})
			out.Mbps = sample.Mbps
			out.ElapsedMS = sample.ElapsedMS
			if sample.Location != "" {
				out.Locations[ip] = sample.Location
			}
			out.Samples = append(out.Samples, sample)
			if err = emit(); err != nil {
				transport.CloseIdleConnections()
				return err
			}
			out.Direction = "upload"
			out.TargetSampleMS = uploadTime.Milliseconds()
			out.Mbps = 0
			out.ElapsedMS = 0
			if err = emit(); err != nil {
				transport.CloseIdleConnections()
				return err
			}
			uploaded := cf.WindowThroughput(ctx, cf.PublicRampRequest(client), cf.PublicRampTarget, ip, true, uploadTime, func(partial cf.Sample) error {
				out.Mbps = partial.Mbps
				out.ElapsedMS = partial.ElapsedMS
				return emit()
			})
			out.UploadSamples = append(out.UploadSamples, uploaded)
			out.Mbps = uploaded.Mbps
			out.ElapsedMS = uploaded.ElapsedMS
			if err = emit(); err != nil {
				transport.CloseIdleConnections()
				return err
			}

		}
		transport.CloseIdleConnections()
	}
	if err = ctx.Err(); err != nil && (!quick || !errors.Is(err, context.DeadlineExceeded)) {
		return err
	}
	recommendation, reason := singleRoundEntryRecommendation(out, previous)
	if reason != "" {
		out.Stage = "completed"
		out.Outcome = "inconclusive"
		out.Message = reason
		out.Settings = previous
		return emit()
	}
	out.Settings = recommendation
	out.Stage = "completed"
	// Completed, higher scoring candidates are attempted first when recovering.
	slices.SortStableFunc(out.Candidates, func(a, b string) int {
		_, as, _ := smartDuplexScore(out, a)
		_, bs, _ := smartDuplexScore(out, b)
		return cmp.Compare(bs, as)
	})
	return emit()
}

// A measurement can outlive the gateway token used to start it. Read current
// credentials and recover a rejected session once under the normal operation lock.
func (m *Manager) currentEntryConfiguration(ctx context.Context, expected LocalConfig) (model.ClientConfiguration, error) {
	m.operation.Lock()
	defer m.operation.Unlock()
	for attempt := 0; attempt < 2; attempt++ {
		if err := ctx.Err(); err != nil {
			return model.ClientConfiguration{}, err
		}
		cfg, err := m.store.Load()
		if err != nil {
			return model.ClientConfiguration{}, err
		}
		if cfg == nil || cfg.FNID != expected.FNID || cfg.DeviceID != expected.DeviceID || cfg.PublicKey != expected.PublicKey {
			return model.ClientConfiguration{}, errors.New("NAS or device changed during testing")
		}
		cookies, err := m.store.LoadCookies(cfg.FNID)
		if err != nil {
			return model.ClientConfiguration{}, err
		}
		remote, err := m.remote(cfg.FNID, cookies, func(updated []Cookie) error { return m.store.MergeCookies(cfg.FNID, cookies, updated) })
		if err != nil {
			return model.ClientConfiguration{}, err
		}
		err = checkRemoteVersion(ctx, remote)
		var configuration model.ClientConfiguration
		if err == nil {
			configuration, err = remote.Configuration(ctx, cfg.DeviceID)
		}
		if err == nil {
			return configuration, nil
		}
		if attempt != 0 || model.AsError(err).Code != model.ErrorAuthRequired {
			return model.ClientConfiguration{}, err
		}
		recovered, recoveryErr := m.recoverNativeSession(ctx, cfg.FNID, true, err)
		if recoveryErr != nil {
			return model.ClientConfiguration{}, recoveryErr
		}
		if !recovered {
			return model.ClientConfiguration{}, err
		}
	}
	return model.ClientConfiguration{}, errors.New("session recovery failed")
}

func (m *Manager) validateEntryResults(ctx context.Context, cfg LocalConfig, status model.CloudflareStatus, previous, recommendation model.CloudflareEntry) error {
	latest, err := m.currentEntryConfiguration(ctx, cfg)
	if err != nil {
		return err
	}
	now, err := m.store.Load()
	if err != nil {
		return err
	}
	saved, err := m.store.loadEntry(cfg.FNID)
	if err != nil {
		return err
	}
	if now == nil || now.FNID != cfg.FNID || now.DeviceID != cfg.DeviceID || now.PublicKey != cfg.PublicKey || saved != previous || latest.Cloudflare.InstanceID != status.InstanceID || latest.Cloudflare.RelayURL != status.RelayURL {
		return errors.New("NAS, tunnel or entry settings changed during testing")
	}
	if !cf.IsClientEdgeIP(recommendation.IP) {
		return errors.New("推荐入口不在官方地址范围内")
	}
	return nil
}

// Failed post-test validation must not discard successful measurements or allow
// unverified settings to be applied. Cancellation remains a cancellation.
func (m *Manager) finishEntryResults(ctx context.Context, cfg LocalConfig, status model.CloudflareStatus, previous, recommendation model.CloudflareEntry, out *CloudflareEntryStatus) error {
	err := m.validateEntryResults(ctx, cfg, status, previous, recommendation)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	out.Settings = recommendation
	out.Stage = "completed"
	if err != nil {
		out.ApplyBlocked = true
		out.Outcome = "review-only"
		out.Error = err.Error()
		out.Message = "测速已完成，但无法确认当前 NAS 配置。结果仅供查看，原配置未修改，请稍后重试。"
		if model.AsError(err).Code == model.ErrorAuthRequired {
			out.Message = "测速已完成，但无法恢复 NAS 登录。结果仅供查看，原配置未修改，请重新登录后重试。"
		}
	}
	return nil
}

func pinnedRelayTransport(ctx context.Context, base *fnosTrustTransport) {
	selection, _ := ctx.Value(cloudflareDestinationKey{}).(*cfDialSelection)
	if selection == nil {
		return
	}
	for _, t := range []*http.Transport{base.system, base.fnos} {
		t.Proxy = nil
		t.ForceAttemptHTTP2 = false
		dial := t.DialContext
		t.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			_, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			var failures []error
			for _, ip := range selection.ips {
				attempt, stop := context.WithTimeout(ctx, 5*time.Second)
				connection, e := dial(attempt, network, net.JoinHostPort(ip, port))
				stop()
				if e == nil {
					selection.mu.Lock()
					selection.actual = ip
					selection.mu.Unlock()
					return connection, nil
				}
				failures = append(failures, e)
				if ctx.Err() != nil {
					break
				}
			}
			return nil, errors.Join(failures...)
		}
	}
}

func (s *ConfigStore) saveEntryReport(fn string, report CloudflareEntryStatus) error {
	linkFileMu.Lock()
	defer linkFileMu.Unlock()
	unlock, err := s.lockSharedLinks()
	if err != nil {
		return err
	}
	defer unlock()
	f, err := s.loadEntries()
	if err != nil {
		return err
	}
	if f.Reports == nil {
		f.Reports = map[string]CloudflareEntryStatus{}
	}
	f.Reports[fn] = report
	data, err := json.Marshal(f)
	if err != nil {
		return err
	}
	if len(data) > maxLocalConfigSize {
		return errors.New("entry report exceeds size limit")
	}
	return writeClientFileAtomic(s.entryPath(), data)
}

// Reconcile applies saved preferences without enabling AutoConnect or resuming a
// user-suspended coordinator. Pending work still observes the latest NAS intent.
func (m *Manager) reconcileCFEntry(ctx context.Context, fn string) error {
	current, err := m.store.Load()
	if err != nil {
		return err
	}
	if current == nil || current.FNID != fn {
		return errors.New("NAS changed before entry apply")
	}
	if !current.AutoConnect {
		return nil
	}
	m.resetReconnectCooldown()
	if c := m.connectionCoordinator(); c != nil {
		waiter := make(chan error, 1)
		c.mu.Lock()
		if c.stopped || c.suspended {
			c.mu.Unlock()
			return nil
		}
		c.pending |= workReconcile
		c.waiters = append(c.waiters, waiter)
		c.signal()
		c.mu.Unlock()
		select {
		case err := <-waiter:
			return err
		case <-ctx.Done():
			return ctx.Err()
		case <-c.done:
			return context.Canceled
		}
	}
	m.operation.Lock()
	defer m.operation.Unlock()
	current, err = m.store.Load()
	if err != nil {
		return err
	}
	if current == nil || current.FNID != fn {
		return errors.New("NAS changed")
	}
	if !current.AutoConnect {
		return nil
	}
	return m.reconnect(ctx, *current)
}
func (m *Manager) watchEntryIdentity(parent context.Context, fn string) (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(parent)
	snap, err := m.probe.Snapshot()
	fingerprint := ""
	if err == nil {
		fingerprint = snap.Fingerprint()
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(250 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				current, err := m.store.Load()
				if err != nil || current == nil || current.FNID != fn {
					cancel(errors.New("NAS changed during entry testing"))
					return
				}
				if snapshot, e := m.probe.Snapshot(); e == nil && fingerprint != "" && snapshot.Fingerprint() != fingerprint {
					cancel(errors.New("network changed during entry testing"))
					return
				}
			}
		}
	}()
	return ctx, func() { cancel(context.Canceled); <-done }
}

// Probe an IPv6 destination, not a public address assigned to this device.
func (m *Manager) entryIPv6Available(ctx context.Context, host string) bool {
	if m.cfEntryIPv6 != nil {
		return m.cfEntryIPv6(ctx, host)
	}
	check, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	// Check real IPv6 HTTPS reachability against Cloudflare's public resolver.
	// No DNS lookup, public local IPv6 address or Tunnel DNS answer is required.
	return cf.HTTPSReachable(check, "cloudflare-dns.com", "2606:4700:4700::1111", physicalEntryDial) == nil
}

func singleRoundEntryRecommendation(out CloudflareEntryStatus, previous model.CloudflareEntry) (model.CloudflareEntry, string) {
	ip, err := cf.SelectDuplexSingle(out.Samples, out.UploadSamples, previous.IP)
	recommendation, reason := previous, ""
	if err != nil {
		reason = err.Error()
	} else {
		family := "4"
		if strings.Contains(ip, ":") {
			family = "6"
		}
		recommendation = model.CloudflareEntry{IPVersion: family, IP: ip, Source: "calibrated", TestedAt: time.Now().UTC().Format(time.RFC3339)}
	}
	if reason != "" {
		reason = "没有入口完成下载和上传，未修改配置。请查看各项失败原因。"
	}
	return recommendation, reason
}
