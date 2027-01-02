package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rectcircle/fn-connect-private-network/internal/client"
	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

const (
	methodEntrySelection          = "entry-selection"
	methodCloudflareEntry         = "cloudflare-entry"
	methodCloudflareAddress       = "cloudflare-address"
	methodPrepareCloudflareEntry  = "prepare-cloudflare-entry"
	methodSetCloudflareEntry      = "set-cloudflare-entry"
	methodPrepareEntryApplication = "prepare-entry-application"
	methodOptimizeCloudflareEntry = "optimize-cloudflare-entry"
	methodOptimizeSmartCloudflare = "optimize-smart-cloudflare"
	methodMeasurementPreview      = "measurement-preview"
)

var allSpeedTestLinks = []string{"ipv6", "fn-connect", "cloudflare", "cloudflare-http"}

var entrySelectionModes = []string{"auto", "performance", "saving", "manual", "dns"}

type speedTestSnapshot struct {
	client.SpeedTestStatus
	View cf.MeasurementView `json:"view"`
}

// Link settings pure helpers.

func defaultLinkSettings(fnID string) client.LinkSettings {
	return client.LinkSettings{
		FNID:  fnID,
		Links: client.DefaultLinkPreferences(),
	}
}

func toggleLinkPreference(links []client.LinkPreference, link string, enabled bool) []client.LinkPreference {
	next := slices.Clone(links)
	for i := range next {
		if next[i].Link == link {
			next[i].Enabled = enabled
			break
		}
	}
	return next
}

func moveLinkPreference(links []client.LinkPreference, index, delta int) ([]client.LinkPreference, bool) {
	target := index + delta
	if index < 0 || index >= len(links) || target < 0 || target >= len(links) {
		return links, false
	}
	next := slices.Clone(links)
	next[index], next[target] = next[target], next[index]
	return next, true
}

func fetchLinkSettings(ctx context.Context, backend daemonClient) (client.LinkSettings, error) {
	var out client.LinkSettings
	err := backend.Call(ctx, client.MethodLinkSettings, nil, &out)
	return out, err
}

func saveLinkSettings(ctx context.Context, backend daemonClient, settings client.LinkSettings) (client.LinkSettings, error) {
	var out client.LinkSettings
	err := backend.Call(ctx, client.MethodSetLinkSettings, settings, &out)
	return out, err
}

// Cloudflare entry & smart selection IPC helpers.

func fetchEntrySelection(ctx context.Context, backend daemonClient) (client.EntrySelectionView, error) {
	var out client.EntrySelectionView
	err := backend.Call(ctx, methodEntrySelection, nil, &out)
	return out, err
}

func setEntrySelectionMode(ctx context.Context, backend daemonClient, fnID, mode string) (client.EntrySelectionView, error) {
	var out client.EntrySelectionView
	params := map[string]string{"fnId": fnID, "mode": mode}
	err := backend.Call(ctx, methodEntrySelection, params, &out)
	return out, err
}

func fetchCloudflareEntry(ctx context.Context, backend daemonClient) (client.EntrySnapshot, error) {
	var out client.EntrySnapshot
	err := backend.Call(ctx, methodCloudflareEntry, map[string]bool{"localOnly": true}, &out)
	return out, err
}

func editCloudflareAddress(ctx context.Context, backend daemonClient, draft cf.AddressDraft) (cf.AddressEditor, error) {
	var out cf.AddressEditor
	err := backend.Call(ctx, methodCloudflareAddress, draft, &out)
	return out, err
}

func prepareCloudflareEntry(ctx context.Context, backend daemonClient, fnID string, draft cf.AddressDraft) (client.EntryEditPreview, error) {
	var out client.EntryEditPreview
	req := client.EntryEditRequest{FNID: fnID, Address: draft}
	err := backend.Call(ctx, methodPrepareCloudflareEntry, req, &out)
	return out, err
}

func saveCloudflareEntry(ctx context.Context, backend daemonClient, req client.CloudflareEntryRequest) (client.EntrySnapshot, error) {
	var out client.EntrySnapshot
	err := backend.Call(ctx, methodSetCloudflareEntry, req, &out)
	return out, err
}

func prepareEntryApplication(ctx context.Context, backend daemonClient, fnID, ip, testedAt string) (client.EntryApplicationPreview, error) {
	var out client.EntryApplicationPreview
	req := client.EntryApplicationSelection{FNID: fnID, IP: ip, TestedAt: testedAt}
	err := backend.Call(ctx, methodPrepareEntryApplication, req, &out)
	return out, err
}

