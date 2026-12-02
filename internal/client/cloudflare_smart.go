package client

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

type SmartEntryRecord struct {
	At      string `json:"at"`
	Reason  string `json:"reason"`
	From    string `json:"from,omitempty"`
	To      string `json:"to,omitempty"`
	Outcome string `json:"outcome"`
}
type smartEntryMetrics struct {
	Download float64 `json:"downloadMbps"`
	Upload   float64 `json:"uploadMbps"`
	Score    float64 `json:"score"`
	TestedAt string  `json:"testedAt"`
}
type smartProfile struct {
	Metrics     map[string]smartEntryMetrics `json:"metrics,omitempty"`
	Network     string                       `json:"network"`
	IP          string                       `json:"ip"`
	Candidates  []string                     `json:"candidates"`
	Locations   map[string]string            `json:"locations,omitempty"`
	Optimized   string                       `json:"optimized,omitempty"`
	PreferredIP string                       `json:"preferredIP,omitempty"`
	LastUsed    string                       `json:"lastUsed"`
}
type smartNAS struct {
	Mode     string                  `json:"mode"`
	Profiles map[string]smartProfile `json:"profiles"`
	Records  []SmartEntryRecord      `json:"records,omitempty"`
}
type smartFile struct {
	Version int                 `json:"version"`
	NAS     map[string]smartNAS `json:"nas"`
}
type SmartEntryView struct {
	Metrics   *smartEntryMetrics     `json:"metrics,omitempty"`
	Progress  *CloudflareEntryStatus `json:"progress,omitempty"`
	Mode      string                 `json:"mode"`
	State     string                 `json:"state"`
	IP        string                 `json:"ip,omitempty"`
	Location  string                 `json:"location,omitempty"`
	Optimized string                 `json:"optimized,omitempty"`
	Records   []SmartEntryRecord     `json:"records,omitempty"`
}

func smartFingerprint(s NetworkSnapshot, identity string) string {
	if s.EntryIdentity != "" {
		sum := sha256.Sum256([]byte("entry-network-v1\n" + s.EntryIdentity))
		return hex.EncodeToString(sum[:])
	}
	values := []string{s.InterfaceName, identity}
	for _, p := range s.Prefixes {
		values = append(values, p.Masked().String())
	}
	for _, l := range s.Links {
		if l.Name != s.InterfaceName {
			continue
		}
		values = append(values, l.Name, l.Identity)
		for _, p := range l.Prefixes {
			values = append(values, p.Masked().String())
		}
	}
	slices.Sort(values)
	sum := sha256.Sum256([]byte(strings.Join(values, "\n")))
	return hex.EncodeToString(sum[:])
}
func entryNetworkTag(network string) string {
	return network[:min(12, len(network))]
}

