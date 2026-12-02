package server

import (
	"fmt"
	"slices"
	"strings"

	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

type cfOptimizationEnvelope struct {
	CloudflareOptimization
	View            cf.MeasurementView `json:"view"`
	Changed         bool               `json:"changed"`
	Changes         []string           `json:"changes"`
	Recommendations []string           `json:"recommendations,omitempty"`
}
type cfOptimizationPresenter struct {
	groupStates map[string]string
	rows        []cf.MeasurementRow
	batch       bool
	base        *model.CloudflareSettings
	skipped     map[int]bool
}

func (p *cfOptimizationPresenter) render(s *HTTPServer, row CloudflareOptimization) cfOptimizationEnvelope {
	if p.base == nil {
		v := row.Settings
		p.base = &v
	}
	if row.Mode == "all" || row.Step > 0 {
		p.batch = true
	}
	terminal := row.Stage == "recommended" || row.Stage == "completed" || row.Stage == "failed" || row.Stage == "canceled"
	if row.Phase == "testing" || terminal && len(row.Targets) > 0 {
		for i, target := range row.Targets {
			id := fmt.Sprintf("%d:%s:%d", row.Step, row.Mode, i)
			d, u := []cf.Sample{}, []cf.Sample{}
			match := func(sample cf.Sample) bool {
				return sample.TunnelIP == target.EdgeIP && (target.Protocol == "auto" || target.Protocol == sample.Protocol)
			}
			for _, sample := range row.Samples {
				if match(sample) {
					d = append(d, sample)
				}
			}
			for _, sample := range row.UploadSamples {
				if match(sample) {
					u = append(u, sample)
				}
			}
			location := ""
			if len(d) > 0 {
				location = d[len(d)-1].Location
			}
			value := cf.MeasurementRow{Group: map[string]string{"protocol": "隧道协议", "family": "IP 版本", "ip": "NAS 入口 IP", "tcp": "TCP 基线"}[row.Mode], ID: id, IP: target.EdgeIP, Protocol: target.Protocol, Family: target.IPVersion, Location: location, TestedAt: row.TestedAt}
			value = cf.TargetRow(value, d, u, 1, !terminal && i == row.Candidate-1, terminal, row.Direction, row.Mbps, row.ElapsedMS, 10000)
			matchRecommendation := false
			switch row.Mode {
			case "protocol":
				matchRecommendation = row.Settings.Protocol == target.Protocol
			case "family":
				matchRecommendation = row.Settings.IPVersion == target.IPVersion
			case "ip":
				matchRecommendation = row.Settings.EdgeIP == target.EdgeIP
			case "tcp":
				matchRecommendation = len(row.Targets) == 1
			}
			value.Recommended = terminal && row.Stage == "recommended" && matchRecommendation
			found := false
			for j, old := range p.rows {
				if old.ID == id {
					p.rows[j] = value
					found = true
					break
				}
			}
			if !found {
				p.rows = append(p.rows, value)
			}
		}
	}
	if row.Phase == "skipped" {
		if p.skipped == nil {
			p.skipped = map[int]bool{}
		}
		p.skipped[row.Step] = true
		p.rows = append(p.rows, cf.MeasurementRow{ID: fmt.Sprintf("skip:%d", row.Step), Group: "IP 版本", Label: "IP 版本", State: "skipped", Status: "已跳过", Detail: cf.Diagnostic(row.Reason)})
	}
	labels := []string{"准备访问入口", "准备测试隧道", "测试组合", "推荐"}
	index := 0
	if row.Phase == "preparing" {
		index = 1
	}
	if row.Phase == "testing" {
		index = 2
	}
	if terminal {
		index = 3
	}
	if p.batch {
		labels = []string{"准备访问入口", "隧道协议", "IP 版本", "NAS 入口 IP", "TCP 基线", "推荐"}
		index = max(0, row.Step)
		if row.Phase == "entry" {
			index = 0
		}
		if row.Mode == "all" && terminal {
			index = 5
		}
	}
	view := cf.MeasurementView{Steps: cf.Steps(labels, index, row.Stage == "failed" || row.Stage == "canceled", row.Stage == "failed" || row.Stage == "canceled"), Rows: []cf.MeasurementRow{}, Status: row.Stage, Scope: "NAS 经 Cloudflare 的 HTTP 路径（专用 TCP 算法未参与）"}
	for step := range p.skipped {
		if step >= 0 && step < len(view.Steps) {
			view.Steps[step].State = "skipped"
		}
	}
	view.Summary = row.Reason
	if row.Error != "" {
		view.Summary = cf.FailureSummary(row.Error)
		view.Detail = cf.Diagnostic(row.Error)
	}
	if terminal && row.Stage == "recommended" {
		view.Summary = "测试完成，等待确认"
	}
	s.cfEntryMu.Lock()
	access := slices.Clone(s.cfEntryCache.Progress)
	screening := s.cfEntryCache.Screening
	selected := s.cfEntryCache.Selected
	s.cfEntryMu.Unlock()
	for _, r := range access {
		r.Current = false
		r.Recommended = r.IP == selected
		r.Group = "准备访问入口"
		r.Label = ""
		view.Rows = append(view.Rows, r)
	}
	view.Rows = append(view.Rows, slices.Clone(p.rows)...)
	// Full diagnostics are only shown on demand; no URL/error text enters summaries.
	if strings.Contains(view.Summary, "http:") || strings.Contains(view.Summary, "https:") {
		view.Detail = cf.Diagnostic(view.Summary)
		view.Summary = cf.FailureSummary(view.Summary)
	}
	if screening != "" {
		if view.Summary != "" {
			screening += "\n" + view.Summary
		}
		view.Summary = screening
	}
	if p.groupStates == nil {
		p.groupStates = map[string]string{}
	}
	group := map[string]string{"protocol": "隧道协议", "family": "IP 版本", "ip": "NAS 入口 IP", "tcp": "TCP 基线"}[row.Mode]
	if group != "" {
		state := "running"
		switch row.Stage {
		case "recommended", "completed":
			state = "complete"
		case "failed":
			state = "failed"
		case "canceled":
			state = "canceled"
		}
		if row.Phase == "skipped" {
			state = "skipped"
		}
		p.groupStates[group] = state
	}
	view.Groups = optimizationGroups(view.Rows, p.groupStates, selected, row.Stage)
	changes := []string{}
	before, after := p.base.WithDefaults(), row.Settings.WithDefaults()
	if before.Protocol != after.Protocol {
		changes = append(changes, "隧道协议："+before.Protocol+" → "+after.Protocol)
	}
	if before.IPVersion != after.IPVersion {
		changes = append(changes, "IP 版本："+before.IPVersion+" → "+after.IPVersion)
	}
	if before.EdgeIP != after.EdgeIP || before.EdgeMode != after.EdgeMode {
		changes = append(changes, "NAS 入口 IP："+before.EdgeIP+" → "+after.EdgeIP)
	}
	if before.TCP.Algorithm != after.TCP.Algorithm {
		changes = append(changes, "TCP 算法："+before.TCP.Algorithm+" → "+after.TCP.Algorithm)
	}
	if before.TCP.WindowBytes != after.TCP.WindowBytes {
		changes = append(changes, fmt.Sprintf("窗口基线：%.2f → %.2f MiB", float64(before.TCP.WindowBytes)/1048576, float64(after.TCP.WindowBytes)/1048576))
	}
	if before.TCP.PacingBPS != after.TCP.PacingBPS {
		changes = append(changes, fmt.Sprintf("发送速率基线：%.2f → %.2f Mbps", float64(before.TCP.PacingBPS)/125000, float64(after.TCP.PacingBPS)/125000))
	}
	var recommendations []string
	if row.Mode == "all" && row.Stage == "recommended" {
		unchanged := func(same bool) string {
			if same {
				return "（保持不变）"
			}
			return ""
		}
		protocol := map[string]string{"http2": "HTTP/2", "quic": "QUIC", "auto": "自动"}[after.Protocol]
		family := map[string]string{"4": "IPv4", "6": "IPv6", "auto": "自动"}[after.IPVersion]
		ip := after.EdgeIP
		if after.EdgeMode != "manual" || ip == "" {
			ip = "自动"
		}
		algorithm := "系统默认算法"
		if after.TCP.Algorithm == "fncpn" {
			algorithm = "FnCPN 专用算法"
		}
		recommendations = []string{
			"隧道协议：" + protocol + unchanged(before.Protocol == after.Protocol),
			"连接 IP 版本：" + family + unchanged(before.IPVersion == after.IPVersion),
			"NAS 入口 IP：" + ip + unchanged(before.EdgeIP == after.EdgeIP && before.EdgeMode == after.EdgeMode),
			fmt.Sprintf("TCP 加速：%s，窗口基线 %.2f MiB，发送速率基线 %.2f Mbps%s", algorithm, float64(after.TCP.WindowBytes)/1048576, float64(after.TCP.PacingBPS)/125000, unchanged(before.TCP.Algorithm == after.TCP.Algorithm && before.TCP.WindowBytes == after.TCP.WindowBytes && before.TCP.PacingBPS == after.TCP.PacingBPS)),
		}
	}
	return cfOptimizationEnvelope{CloudflareOptimization: row, View: view, Changed: len(changes) > 0, Changes: changes, Recommendations: recommendations}
}

// Group summaries are selected by backend policy, never by UI sample inference.
func optimizationGroups(rows []cf.MeasurementRow, states map[string]string, accessIP, stage string) []cf.MeasurementGroup {
	groups := []cf.MeasurementGroup{}
	for _, label := range []string{"准备访问入口", "隧道协议", "IP 版本", "NAS 入口 IP", "TCP 基线"} {
		values := []cf.MeasurementRow{}
		for _, row := range rows {
			if row.Group == label {
				values = append(values, row)
			}
		}
		if len(values) == 0 {
			continue
		}
		state := states[label]
		if state == "" {
			state = "running"
		}
		if label == "准备访问入口" {
			state = "running"
			if accessIP != "" {
				state = "complete"
			} else if stage == "failed" || stage == "canceled" {
				state = stage
			}
		}
		summary := cf.MeasurementRow{ID: "summary:" + label, Group: label, State: state, Status: "未选出结果"}
		if state == "complete" {
			summary.State = "failed"
		}
		if state == "running" {
			summary.Status = "正在测试"
		}
		if state == "skipped" {
			summary.Status = "已跳过"
		}
		if state == "canceled" {
			summary.Status = "已取消"
		}
		for _, row := range values {
			if state == "running" {
				if row.State == "running" {
					summary = row
					break
				}
				continue
			}
			if row.Recommended || label == "准备访问入口" && row.IP == accessIP || state == "skipped" {
				summary = row
				break
			}
		}
		if strings.HasPrefix(summary.ID, "summary:") && summary.State != "running" {
			details := []string{}
			for _, r := range values {
				if r.Detail == "" && r.State != "failed" {
					continue
				}
				parts := []string{}
				if r.Protocol != "" {
					parts = append(parts, r.Protocol)
				}
				if r.Family != "" {
					parts = append(parts, "IPv"+r.Family)
				}
				if r.IP != "" {
					parts = append(parts, r.IP)
				}
				text := strings.Join(parts, " · ")
				if text != "" {
					text += " → "
				}
				text += r.Status
				if r.Detail != "" {
					text += "\n" + r.Detail
				}
				details = append(details, text)
			}
			summary.Detail = strings.Join(details, "\n\n")
		}
		groups = append(groups, cf.MeasurementGroup{ID: label, Label: label, State: state, Rows: values, Summary: summary})
	}
	return groups
}