func streamOptimizeEntry(ctx context.Context, backend daemonClient, method string, onUpdate func(client.EntrySnapshot)) (client.EntrySnapshot, error) {
	if method == "" {
		method = methodOptimizeCloudflareEntry
	}
	var last client.EntrySnapshot
	err := backend.Stream(ctx, method, nil, func(raw json.RawMessage) (bool, error) {
		var snap client.EntrySnapshot
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &snap); err != nil {
				return true, err
			}
			last = snap
			if onUpdate != nil {
				onUpdate(snap)
			}
		}
		done := snap.Stage == "complete" || snap.Stage == "completed" || snap.Stage == "failed" || snap.Stage == "canceled" || snap.Outcome != ""
		return done, nil
	})
	return last, err
}

func streamOptimizeCloudflareEntry(ctx context.Context, backend daemonClient, smart bool, onUpdate func(client.CloudflareEntryStatus)) (client.CloudflareEntryStatus, error) {
	method := methodOptimizeCloudflareEntry
	if smart {
		method = methodOptimizeSmartCloudflare
	}
	last, err := streamOptimizeEntry(ctx, backend, method, func(snap client.EntrySnapshot) {
		if onUpdate != nil {
			onUpdate(snap.CloudflareEntryStatus)
		}
	})
	return last.CloudflareEntryStatus, err
}

// Speedtest & measurement preview helpers.

func fetchMeasurementPreview(ctx context.Context, backend daemonClient, kind, link string) (client.MeasurementPreview, error) {
	var out client.MeasurementPreview
	req := client.MeasurementPreviewRequest{Kind: kind, Link: link}
	err := backend.Call(ctx, methodMeasurementPreview, req, &out)
	return out, err
}

func streamSpeedTest(ctx context.Context, backend daemonClient, target string, onUpdate func(speedTestSnapshot)) (speedTestSnapshot, error) {
	var last speedTestSnapshot
	req := client.SpeedTestRequest{Link: target}
	err := backend.Stream(ctx, client.MethodSpeedTest, req, func(raw json.RawMessage) (bool, error) {
		var snap speedTestSnapshot
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &snap); err != nil {
				return true, err
			}
			last = snap
			if onUpdate != nil {
				onUpdate(snap)
			}
		}
		done := !snap.Active && (snap.Outcome != "" || snap.Stage == "complete" || snap.Stage == "completed" || snap.Stage == "failed" || snap.Stage == "canceled" || snap.Error != "")
		return done, nil
	})
	return last, err
}

// formatSpeedTestFailures mirrors apps/macos/FnCPNApp.swift LinkSettingsController.render:
// when a speedtest finishes, any per-link failures reported in view.rows (or
// SpeedTestStatus.Results as fallback) are surfaced as localized failure lines
// instead of silently leaving "—" cells with no explanation.
func formatSpeedTestFailures(snap speedTestSnapshot, tr func(string) string) string {
	var failures []string
	if len(snap.View.Rows) > 0 {
		for _, row := range snap.View.Rows {
			if row.State != "failed" {
				continue
			}
			reason := strings.TrimSpace(row.Status)
			if reason != "" {
				reason = tr(reason)
			} else if strings.TrimSpace(row.Detail) != "" {
				reason = strings.TrimSpace(row.Detail)
			} else {
				reason = tr("测速失败")
			}
			failures = append(failures, speedTestLinkLabel(row.ID, tr)+" · "+reason)
		}
		return strings.Join(failures, "\n")
	}
	for _, r := range snap.Results {
		if r.Outcome != "failed" && r.Outcome != "unavailable" && strings.TrimSpace(r.Error) == "" {
			continue
		}
		raw := strings.TrimSpace(r.Error + r.Message)
		reason := cf.FailureSummary(raw)
		if reason != "" {
			reason = tr(reason)
		} else if raw != "" {
			reason = raw
		} else {
			reason = tr("测速失败")
		}
		failures = append(failures, speedTestLinkLabel(r.Link, tr)+" · "+reason)
	}
	return strings.Join(failures, "\n")
}

// Speedtest link selector helpers.