func (m *Manager) smartNetwork() string {
	s, e := m.probe.Snapshot()
	if e != nil || s.InterfaceName == "" {
		return ""
	}
	identity := ""
	if m.smartIdentity != nil {
		identity = m.smartIdentity()
	}
	return smartFingerprint(s, identity)
}
func (m *Manager) smartPath() string {
	return filepath.Join(filepath.Dir(m.store.entryPath()), "cloudflare-smart.json")
}
func (m *Manager) readSmart() (smartFile, error) {
	f := smartFile{Version: 1, NAS: map[string]smartNAS{}}
	b, e := os.ReadFile(m.smartPath())
	if os.IsNotExist(e) {
		return f, nil
	}
	if e != nil {
		return f, e
	}
	if len(b) > maxLocalConfigSize {
		return f, errors.New("智能入口记录过大")
	}
	if e = model.DecodeStrict(b, &f); e != nil {
		return f, e
	}
	if f.Version != 1 || f.NAS == nil {
		return f, errors.New("不支持的智能入口数据版本")
	}
	for _, n := range f.NAS {
		if n.Mode != "smart" && n.Mode != "manual" {
			return f, errors.New("无效的入口模式")
		}
	}
	return f, nil
}
func (m *Manager) updateSmart(fn string, edit func(*smartNAS)) error {
	m.smartMu.Lock()
	defer m.smartMu.Unlock()
	unlock, e := m.store.lockSharedLinks()
	if e != nil {
		return e
	}
	defer unlock()
	f, e := m.readSmart()
	if e != nil {
		return e
	}
	n := f.NAS[fn]
	if n.Profiles == nil {
		n.Profiles = map[string]smartProfile{}
	}
	edit(&n)
	if n.Mode == "" {
		n.Mode = "smart"
	}
	for len(n.Profiles) > 16 {
		old := ""
		for key, p := range n.Profiles {
			if old == "" || p.LastUsed < n.Profiles[old].LastUsed {
				old = key
			}
		}
		delete(n.Profiles, old)
	}
	if len(n.Records) > 5 {
		n.Records = n.Records[len(n.Records)-5:]
	}
	f.NAS[fn] = n
	b, e := json.Marshal(f)
	if e != nil {
		return e
	}
	if len(b) > maxLocalConfigSize {
		return errors.New("智能入口记录过大")
	}
	return writeClientFileAtomic(m.smartPath(), b)
}
func (m *Manager) smartMode(fn string) (string, error) {
	if enabled, err := m.dnsEntryEnabled(fn); err != nil {
		return "", err
	} else if enabled {
		return "dns", nil
	}
	m.smartMu.Lock()
	f, e := m.readSmart()
	m.smartMu.Unlock()
	if e != nil {
		return "", e
	}
	if mode := f.NAS[fn].Mode; mode != "" {
		return mode, nil
	}
	saved, e := m.store.loadEntry(fn)
	if e != nil {
		return "", e
	}
	mode := "smart"
	if saved.IP != "" {
		mode = "manual"
	}
	if e = m.updateSmart(fn, func(n *smartNAS) {
		if n.Mode == "" {
			n.Mode = mode
		}
	}); e != nil {
		return "", e
	}
	m.smartMu.Lock()
	f, e = m.readSmart()
	m.smartMu.Unlock()
	return f.NAS[fn].Mode, e
}
func (m *Manager) persistSmartMode(fn, mode string) error {
	if mode == "dns" {
		return m.writeDNSEntryMode(fn, true)
	}
	if err := m.updateSmart(fn, func(n *smartNAS) { n.Mode = mode }); err != nil {
		return err
	}
	return m.writeDNSEntryMode(fn, false)
}
func (m *Manager) smartProfile(fn, network string) (smartProfile, error) {
	m.smartMu.Lock()
	defer m.smartMu.Unlock()
	f, e := m.readSmart()
	return f.NAS[fn].Profiles[network], e
}
func (m *Manager) smartRecord(fn, reason, from, to, outcome string, measured ...CloudflareEntryStatus) {
	at := time.Now().UTC().Format(time.RFC3339Nano)
	if e := m.updateSmart(fn, func(n *smartNAS) {
		n.Records = append(n.Records, SmartEntryRecord{at, reason, from, to, outcome})
	}); e != nil {
		m.logger.Error("save smart entry record", "error", e)
	} else {
		m.saveEntryHistory(fn, at, to, measured...)
	}
}
func (m *Manager) setSmartState(state string) {
	m.smartMu.Lock()
	m.smartState = state
	m.smartMu.Unlock()
}
func (m *Manager) smartView(fn string) (SmartEntryView, error) {
	mode, e := m.smartMode(fn)
	if e != nil {
		return SmartEntryView{}, e
	}
	network := m.smartNetwork()
	m.smartMu.Lock()
	defer m.smartMu.Unlock()
	f, e := m.readSmart()
	n := f.NAS[fn]
	p := n.Profiles[network]
	var metrics *smartEntryMetrics
	if value, ok := p.Metrics[p.IP]; ok {
		metrics = &value
	}
	return SmartEntryView{Metrics: metrics, Progress: m.smartProgress, Mode: mode, State: m.smartState, IP: p.IP, Location: p.Locations[p.IP], Optimized: p.Optimized, Records: slices.Clone(n.Records)}, e
}
func (m *Manager) setSmartMode(ctx context.Context, fn, mode string) (CloudflareEntryStatus, error) {
	m.cfEntryEdit.Lock()
	defer m.cfEntryEdit.Unlock()
	return m.setSmartModeLocked(ctx, fn, mode, false)
}
func (m *Manager) setSmartModeLocked(ctx context.Context, fn, mode string, localOnly bool) (CloudflareEntryStatus, error) {
	if !m.smartSupported || (mode != "smart" && mode != "manual" && mode != "dns") {
		return CloudflareEntryStatus{}, errors.New("无效的入口模式")
	}
	cfg, e := m.store.Load()
	if e != nil {
		return CloudflareEntryStatus{}, e
	}
	if cfg == nil || cfg.FNID != fn {
		return CloudflareEntryStatus{}, errors.New("NAS 已变化")
	}
	m.smartMu.Lock()
	if m.smartCancel != nil {
		m.smartCancel()
	}
	m.smartMu.Unlock()
	old, e := m.smartMode(fn)
	if e != nil {
		return CloudflareEntryStatus{}, e
	}
	if mode == "smart" {
		if e := ctx.Err(); e != nil {
			return CloudflareEntryStatus{}, e
		}
		settings, e := m.store.loadEntry(fn)
		if e != nil {
			return CloudflareEntryStatus{}, e
		}
		network := m.smartNetwork()
		actual := ""
		if m.Status().Path == "cloudflare" {
			if bridge, ok := m.bridge.(interface{ CloudflareDestination() string }); ok {
				actual = bridge.CloudflareDestination()
			}
		}
		if e = m.updateSmart(fn, func(n *smartNAS) {
			n.Mode = mode
			if old != mode && network != "" && cf.IsClientEdgeIP(actual) && n.Profiles[network].IP == "" {
				n.Profiles[network] = smartProfile{Network: network, IP: actual, Candidates: []string{actual}, LastUsed: time.Now().UTC().Format(time.RFC3339)}
			}
		}); e != nil {
			return CloudflareEntryStatus{}, e
		}
		if e = m.writeDNSEntryMode(fn, false); e != nil {
			return CloudflareEntryStatus{}, e
		}
		if old != mode && cfg.AutoConnect && actual != "" {
			if c := m.connectionCoordinator(); c != nil {
				c.submit(workReconcile)
			}
		}
		view, e := m.smartView(fn)
		return CloudflareEntryStatus{FNID: fn, Settings: settings, Smart: &view, ActualIP: actual}, e
	}
	originalEntry, loadErr := m.store.loadEntry(fn)
	if loadErr != nil {
		return CloudflareEntryStatus{}, loadErr
	}
	if old != mode && mode == "manual" {
		if bridge, ok := m.bridge.(interface{ CloudflareDestination() string }); ok {
			actual := bridge.CloudflareDestination()
			if cf.IsClientEdgeIP(actual) {
				family := "4"
				if strings.Contains(actual, ":") {
					family = "6"
				}
				if e = m.store.saveEntry(fn, model.CloudflareEntry{IP: actual, IPVersion: family, Source: "manual"}); e != nil {
					return CloudflareEntryStatus{}, e
				}
			}
		}
	}
	if e = m.persistSmartMode(fn, mode); e != nil {
		_ = m.store.saveEntry(fn, originalEntry)
		return CloudflareEntryStatus{}, e
	}
	if old != mode && m.Status().Path == "cloudflare" {
		if e = m.reconcileCFEntry(ctx, fn); e != nil {
			_ = m.persistSmartMode(fn, old)
			_ = m.store.saveEntry(fn, originalEntry)
			return CloudflareEntryStatus{}, e
		}
	}
	return m.cloudflareEntryStatus(ctx, localOnly)
}
func (m *Manager) saveSmartProfile(fn, network, ip string, out CloudflareEntryStatus, optimized bool) error {
	return m.updateSmart(fn, func(n *smartNAS) {
		p := n.Profiles[network]
		p.Network = network
		if p.PreferredIP == "" && p.Optimized != "" {
			p.PreferredIP = p.IP
		}
		if p.IP != ip {
			p.Optimized = ""
		}
		p.IP = ip
		if optimized {
			p.PreferredIP = ip
		}
		p.Candidates = slices.Clone(out.Candidates)
		if p.Locations == nil {
			p.Locations = map[string]string{}
		}
		for _, candidate := range out.Candidates {
			if location := out.Locations[candidate]; location != "" {
				p.Locations[candidate] = location
			}
			if download, score, ok := smartDuplexScore(out, candidate); ok {
				if p.Metrics == nil {
					p.Metrics = map[string]smartEntryMetrics{}
				}
				p.Metrics[candidate] = smartEntryMetrics{Download: download, Upload: meanEntryUpload(out.UploadSamples, candidate), Score: score, TestedAt: out.TestedAt}
			}
		}
		for candidate := range p.Locations {
			if candidate != ip && candidate != p.PreferredIP && !slices.Contains(p.Candidates, candidate) {
				delete(p.Locations, candidate)
			}
		}
		for candidate := range p.Metrics {
			if candidate != ip && candidate != p.PreferredIP && !slices.Contains(p.Candidates, candidate) {
				delete(p.Metrics, candidate)
			}
		}
		p.LastUsed = time.Now().UTC().Format(time.RFC3339)
		if optimized {
			p.Optimized = p.LastUsed
		}
		n.Profiles[network] = p
	})
}

