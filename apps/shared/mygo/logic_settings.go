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

var entrySelectionModes = []string{"auto", "performance", "data-saver", "manual"}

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

func fetchCloudflareEntry(ctx context.Context, backend daemonClient) (client.CloudflareEntryStatus, error) {
	var out client.CloudflareEntryStatus
	err := backend.Call(ctx, methodCloudflareEntry, nil, &out)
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

func saveCloudflareEntry(ctx context.Context, backend daemonClient, req client.CloudflareEntryRequest) (client.CloudflareEntryStatus, error) {
	var out client.CloudflareEntryStatus
	err := backend.Call(ctx, methodSetCloudflareEntry, req, &out)
	return out, err
}

func prepareEntryApplication(ctx context.Context, backend daemonClient, fnID, ip, testedAt string) (client.EntryApplicationPreview, error) {
	var out client.EntryApplicationPreview
	req := client.EntryApplicationSelection{FNID: fnID, IP: ip, TestedAt: testedAt}
	err := backend.Call(ctx, methodPrepareEntryApplication, req, &out)
	return out, err
}

func streamOptimizeCloudflareEntry(ctx context.Context, backend daemonClient, smart bool, onUpdate func(client.CloudflareEntryStatus)) (client.CloudflareEntryStatus, error) {
	method := methodOptimizeCloudflareEntry
	if smart {
		method = methodOptimizeSmartCloudflare
	}
	var last client.CloudflareEntryStatus
	err := backend.Stream(ctx, method, nil, func(raw json.RawMessage) (bool, error) {
		var st client.CloudflareEntryStatus
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &st); err != nil {
				return true, err
			}
			last = st
			if onUpdate != nil {
				onUpdate(st)
			}
		}
		done := st.Stage == "complete" || st.Stage == "completed" || st.Stage == "failed" || st.Stage == "canceled" || st.Outcome != ""
		return done, nil
	})
	return last, err
}

// Speedtest & measurement preview helpers.

func fetchMeasurementPreview(ctx context.Context, backend daemonClient, kind, link string) (client.MeasurementPreview, error) {
	var out client.MeasurementPreview
	req := client.MeasurementPreviewRequest{Kind: kind, Link: link}
	err := backend.Call(ctx, methodMeasurementPreview, req, &out)
	return out, err
}

func streamSpeedTest(ctx context.Context, backend daemonClient, target string, onUpdate func(client.SpeedTestStatus)) (client.SpeedTestStatus, error) {
	var last client.SpeedTestStatus
	req := client.SpeedTestRequest{Link: target}
	err := backend.Stream(ctx, client.MethodSpeedTest, req, func(raw json.RawMessage) (bool, error) {
		var st client.SpeedTestStatus
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &st); err != nil {
				return true, err
			}
			last = st
			if onUpdate != nil {
				onUpdate(st)
			}
		}
		done := !st.Active && (st.Outcome != "" || st.Stage == "complete" || st.Stage == "completed" || st.Stage == "failed" || st.Stage == "canceled" || st.Error != "")
		return done, nil
	})
	return last, err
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
	if len(selected) == 0 || len(selected) == len(allSpeedTestLinks) {
		return "all"
	}
	if len(selected) == 1 {
		return selected[0]
	}
	return strings.Join(selected, ",")
}

func speedTestTargetSummary(selected []string, tr func(string) string) string {
	if len(selected) == 0 || len(selected) == len(allSpeedTestLinks) {
		return tr("全部链路")
	}
	if len(selected) == 1 {
		return speedTestLinkLabel(selected[0], tr)
	}
	return fmt.Sprintf("%s (%d)", tr("已选链路"), len(selected))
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
	switch mode {
	case "auto":
		return tr("自动（普通网络）")
	case "performance":
		return tr("优先性能")
	case "data-saver":
		return tr("节省流量")
	case "manual":
		return tr("手动指定")
	default:
		return mode
	}
}

// Throughput point history for real-time speedtest canvas rendering.

type throughputPoint struct {
	Elapsed float64
	Mbps    float64
}

type throughputBuffer struct {
	mu     sync.Mutex
	points []throughputPoint
}

func (b *throughputBuffer) reset() {
	b.mu.Lock()
	b.points = nil
	b.mu.Unlock()
}

func (b *throughputBuffer) append(elapsedSec, mbps float64) []throughputPoint {
	b.mu.Lock()
	defer b.mu.Unlock()
	if elapsedSec < 0 {
		elapsedSec = 0
	}
	if mbps < 0 {
		mbps = 0
	}
	b.points = append(b.points, throughputPoint{Elapsed: elapsedSec, Mbps: mbps})
	if len(b.points) > 120 {
		b.points = b.points[len(b.points)-120:]
	}
	return slices.Clone(b.points)
}

func (b *throughputBuffer) snapshot() []throughputPoint {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.points)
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
		if direct.LastError != nil && direct.LastError.Message != "" {
			return direct.LastError.Message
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