func toggleSpeedTestTarget(selected []string, link string) []string {
	if slices.Contains(selected, link) {
		if len(selected) <= 1 {
			return slices.Clone(selected)
		}
		out := make([]string, 0, len(selected)-1)
		for _, item := range selected {
			if item != link {
				out = append(out, item)
			}
		}
		return out
	}
	out := make([]string, 0, len(selected)+1)
	for _, candidate := range allSpeedTestLinks {
		if candidate == link || slices.Contains(selected, candidate) {
			out = append(out, candidate)
		}
	}
	return out
}

func speedTestTargetParam(selected []string) string {
	if len(selected) == 0 {
		return strings.Join(allSpeedTestLinks, ",")
	}
	if len(selected) == 1 {
		return selected[0]
	}
	return strings.Join(selected, ",")
}

func findSpeedTestResult(results []client.SpeedTestResult, link string) (client.SpeedTestResult, bool) {
	for _, r := range results {
		if r.Link == link {
			return r, true
		}
	}
	return client.SpeedTestResult{}, false
}

func speedTestTargetSummary(selected []string, tr func(string) string) string {
	if len(selected) == 0 {
		return tr("选择测试链路")
	}
	if len(selected) == len(allSpeedTestLinks) {
		return tr("全部链路")
	}
	if len(selected) == 1 {
		return speedTestLinkLabel(selected[0], tr)
	}
	return strings.ReplaceAll(tr("已选择 {0} 条链路"), "{0}", fmt.Sprintf("%d", len(selected)))
}

func speedTestLinkLabel(key string, tr func(string) string) string {
	switch key {
	case "local":
		return tr("局域网")
	case "ipv6":
		return tr("IPv6 直连")
	case "fn-connect":
		return tr("FN Connect 中继")
	case "cloudflare":
		return tr("Cloudflare WSS/WG")
	case "cloudflare-http":
		return tr("Cloudflare HTTP 裸测试")
	default:
		return key
	}
}

func entryModeLabel(mode string, tr func(string) string) string {
	return entryModeLabelWithTitles(mode, nil, tr)
}

func entryModeLabelWithTitles(mode string, titles []string, tr func(string) string) string {
	for i, m := range entrySelectionModes {
		if m == mode && i < len(titles) && titles[i] != "" {
			return tr(titles[i])
		}
	}
	switch mode {
	case "auto":
		return tr("自动（普通网络）")
	case "performance":
		return tr("优先性能")
	case "saving", "data-saver":
		return tr("节省流量")
	case "manual":
		return tr("手动指定")
	case "dns":
		return tr("DNS 解析")
	default:
		return mode
	}
}

func formatEntryMetricRow(row cf.MeasurementRow, tr func(string) string) string {
	parts := make([]string, 0, 5)
	if row.IP != "" {
		parts = append(parts, row.IP)
	}
	if row.Location != "" {
		parts = append(parts, row.Location)
	}
	if row.Download != nil {
		parts = append(parts, tr("下载")+" "+fmt.Sprintf("%.2f Mbps", *row.Download))
	}
	if row.Upload != nil {
		parts = append(parts, tr("上传")+" "+fmt.Sprintf("%.2f Mbps", *row.Upload))
	}
	if row.Status != "" {
		parts = append(parts, tr(row.Status))
	}
	return strings.Join(parts, " · ")
}

func defaultRecommendedCandidate(rows []cf.MeasurementRow) string {
	for _, r := range rows {
		if r.Recommended && r.Eligible && r.IP != "" {
			return r.IP
		}
	}
	for _, r := range rows {
		if r.Eligible && r.IP != "" {
			return r.IP
		}
	}
	return ""
}

func isCandidateEligible(rows []cf.MeasurementRow, ip string) bool {
	if ip == "" {
		return false
	}
	for _, r := range rows {
		if r.IP == ip {
			return r.Eligible
		}
	}
	return false
}

// Speedtest 18-stage localization & stage-specific metric helpers
// (aligned with apps/macos/FnCPNApp.swift SpeedTestCanvas).

const defaultSpeedTestWindowMS = 8000.0