// Called while the connection operation lock is held.
func (m *Manager) smartDestination(ctx context.Context, fn, relay string) (_ context.Context, failure error) {
	defer func() {
		if failure != nil {
			m.setSmartState("入口准备未完成，等待重试")
		}
	}()
	network := m.smartNetwork()
	if network == "" {
		m.logger.Info("entry network cache lookup", "cache_hit", false, "network_identity_kind", "unavailable")
		return m.prepareQuickEntry(ctx, "", relay, "", "auto", nil, true)
	}

	selection := &cfDialSelection{network: network}
	// Preserve the existing plan and skip probes when its bridge is healthy.
	if b, ok := m.bridge.(*RelayBridge); ok && m.Status().Path == "cloudflare" {
		snapshot, err := m.probe.Snapshot()
		b.mu.Lock()
		same := b.shared != nil && b.connected.Load() && b.relayURL == relay && cf.IsClientEdgeIP(b.destination)
		current := b.destination
		b.mu.Unlock()
		if err == nil && same && m.lastNetworkFingerprint == snapshot.Fingerprint() {
			selection.ips = []string{current}
			return withSmartDestination(ctx, selection), nil
		}
	}
	p, err := m.smartProfile(fn, network)
	if err != nil {
		return ctx, err
	}
	if m.cellularEnabled() {
		preferred := p.PreferredIP
		if preferred == "" && p.Optimized != "" {
			preferred = p.IP
		}
		if cf.IsClientEdgeIP(preferred) {
			m.logger.Info("entry network cache lookup", "cache_hit", true, "network_tag", entryNetworkTag(network), "metered", true)
			selection.ips = []string{preferred}
			m.setSmartState("正在连接 Cloudflare 入口")
			return withSmartDestination(ctx, selection), nil
		}
		m.logger.Info("entry network cache bypassed", "network_tag", entryNetworkTag(network), "metered", true)
		return m.prepareQuickEntry(ctx, network, relay, "", "auto", nil, true)
	}
	m.logger.Info("entry network cache lookup", "cache_hit", cf.IsClientEdgeIP(p.IP), "network_tag", entryNetworkTag(network), "network_identity_kind", map[bool]string{true: "stable_hint", false: "physical_identity"}[m.hasStableEntryIdentity()])
	if !cf.IsClientEdgeIP(p.IP) {
		return m.prepareQuickEntry(ctx, network, relay, "", "auto", nil, true)
	}
	for _, ip := range append([]string{p.IP}, p.Candidates...) {
		if cf.IsClientEdgeIP(ip) && !slices.Contains(selection.ips, ip) {
			selection.ips = append(selection.ips, ip)
		}
	}
	selection.ips = limitQuickCandidates(selection.ips, 4)
	m.setSmartState("正在连接 Cloudflare 入口")
	return withSmartDestination(ctx, selection), nil
}

