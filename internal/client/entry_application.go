package client

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

// EntryApplicationSelection identifies a row in the daemon's latest report,
// never a client-supplied score, address family or calibration metadata.
type EntryApplicationSelection struct {
	FNID     string `json:"fnId"`
	IP       string `json:"ip"`
	TestedAt string `json:"testedAt"`
}

type EntryApplicationPreview struct {
	Changed bool                   `json:"changed"`
	Confirm bool                   `json:"confirm"`
	Title   string                 `json:"title"`
	Message string                 `json:"message"`
	Request CloudflareEntryRequest `json:"request"`
}

func (m *Manager) PrepareEntryApplication(ctx context.Context, in EntryApplicationSelection) (EntryApplicationPreview, error) {
	var out EntryApplicationPreview
	if err := ctx.Err(); err != nil {
		return out, err
	}
	cfg, err := m.store.Load()
	if err != nil {
		return out, err
	}
	if cfg == nil || cfg.FNID != in.FNID {
		return out, errors.New("NAS 已变化")
	}
	file, err := m.store.loadEntries()
	if err != nil {
		return out, err
	}
	report := file.Reports[in.FNID]
	at, err := time.Parse(time.RFC3339, report.TestedAt)
	if err != nil || report.Stage != "completed" || report.ApplyBlocked || report.TestedAt != in.TestedAt || time.Since(at) < 0 || time.Since(at) > 24*time.Hour {
		return out, errors.New("入口测速结果已过期，请重新测试")
	}
	snapshot, err := m.probe.Snapshot()
	if err != nil {
		return out, err
	}
	if report.NetworkFingerprint == "" || report.NetworkFingerprint != snapshot.Fingerprint() {
		return out, errors.New("网络已变化，请重新测试")
	}
	eligible := false
	for _, row := range entryView(report).Rows {
		if row.IP == in.IP && row.Eligible {
			eligible = true
			break
		}
	}
	if !eligible {
		return out, errors.New("所选入口没有完整有效的测速结果")
	}
	previous, err := m.store.loadEntry(in.FNID)
	if err != nil {
		return out, err
	}
	if report.PreviousSettings == nil || previous != *report.PreviousSettings {
		return out, errors.New("入口设置已变化，请重新测试")
	}
	family := "4"
	if strings.Contains(in.IP, ":") {
		family = "6"
	}
	next := model.CloudflareEntry{IP: in.IP, IPVersion: family, Source: "calibrated", TestedAt: report.TestedAt}
	if err := next.Validate(); err != nil {
		return out, err
	}
	out.Request = CloudflareEntryRequest{FNID: in.FNID, Settings: next, ExpectedSettings: &previous, ExpectedReportAt: report.TestedAt}
	out.Changed = previous.WithDefaults().IP != next.IP || previous.WithDefaults().IPVersion != next.IPVersion
	out.Confirm = out.Changed && m.Status().Path == "cloudflare"
	out.Title = "应用所选入口？"
	out.Message = "当前使用 Cloudflare 时会立即重新连接，正在进行的访问可能中断。"
	if !out.Changed {
		out.Title = "当前已使用所选入口，无需修改配置"
		out.Message = ""
	}
	return out, nil
}

// CloudflareEntryReport reads the latest local report without starting a tunnel
// or contacting NAS authentication. Application still revalidates its provenance.
func (m *Manager) CloudflareEntryReport(ctx context.Context) (CloudflareEntryStatus, error) {
	if err := ctx.Err(); err != nil {
		return CloudflareEntryStatus{}, err
	}
	cfg, err := m.store.Load()
	if err != nil {
		return CloudflareEntryStatus{}, err
	}
	if cfg == nil || cfg.FNID == "" {
		return CloudflareEntryStatus{}, errors.New("请先登录 NAS")
	}
	file, err := m.store.loadEntries()
	if err != nil {
		return CloudflareEntryStatus{}, err
	}
	report := file.Reports[cfg.FNID]
	report.FNID = cfg.FNID
	return report, nil
}