func speedTestStageLabel(stage string, tr func(string) string) string {
	key := ""
	switch strings.TrimSpace(stage) {
	case "", "idle":
		key = "选择链路开始测速"
	case "preparing":
		key = "准备测试"
	case "checking":
		key = "检查链路条件"
	case "failed":
		key = "测试失败"
	case "queued":
		key = "等待连接任务"
	case "connecting":
		key = "正在建立真实链路"
	case "verifying":
		key = "正在验证 NAS"
	case "latency":
		key = "正在测试延迟"
	case "download":
		key = "正在测试下载"
	case "upload":
		key = "正在测试上传"
	case "upload-warmup":
		key = "正在预热上传"
	case "upload-waiting":
		key = "等待 NAS 接收数据"
	case "upload-confirming":
		key = "等待 NAS 完成确认"
	case "upload-complete":
		key = "上传完成"
	case "restoring":
		key = "正在恢复正常选路"
	case "completed", "complete":
		key = "测速完成"
	case "canceled":
		key = "测速已取消"
	case "canceling":
		key = "正在取消"
	default:
		return stage
	}
	if tr != nil {
		return tr(key)
	}
	return key
}

func speedTestStageMetric(st client.SpeedTestStatus) string {
	switch strings.TrimSpace(st.Stage) {
	case "latency":
		return fmt.Sprintf("%.1f ms", st.RTTMS)
	case "download", "upload", "upload-complete":
		return fmt.Sprintf("%.2f Mbps", st.Mbps)
	case "upload-warmup", "upload-waiting", "upload-confirming":
		return ""
	default:
		return ""
	}
}

func isSameSpeedTestStageFamily(oldStage, newStage string) bool {
	if oldStage == newStage {
		return true
	}
	return strings.HasPrefix(oldStage, "upload") && strings.HasPrefix(newStage, "upload")
}

// Throughput point history for real-time speedtest canvas rendering.

type throughputPoint struct {
	ElapsedMS float64
	Mbps      float64
}

type throughputBuffer struct {
	mu        sync.Mutex
	points    []throughputPoint
	lastSeq   uint64
	hasSeq    bool
	lastLink  string
	lastStage string
}

func (b *throughputBuffer) reset() {
	b.mu.Lock()
	b.points = nil
	b.lastSeq = 0
	b.hasSeq = false
	b.lastLink = ""
	b.lastStage = ""
	b.mu.Unlock()
}

// record updates the sliding-window throughput buffer from a live SpeedTestStatus
// frame: resets on link or stage-family transitions (keeping upload* continuous),
// deduplicates by Sequence, ignores non-throughput stages, and trims to
// TargetSampleMS (default 8000ms) while retaining one anchor point at/before
// cutoff for left-boundary linear interpolation.
func (b *throughputBuffer) record(st client.SpeedTestStatus) []throughputPoint {
	b.mu.Lock()
	defer b.mu.Unlock()

	if (b.lastStage != "" && !isSameSpeedTestStageFamily(b.lastStage, st.Stage)) ||
		(b.lastLink != "" && b.lastLink != st.Link) {
		b.points = nil
	}
	b.lastLink = st.Link
	b.lastStage = st.Stage

	if st.Sequence > 0 && b.hasSeq && st.Sequence == b.lastSeq {
		return slices.Clone(b.points)
	}
	if st.Sequence > 0 {
		b.lastSeq = st.Sequence
		b.hasSeq = true
	}

	if st.Stage == "download" || st.Stage == "upload" {
		elapsed := float64(st.SampleElapsedMS)
		if elapsed > 0 && (len(b.points) == 0 || elapsed > b.points[len(b.points)-1].ElapsedMS) {
			mbps := st.Mbps
			if mbps < 0 {
				mbps = 0
			}
			b.points = append(b.points, throughputPoint{ElapsedMS: elapsed, Mbps: mbps})
			window := float64(st.TargetSampleMS)
			if window <= 0 {
				window = defaultSpeedTestWindowMS
			}
			cutoff := elapsed - window
			if cutoff < 0 {
				cutoff = 0
			}
			for len(b.points) > 1 && b.points[1].ElapsedMS <= cutoff {
				b.points = b.points[1:]
			}
		}
	}
	return slices.Clone(b.points)
}

func (b *throughputBuffer) snapshot() []throughputPoint {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.points)
}