func (m *Manager) prepareQuickEntry(ctx context.Context, network, relay, preferredColo, family string, exclude []string, smart bool) (context.Context, error) {
	m.setSmartState("正在快速筛选入口")
	out, err := m.quickSmartEntries(ctx, network, relay, preferredColo, family, exclude)
	if err != nil {
		return ctx, err
	}
	ips := out.Candidates[:min(4, len(out.Candidates))]
	if !m.measurementActive.Load() {
		ips = limitQuickCandidates(out.Candidates, 4)
	}
	selection := &cfDialSelection{ips: ips, network: network, quick: &out}
	m.setSmartState("正在连接 Cloudflare 入口")
	if smart {
		return withSmartDestination(ctx, selection), nil
	}
	return context.WithValue(ctx, cloudflareDestinationKey{}, selection), nil
}

func withSmartDestination(ctx context.Context, selection *cfDialSelection) context.Context {
	return context.WithValue(context.WithValue(ctx, cloudflareDestinationKey{}, selection), sharedRelayDialKey{}, sharedRelayDial{})
}

func meanEntryUpload(samples []cf.Sample, ip string) float64 {
	var count int
	var sum float64
	for _, sample := range samples {
		if sample.IP == ip && sample.Complete {
			count++
			sum += sample.Mbps
		}
	}
	if count == 0 {
		return 0
	}
	return sum / float64(count)
}

