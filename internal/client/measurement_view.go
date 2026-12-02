package client

import (
	"context"
	"fmt"
	"slices"
	"strings"

	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
)

// EntrySnapshot is the shared presentation contract for native UI and CLI.
type EntrySnapshot struct {
	CloudflareEntryStatus
	View     cf.MeasurementView `json:"view"`
	Controls EntryControls      `json:"controls"`
}
type EntryControls struct {
	Selection    EntrySelectionView  `json:"selection"`
	Cellular     CellularEntryView   `json:"cellular"`
	Status       string              `json:"status,omitempty"`
	Smart        bool                `json:"smart"`
	Editable     bool                `json:"editable"`
	FamilyTitles []string            `json:"familyTitles"`
	Action       string              `json:"action"`
	Editor       cf.AddressEditor    `json:"editor"`
	Current      *cf.MeasurementRow  `json:"current,omitempty"`
	Progress     *cf.MeasurementView `json:"progress,omitempty"`
	History      []EntryHistoryRow   `json:"history"`
}
type EntryHistoryRow struct {
	Transition string             `json:"transition"`
	At         string             `json:"at"`
	Reason     string             `json:"reason"`
	From       string             `json:"from"`
	To         string             `json:"to"`
	Outcome    string             `json:"outcome"`
	Detail     string             `json:"detail,omitempty"`
	Metrics    *cf.MeasurementRow `json:"metrics,omitempty"`
}