// windowThroughputPoints returns the sliding window origin, window duration,
// and points with left-boundary linear interpolation applied when the leading
// anchor point falls before origin.
func windowThroughputPoints(pts []throughputPoint, targetSampleMS int64) (originMS, windowMS float64, out []throughputPoint) {
	windowMS = float64(targetSampleMS)
	if windowMS <= 0 {
		windowMS = defaultSpeedTestWindowMS
	}
	if len(pts) == 0 {
		return 0, windowMS, nil
	}
	lastElapsed := pts[len(pts)-1].ElapsedMS
	originMS = lastElapsed - windowMS
	if originMS < 0 {
		originMS = 0
	}
	out = make([]throughputPoint, 0, len(pts))
	for i, sample := range pts {
		elapsed := sample.ElapsedMS
		rate := sample.Mbps
		if elapsed < originMS && i+1 < len(pts) {
			next := pts[i+1]
			if next.ElapsedMS > elapsed {
				rate += (next.Mbps - rate) * (originMS - elapsed) / (next.ElapsedMS - elapsed)
			}
			elapsed = originMS
		}
		if elapsed < originMS {
			elapsed = originMS
		}
		out = append(out, throughputPoint{ElapsedMS: elapsed, Mbps: rate})
	}
	return originMS, windowMS, out
}

// Formatting & diagnostics helpers.

func formatLatencyMS(v *float64) string {
	if v == nil {
		return "—"
	}
	return fmt.Sprintf("%.1f ms", *v)
}

func formatMbps(v *float64) string {
	if v == nil {
		return "—"
	}
	return fmt.Sprintf("%.1f Mbps", *v)
}

func formatEntryTime(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "—"
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.Local().Format("2006-01-02 15:04")
	}
	return raw
}

func formatDirectSummary(direct model.DirectDiagnostics, tr func(string) string) string {
	switch strings.ToLower(strings.TrimSpace(direct.Reason)) {
	case "connected", "direct":
		if direct.Endpoint != "" {
			return tr("已建立 UDP 直连") + " · " + direct.Endpoint
		}
		return tr("已建立 UDP 直连")
	case "local":
		return tr("同一局域网，无需隧道")
	case "checking", "probing":
		return tr("正在检测")
	case "no_ipv6", "no-ipv6", "no_local_ipv6":
		return tr("本机网络不支持 IPv6")
	case "nas_no_ipv6", "no_candidates":
		return tr("NAS 未提供可用的公网 IPv6")
	case "nas_disabled":
		return tr("NAS 已禁用公网 IPv6 访问")
	case "handshake_failed":
		return tr("UDP 握手未通过，已回退中继")
	case "discovery_failed":
		return tr("地址发现失败，已使用中继")
	case "waiting":
		return tr("等待下一次直连检测")
	case "":
		if direct.Endpoint != "" {
			return direct.Endpoint
		}
		return tr("尚未检测")
	default:
		return direct.Reason
	}
}

func formatPrivilegedStatus(diag model.ClientDiagnostics, tr func(string) string) string {
	if diag.PrivilegedActive {
		return tr("已就绪")
	}
	if diag.PrivilegedDegraded {
		return tr("降级运行")
	}
	if diag.PrivilegedAvailable {
		return tr("可用")
	}
	return tr("不可用")
}

// privilegedServiceNeedsRepair reports whether the Windows privileged helper
// service requires repair. Aligned with native Windows UI (main.cpp:
// `g_configured && !g_privilegedAvailable`) and formatPrivilegedStatus:
// only show repair when the service is degraded or unavailable, never when it
// is already active ("已就绪") or installed and available ("可用").
func privilegedServiceNeedsRepair(diag model.ClientDiagnostics) bool {
	if diag.PrivilegedActive {
		return false
	}
	return diag.PrivilegedDegraded || !diag.PrivilegedAvailable
}

// effectiveDiagnostics overlays live watch-client-status fields (especially
// LastError and DNS.LastError) onto the latest diagnose snapshot so the
// diagnostics box reflects connection/probe/DNS failures immediately without
// waiting for a follow-up diagnose RPC round trip.
func effectiveDiagnostics(diag model.ClientDiagnostics, st model.ClientStatus) model.ClientDiagnostics {
	if st.State != "" {
		diag.Status.State = st.State
		diag.Status.LastError = st.LastError
		diag.Status.DNS.LastError = st.DNS.LastError
	} else {
		if diag.Status.LastError == nil && st.LastError != nil {
			diag.Status.LastError = st.LastError
		}
		if diag.Status.DNS.LastError == nil && st.DNS.LastError != nil {
			diag.Status.DNS.LastError = st.DNS.LastError
		}
	}
	return diag
}