func smartDuplexScore(out CloudflareEntryStatus, ip string) (download, score float64, ok bool) {
	rounds := out.Rounds
	if rounds == 0 {
		rounds = 2
	}
	count := 0
	for _, sample := range out.Samples {
		if sample.IP != ip {
			continue
		}
		if !sample.Complete || sample.Mbps <= 0 {
			return 0, 0, false
		}
		count++
		download += sample.Mbps
	}
	if count != rounds {
		return 0, 0, false
	}
	count = 0
	for _, sample := range out.UploadSamples {
		if sample.IP != ip {
			continue
		}
		if !sample.Complete || sample.Mbps <= 0 {
			return 0, 0, false
		}
		count++
	}
	if count != rounds {
		return 0, 0, false
	}
	download /= float64(rounds)
	return download, cf.DuplexScore(download, meanEntryUpload(out.UploadSamples, ip)), true
}
func smartBetter(out CloudflareEntryStatus, current, next string) bool {
	nd, ns, nok := smartDuplexScore(out, next)
	od, os, ook := smartDuplexScore(out, current)
	return nok && (!ook || (nd >= od && ns >= os*1.25)) && current != next
}
func (m *Manager) optimizeSmart(ctx context.Context, reason string, background bool, report func(CloudflareEntryStatus) error) (failure error) {
	if background && m.cellularEnabled() {
		m.setSmartState("已暂停自动入口优选（节省流量）")
		return nil
	}
	if background {
		ctx = context.WithValue(ctx, automaticEntrySelectionKey{}, true)
	}
	if !m.smartRunning.CompareAndSwap(false, true) {
		return errors.New("智能入口优化正在进行")
	}
	defer m.smartRunning.Store(false)
	cfg, e := m.store.Load()
	if e != nil {
		return e
	}
	if cfg == nil {
		return errors.New("请先登录 NAS")
	}
	mode, e := m.smartMode(cfg.FNID)
	if e != nil {
		return e
	}
	if mode != "smart" {
		return errors.New("当前为手动模式")
	}
	network := m.smartNetwork()
	p, e := m.smartProfile(cfg.FNID, network)
	if e != nil {
		return e
	}
	bridge, ok := m.bridge.(*RelayBridge)
	if !ok {
		return errors.New("当前转发不支持智能切换")
	}
	current := bridge.CloudflareDestination()
	if current == "" {
		current = p.IP
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	m.smartMu.Lock()
	m.smartCancel = cancel
	m.smartState = "正在后台优选入口"
	m.smartMu.Unlock()
	defer func() {
		cellular := m.cellularEnabled()
		m.smartMu.Lock()
		m.smartCancel = nil
		m.smartState = "等待低流量时复核"
		if cellular {
			m.smartState = "已暂停自动入口优选（节省流量）"
		}
		if background && cellular {
			m.smartMu.Unlock()
			return
		}
		if m.smartNextNetwork != network || m.smartNextNAS != cfg.FNID {
			m.smartFailures = 0
		}
		m.smartNextNetwork = network
		m.smartNextNAS = cfg.FNID
		cooldown := 30 * time.Minute
		if failure != nil {
			m.smartFailures++
			cooldown *= time.Duration(1 << min(m.smartFailures-1, 3))
		} else {
			m.smartFailures = 0
		}
		m.smartNext = time.Now().Add(cooldown)
		m.smartMu.Unlock()
	}()
	if background {
		done := make(chan struct{})
		defer func() { cancel(); <-done }()
		go func() {
			defer close(done)
			tick := time.NewTicker(10 * time.Second)
			defer tick.Stop()
			tx, rx, _ := bridge.SharedTraffic()
			for {
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
					nt, nr, alive := bridge.SharedTraffic()
					if !alive || nt < tx || nr < rx {
						tx, rx = nt, nr
						continue
					}
					if nt-tx > 640*1024 || nr-rx > 640*1024 {
						cancel()
						return
					}
					tx, rx = nt, nr
				}
			}
		}()
	}
	var out CloudflareEntryStatus
	e = m.measureSmartEntry(ctx, func(row CloudflareEntryStatus) error {
		out = row
		if row.Stage == "completed" {
			return nil
		}
		return report(row)
	}, false, current)
	if e != nil {
		m.smartRecord(cfg.FNID, reason, current, "", "未切换："+e.Error())
		return e
	}
	if out.ApplyBlocked || out.Outcome == "inconclusive" {
		message := out.Error
		if message == "" {
			message = out.Message
		}
		if message == "" {
			message = "本次未完成入口测速"
		}
		m.smartRecord(cfg.FNID, reason, current, "", "未切换："+message)
		return errors.New(message)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !m.measurementActive.CompareAndSwap(false, true) {
		return errors.New("其他测速已开始，保留当前入口")
	}
	defer m.measurementActive.Store(false)
	if network == "" || m.smartNetwork() != network {
		return errors.New("网络已变化，保留当前入口")
	}
	mode, e = m.smartMode(cfg.FNID)
	if e != nil {
		return e
	}
	if mode != "smart" {
		return errors.New("入口模式已变化")
	}
	next := out.Settings.IP
	switched := false
	if !out.ApplyBlocked && out.Stage == "completed" && next != "" && (current == "" || smartBetter(out, current, next)) {
		m.cfEntryEdit.Lock()
		defer m.cfEntryEdit.Unlock()
		mode, e = m.smartMode(cfg.FNID)
		if e != nil {
			return e
		}
		if mode != "smart" || ctx.Err() != nil {
			return errors.New("入口模式或优化任务已变化，取消切换")
		}

		m.operation.Lock()
		latest, readErr := m.store.Load()
		if readErr != nil || latest == nil || latest.FNID != cfg.FNID || m.smartNetwork() != network {
			m.operation.Unlock()
			return errors.New("连接已变化，取消切换")
		}
		if m.Status().Path == "cloudflare" {
			change, stop := context.WithTimeout(ctx, 12*time.Second)
			e = bridge.SwitchCloudflare(change, next)
			stop()
			if e == nil {
				m.lastRelayIdentity = strings.TrimSuffix(m.lastRelayIdentity, "shared:"+current) + "shared:" + next
				switched = true
			}
		} else {
			switched = true
		}
		m.operation.Unlock()
		if e != nil {
			m.smartRecord(cfg.FNID, reason, current, next, "切换失败："+e.Error(), out)
			return e
		}
	}
	chosen := current
	if switched {
		chosen = next
	}
	if chosen != "" {
		if out.Locations[chosen] == "" {
			trace, stop := context.WithTimeout(ctx, 2*time.Second)
			colo, _ := cf.Trace(trace, cf.PublicSpeedHost, chosen)
			stop()
			if colo != "" {
				if out.Locations == nil {
					out.Locations = map[string]string{}
				}
				out.Locations[chosen] = colo
			}
		}
		if e = m.saveSmartProfile(cfg.FNID, network, chosen, out, !out.ApplyBlocked && out.Stage == "completed" && out.Outcome != "inconclusive"); e != nil {
			return e
		}
	}
	outcome := "保留当前入口"
	if switched {
		outcome = "已切换"
	}
	m.smartRecord(cfg.FNID, reason, current, chosen, outcome, out)
	out.Stage = "completed"
	view, _ := m.smartView(cfg.FNID)
	out.Smart = &view
	return report(out)
}
func (m *Manager) OptimizeSmartCloudflare(ctx context.Context, report func(CloudflareEntryStatus) error) error {
	return m.optimizeSmart(ctx, "手动发起优化", false, report)
}

func (m *Manager) runSmartEntries(ctx context.Context) {
	if !m.smartSupported {
		return
	}
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	var tx, rx uint64
	var quiet, checks, bad int
	var baseline time.Duration
	lastNetwork := ""
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			cfg, e := m.store.Load()
			if e != nil || cfg == nil {
				continue
			}
			if m.cellularEnabled() {
				quiet = 0
				checks = 0
				bad = 0
				baseline = 0
				lastNetwork = ""
				m.setSmartState("已暂停自动入口优选（节省流量）")
				continue
			}
			mode, e := m.smartMode(cfg.FNID)
			if e != nil || mode != "smart" || m.Status().Path != "cloudflare" || m.measurementActive.Load() {
				quiet = 0
				checks = 0
				bad = 0
				continue
			}
			bridge, ok := m.bridge.(*RelayBridge)
			if !ok {
				continue
			}
			nt, nr, alive := bridge.SharedTraffic()
			network := m.smartNetwork()
			if !alive || network != lastNetwork || nt < tx || nr < rx {
				lastNetwork = network
				tx, rx = nt, nr
				quiet = 0
				checks = 0
				bad = 0
				baseline = 0
				continue
			}
			idle := nt-tx <= 640*1024 && nr-rx <= 640*1024
			tx, rx = nt, nr
			if !idle {
				quiet = 0
				checks = 0
				bad = 0
				continue
			}
			quiet++
			if quiet < 6 {
				continue
			}
			// A quick connection may have selected only by reachability. Wait
			// for a real connected, idle channel before running the full engine.
			profile, profileErr := m.smartProfile(cfg.FNID, network)
			m.smartMu.Lock()
			pendingDue := network != m.smartNextNetwork || cfg.FNID != m.smartNextNAS || time.Now().After(m.smartNext)
			pending := m.pendingEntry
			m.smartMu.Unlock()
			if profileErr == nil && pending == (pendingEntryMeasurement{fn: cfg.FNID, network: network, ip: profile.IP}) &&
				profile.IP != "" && profile.IP == bridge.CloudflareDestination() && profile.Optimized == "" && pendingDue {
				_ = m.optimizeSmart(ctx, "连接后空闲优化", true, func(CloudflareEntryStatus) error { return nil })
				quiet = 0
				continue
			}
			reason := ""
			check, stop := context.WithTimeout(ctx, 5*time.Second)
			rtt, err := bridge.SharedPing(check)
			stop()
			checks++
			m.logger.Info("Cloudflare WSS quality observed", "rtt_ms", rtt.Milliseconds(), "baseline_ms", baseline.Milliseconds(), "healthy", err == nil, "tx_bytes", nt, "rx_bytes", nr)
			if err != nil || (baseline > 0 && rtt > 2*baseline && rtt-baseline > 100*time.Millisecond) {
				bad++
			} else {
				if baseline == 0 {
					baseline = rtt
				} else {
					baseline = (baseline*7 + rtt) / 8
				}
				bad = 0
			}
			if checks >= 3 {
				if bad >= 3 {
					reason = "低流量时链路响应异常"
				}
				quiet = 0
				checks = 0
				bad = 0
			}
			m.smartMu.Lock()
			due := network != m.smartNextNetwork || cfg.FNID != m.smartNextNAS || time.Now().After(m.smartNext)
			m.smartMu.Unlock()
			if reason != "" && due {
				_ = m.optimizeSmart(ctx, reason, true, func(CloudflareEntryStatus) error { return nil })
				quiet = 0
			}
		}
	}
}