func entryView(out CloudflareEntryStatus) cf.MeasurementView {
	terminal := out.Stage == "completed" || out.Stage == "failed" || out.Stage == "canceled"
	index := 0
	if out.Stage == "testing" {
		index = 1
	}
	if terminal {
		index = 2
	}
	failed := out.Stage == "failed" || out.Stage == "canceled"
	if failed {
		index = 1
		if out.ScreenTotal == 0 || out.ScreenChecked < out.ScreenTotal {
			index = 0
		}
	}
	v := cf.MeasurementView{Steps: cf.Steps([]string{"筛选入口", "测试候选", "选择结果", "应用"}, index, failed, failed), Rows: []cf.MeasurementRow{}, Status: out.Stage, Scope: "设备到 Cloudflare 入口"}
	if terminal && !failed {
		v.Steps[1].State = "complete"
		v.Steps[2].State = "running"
		v.Summary = "测试完成，等待选择"
	}
	if failed {
		v.Summary = cf.FailureSummary(out.Error)
		v.Detail = cf.Diagnostic(out.Error)
	}
	if out.Stage == "screening" {
		v.Summary = fmt.Sprintf("已检查 %d/%d，可用 %d", out.ScreenChecked, out.ScreenTotal, out.ScreenAvailable)
	}
	if out.Stage != "screening" && out.ScreenTotal > 0 && out.ScreenChecked >= out.ScreenTotal {
		conclusion := fmt.Sprintf("筛选完成：已检查 %d 个入口，可用 %d 个，进入测试 %d 个", out.ScreenChecked, out.ScreenAvailable, out.Total)
		if v.Summary != "" {
			conclusion += "\n" + v.Summary
		}
		v.Summary = conclusion
	}
	ips := []string{}
	for _, s := range append(slices.Clone(out.Samples), out.UploadSamples...) {
		if !slices.Contains(ips, s.IP) {
			ips = append(ips, s.IP)
		}
	}
	if out.CurrentIP != "" && !slices.Contains(ips, out.CurrentIP) {
		ips = append(ips, out.CurrentIP)
	}
	for _, ip := range ips {
		d, u := []cf.Sample{}, []cf.Sample{}
		for _, s := range out.Samples {
			if s.IP == ip {
				d = append(d, s)
			}
		}
		for _, s := range out.UploadSamples {
			if s.IP == ip {
				u = append(u, s)
			}
		}
		family := "4"
		if strings.Contains(ip, ":") {
			family = "6"
		}
		row := cf.MeasurementRow{ID: ip, IP: ip, Family: family, Location: out.Locations[ip], TestedAt: out.TestedAt}
		row = cf.TargetRow(row, d, u, max(1, out.Rounds), !terminal && out.CurrentIP == ip && out.Stage == "testing", terminal, out.Direction, out.Mbps, out.ElapsedMS, max(1, out.TargetSampleMS))
		if out.Stage == "canceled" && !row.Eligible {
			row.State = "canceled"
			row.Status = "已取消"
		}
		row.Recommended = terminal && !out.ApplyBlocked && out.Settings.IP == ip && row.Eligible
		if out.PreviousSettings != nil {
			row.Current = out.PreviousSettings.IP == ip
		}
		v.Rows = append(v.Rows, row)
	}
	return v
}
func (m *Manager) entryEnvelope(ctx context.Context, out CloudflareEntryStatus) EntrySnapshot {
	e := EntrySnapshot{CloudflareEntryStatus: out, View: entryView(out)}
	e.Controls.Cellular = m.cellularView()
	e.Controls.Selection, _ = m.EntrySelection(ctx)
	if !e.Controls.Selection.Available {
		e.Controls.Selection.Description = "入口选择设置读取失败"
	}
	if out.Smart != nil {
		e.Controls.Status = out.Smart.State
	}
	e.Controls.Smart = out.Smart != nil && out.Smart.Mode == "smart"
	e.Controls.Editable = !e.Controls.Smart && e.Controls.Selection.Mode != "dns"
	e.Controls.Action = "一键配置"
	if e.Controls.Smart {
		e.Controls.Action = "触发选择"
	}
	ip := out.Settings.IP
	if e.Controls.Selection.Mode == "dns" {
		ip = out.ActualIP
		e.Controls.Action = ""
		e.Controls.Status = "使用 DNS 解析入口"
	}
	family := out.Settings.WithDefaults().IPVersion
	if e.Controls.Selection.Mode == "dns" {
		family = "4"
		if strings.Contains(ip, ":") {
			family = "6"
		}
	}
	if e.Controls.Smart && out.Smart != nil {
		ip = out.Smart.IP
		if out.ActualIP != "" {
			ip = out.ActualIP
		}
		if strings.Contains(ip, ":") {
			family = "6"
		} else {
			family = "4"
		}
	}
	e.Controls.FamilyTitles = []string{"IPv4", "IPv6"}
	if out.IPv6Available != nil && !*out.IPv6Available {
		e.Controls.FamilyTitles[1] = "IPv6（不支持，降级 IPv4）"
	}
	e.Controls.Editor = cf.EditAddress(cf.AddressDraft{Family: family, IP: ip})
	if ip == "" {
		e.Controls.Editor.Pending = true
		e.Controls.Editor.Placeholder = "待选择"
		if e.Controls.Smart {
			e.Controls.Editor.Placeholder = "当前网络待选择"
		}
		e.Controls.Editor.Family = ""
		e.Controls.Editor.Prefix = ""
		e.Controls.Editor.Fixed = ""
		e.Controls.Editor.Separator = ""
		e.Controls.Editor.Suffix = ""
	}

	reportFile, _ := m.store.loadEntries()
	report := reportFile.Reports[out.FNID]
	snapshot, _ := m.probe.Snapshot()
	if report.NetworkFingerprint == snapshot.Fingerprint() {
		for _, row := range entryView(report).Rows {
			if row.IP == ip && row.State != "pending" {
				if row.Location == "" && out.Smart != nil && out.Smart.IP == ip {
					row.Location = out.Smart.Location
				}
				row.Current = true
				e.Controls.Current = &row
			}
		}
	}
	if out.Smart != nil {
		if out.Smart.Progress != nil {
			view := entryView(*out.Smart.Progress)
			e.Controls.Progress = &view
		}
		for _, r := range out.Smart.Records {
			outcome := r.Outcome
			detail := ""
			if strings.Contains(outcome, "未切换") || strings.Contains(outcome, "失败") {
				summary := cf.FailureSummary(outcome)
				if summary == "已取消" || strings.HasSuffix(outcome, "已取消") || strings.HasSuffix(outcome, "操作已取消。") {
					outcome = "已取消，继续使用原入口"
				} else {
					detail = cf.Diagnostic(outcome)
					outcome = "未切换：" + summary
				}
			}
			transition := r.From
			if r.To != "" {
				transition = r.To
				if r.From != "" && r.From != r.To {
					transition = r.From + " → " + r.To
				}
			}
			e.Controls.History = append(e.Controls.History, EntryHistoryRow{Transition: transition, At: r.At, Reason: r.Reason, From: r.From, To: r.To, Outcome: outcome, Detail: detail})
		}
	}
	// Historical metrics live in an independent optional file. Existing strict
	// identity/entry/smart schemas remain byte-compatible with released readers.
	snapshots, _ := m.readEntryHistory()
	for i := range e.Controls.History {
		key := out.FNID + "|" + e.Controls.History[i].At
		if row, ok := snapshots.Rows[key]; ok {
			if row.Download == nil && row.Upload == nil && row.Location != "" {
				e.Controls.History[i].Transition += " · " + row.Location
			} else {
				value := row
				e.Controls.History[i].Metrics = &value
			}
		}
	}
	if out.Smart != nil && out.Smart.Metrics != nil && ip == out.Smart.IP && e.Controls.Current == nil {
		p := out.Smart.Metrics
		d, u := p.Download, p.Upload
		e.Controls.Current = &cf.MeasurementRow{IP: ip, Download: &d, Upload: &u, TestedAt: p.TestedAt, Location: out.Smart.Location, State: "complete", Status: "已完成"}
	}
	if e.Controls.Smart && ip == "" {
		notice := "当前网络暂无入口，连接时自动选择。"
		if e.Controls.Status != "" {
			notice = e.Controls.Status + "\n" + notice
		}
		e.Controls.Status = notice
	} else if e.Controls.Smart && e.Controls.Current == nil && e.Controls.Status == "" {
		e.Controls.Status = "当前网络已选择入口，暂无测试结果。"
	}
	if e.Controls.Current == nil && ip != "" && out.Smart != nil && ip == out.Smart.IP && out.Smart.Location != "" {
		entry := ip + " · " + out.Smart.Location
		if e.Controls.Status != "" {
			entry += "\n" + e.Controls.Status
		}
		e.Controls.Status = entry
	}
	return e
}
func speedView(s SpeedTestStatus) cf.MeasurementView {
	labels := []string{"准备链路", "延迟", "下载", "上传", "完成"}
	idx := 0
	switch s.Stage {
	case "latency":
		idx = 1
	case "download":
		idx = 2
	case "upload", "upload-warmup", "upload-waiting", "upload-confirming", "upload-complete":
		idx = 3
	case "restoring", "completed":
		idx = 4
	}
	if !s.Active && s.Outcome == "failed" {
		for _, r := range s.Results {
			if r.Outcome == "failed" || r.Outcome == "unavailable" {
				idx = 4
				if r.LatencyMS == nil {
					idx = 1
				} else if r.DownloadMbps == nil {
					idx = 2
				} else if r.UploadMbps == nil {
					idx = 3
				}
				break
			}
		}
	}
	v := cf.MeasurementView{Steps: cf.Steps(labels, idx, !s.Active, s.Outcome == "failed"), Rows: []cf.MeasurementRow{}, Status: s.Stage, Scope: "设备经当前链路到 NAS"}
	names := map[string]string{"ipv6": "IPv6 直连", "fn-connect": "FN Connect 中继", "cloudflare": "Cloudflare WSS/WG", "cloudflare-http": "Cloudflare HTTP 裸测试"}
	for _, r := range s.Results {
		row := cf.MeasurementRow{ID: r.Link, Label: names[r.Link], Download: r.DownloadMbps, Upload: r.UploadMbps, Latency: r.LatencyMS, State: "pending", Status: "等待测试"}
		if !r.CompletedAt.IsZero() {
			row.TestedAt = r.CompletedAt.UTC().Format("2006-01-02T15:04:05Z")
		}
		switch r.Outcome {
		case "success":
			row.State = "complete"
			row.Status = "已完成"
		case "failed", "unavailable":
			row.State = "failed"
			row.Status = cf.FailureSummary(r.Error + r.Message)
			row.Detail = cf.Diagnostic(r.Error + r.Message)
		case "canceled":
			row.State = "canceled"
			row.Status = "已取消"
		}
		if s.Active && r.Link == s.Link && r.Outcome == "running" {
			row.State = "running"
			row.Status = map[string]string{"download": "正在下载", "latency": "正在测试延迟", "upload": "正在上传", "upload-warmup": "正在预热上传", "upload-waiting": "等待上传确认", "upload-confirming": "正在完成最后一块上传", "connecting": "正在建立连接", "verifying": "正在验证连接"}[s.Stage]
			row.ElapsedMS = s.SampleElapsedMS
			row.TargetMS = s.TargetSampleMS
			if s.Stage == "download" {
				value := s.Mbps
				row.Download = &value
			}
			if s.Stage == "upload" {
				value := s.Mbps
				row.Upload = &value
			}
		}
		v.Rows = append(v.Rows, row)
	}
	return v
}