// diagnosticsHasError reports whether the diagnostics area currently contains
// any error/failure entry (operationError, status.lastError, dns.lastError,
// direct.lastError, or diag.Errors) so the summary renders in danger red.
func diagnosticsHasError(diag model.ClientDiagnostics, opErr string) bool {
	if strings.TrimSpace(opErr) != "" {
		return true
	}
	if diag.Status.LastError != nil || diag.Status.DNS.LastError != nil || diag.Direct.LastError != nil {
		return true
	}
	for _, e := range diag.Errors {
		if e != nil && (strings.TrimSpace(e.Message) != "" || strings.TrimSpace(e.Detail) != "" || e.Code != "") {
			return true
		}
	}
	return false
}

// speedTestDiagramVisible reports whether the live speedtest topology/animation
// canvas should be rendered. Aligned with legacy FnCPNApp.swift (canvas.isHidden = !active):
// visible only while a speedtest is actively running; hidden in idle, canceled, failed, and completed states.
func speedTestDiagramVisible(running bool, st client.SpeedTestStatus) bool {
	return running || st.Active
}

func formatDiagnosticsJSON(diag model.ClientDiagnostics, opErr string) string {
	payload := map[string]any{
		"diagnostics": diag,
	}
	if opErr != "" {
		payload["operationError"] = opErr
	}
	raw, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return "{}"
	}
	return string(raw)
}

func formatDiagnosticsSummary(diag model.ClientDiagnostics, opErr string, tr func(string) string) string {
	var lines []string
	seen := make(map[string]struct{})
	appendUnique := func(line string) {
		clean := strings.TrimSpace(line)
		if clean == "" {
			return
		}
		if _, ok := seen[clean]; ok {
			return
		}
		seen[clean] = struct{}{}
		lines = append(lines, clean)
	}

	// Aligned with legacy macOS FnCPNApp.swift errorValue composition:
	// connectionDetails -> operationError / status.lastError -> dns.lastError
	// -> IPv6 direct.lastError -> diag.Errors -> UDP endpoint -> IPv6 candidates -> lanOverlap.
	for _, detail := range diag.ConnectionDetails {
		appendUnique(detail)
	}
	if opErr != "" {
		appendUnique(opErr)
	}
	if diag.Status.LastError != nil {
		appendUnique(describeError(diag.Status.LastError, tr))
	}
	if diag.Status.DNS.LastError != nil {
		appendUnique(describeError(diag.Status.DNS.LastError, tr))
	}
	if diag.Direct.LastError != nil {
		if directErr := strings.TrimSpace(describeError(diag.Direct.LastError, tr)); directErr != "" {
			appendUnique("IPv6: " + directErr)
		}
	}
	for _, e := range diag.Errors {
		if e != nil {
			appendUnique(describeError(e, tr))
		}
	}
	if diag.Direct.Endpoint != "" {
		appendUnique("UDP " + diag.Direct.Endpoint)
	}
	if strings.ToLower(strings.TrimSpace(diag.Direct.Reason)) != "disabled" &&
		(diag.Direct.CandidateCount > 0 || diag.Direct.AttemptCount > 0) {
		tpl := tr("IPv6 候选 {0}，已尝试 {1}")
		tpl = strings.ReplaceAll(tpl, "{0}", fmt.Sprintf("%d", diag.Direct.CandidateCount))
		tpl = strings.ReplaceAll(tpl, "{1}", fmt.Sprintf("%d", diag.Direct.AttemptCount))
		appendUnique(tpl)
	}
	if diag.LANOverlap {
		appendUnique(tr("本地与 NAS 网段重叠，仅保留隧道内 NAS 路由"))
	}
	if len(lines) == 0 {
		return tr("无异常")
	}
	return strings.Join(lines, "\n")
}

func isVersionIncompatibleError(err *model.Error) bool {
	return err != nil && err.Code == model.ErrorVersionIncompatible
}

func versionUpgradeHint(err *model.Error, tr func(string) string) string {
	if err == nil {
		return ""
	}
	parts := []string{tr("版本不兼容，需要升级")}
	if err.ClientVersion != "" || err.ServerVersion != "" {
		parts = append(parts, fmt.Sprintf("Client %s / Server %s", err.ClientVersion, err.ServerVersion))
	}
	if err.UpgradeTarget != "" {
		parts = append(parts, fmt.Sprintf("%s: %s", tr("升级目标"), err.UpgradeTarget))
	}
	if err.Message != "" {
		parts = append(parts, err.Message)
	}
	return strings.Join(parts, " · ")
}