func (m *Manager) observeSmartMeasurement(row CloudflareEntryStatus) {
	switch row.Stage {
	case "screening":
		m.setSmartState(fmt.Sprintf("正在筛选入口 · %d/%d · 可用 %d", row.ScreenChecked, row.ScreenTotal, row.ScreenAvailable))
	case "testing":
		direction := "下载"
		if row.Direction == "upload" {
			direction = "上传"
		}
		speed := "等待响应"
		if row.Mbps > 0 {
			speed = fmt.Sprintf("%.2f Mbps", row.Mbps)
		}
		m.setSmartState(fmt.Sprintf("正在测试入口 %d/%d · %s · %s · %s · %.1f/%.0f s", row.Candidate, row.Total, row.CurrentIP, direction, speed, float64(row.ElapsedMS)/1000, float64(row.TargetSampleMS)/1000))
	case "completed":
		m.setSmartState("正在处理测速结果")
	}
}

func (m *Manager) measureSmartEntry(ctx context.Context, report func(CloudflareEntryStatus) error, held bool, current string) error {
	if automatic, _ := ctx.Value(automaticEntrySelectionKey{}).(bool); automatic {
		if m.cellularEnabled() {
			return errors.New("已启用节省流量，已停止自动入口优选")
		}
		watching, cancel := context.WithCancelCause(ctx)
		ctx = watching
		done := make(chan struct{})
		go func() {
			defer close(done)
			tick := time.NewTicker(time.Second)
			defer tick.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
					if m.cellularEnabled() {
						cancel(errors.New("已启用节省流量，已停止自动入口优选"))
						return
					}
				}
			}
		}()
		defer func() { cancel(context.Canceled); <-done }()
	}

	defer func() {
		m.smartMu.Lock()
		m.smartProgress = nil
		m.smartMu.Unlock()
	}()

	forward := report
	report = func(row CloudflareEntryStatus) error {
		m.observeSmartMeasurement(row)
		if row.Stage == "testing" {
			// Store the emitted snapshot, which owns its sample slices.
			m.smartMu.Lock()
			m.smartProgress = &row
			m.smartMu.Unlock()
		}
		return forward(row)
	}
	var err error
	if m.smartMeasure != nil {
		err = m.smartMeasure(ctx, report, held, current)
	} else {
		err = m.optimizeCFEntry(ctx, report, held, current)
	}
	if err != nil && context.Cause(ctx) != nil {
		return context.Cause(ctx)
	}
	return err
}

// A user-started link test already owns the measurement lease. Prepare a usable
// relay without nesting another full speed test; schedule optimization after it.
func (m *Manager) hasStableEntryIdentity() bool {
	s, err := m.probe.Snapshot()
	return err == nil && s.EntryIdentity != ""
}
