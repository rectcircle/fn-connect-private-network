package client

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"

	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

type entryHistoryFile struct {
	Version int                          `json:"version"`
	Rows    map[string]cf.MeasurementRow `json:"rows"`
}

func (m *Manager) entryHistoryPath() string {
	return filepath.Join(filepath.Dir(m.smartPath()), "cloudflare-history-metrics.json")
}
func (m *Manager) readEntryHistory() (entryHistoryFile, error) {
	f := entryHistoryFile{Version: 1, Rows: map[string]cf.MeasurementRow{}}
	b, e := os.ReadFile(m.entryHistoryPath())
	if os.IsNotExist(e) {
		return f, nil
	}
	if e != nil {
		return f, e
	}
	if len(b) > maxLocalConfigSize {
		return f, model.NewError(model.ErrorInvalidArgument, "入口历史指标过大", false)
	}
	e = json.Unmarshal(b, &f)
	if e != nil {
		return f, e
	}
	if f.Version != 1 || f.Rows == nil {
		return f, model.NewError(model.ErrorInvalidArgument, "不支持的入口历史指标版本", false)
	}
	return f, nil
}
func (m *Manager) saveEntryHistory(fn, at, ip string, measured ...CloudflareEntryStatus) {
	network := m.smartNetwork()
	m.smartMu.Lock()
	defer m.smartMu.Unlock()
	f, e := m.readEntryHistory()
	if e != nil {
		m.logger.Warn("read entry history metrics", "error", e)
		return
	}
	profiles, e := m.readSmart()
	if e != nil {
		return
	}

	profile := profiles.NAS[fn].Profiles[network]
	var snapshot *cf.MeasurementRow
	if metric, ok := profile.Metrics[ip]; ok {
		d, u := metric.Download, metric.Upload
		snapshot = &cf.MeasurementRow{IP: ip, Download: &d, Upload: &u, TestedAt: metric.TestedAt, Location: profile.Locations[ip], State: "complete", Status: "已完成"}
	}
	capture := func(report CloudflareEntryStatus) {
		for _, row := range entryView(report).Rows {
			if row.IP == ip && row.State != "pending" && (snapshot == nil || row.TestedAt >= snapshot.TestedAt) {
				value := row
				snapshot = &value
			}
		}
	}
	if len(measured) > 0 {
		capture(measured[0])
	} else if reports, e := m.store.loadEntries(); e == nil {
		report := reports.Reports[fn]
		networkSnapshot, _ := m.probe.Snapshot()
		if report.NetworkFingerprint == networkSnapshot.Fingerprint() {
			capture(report)
		}
	}
	if snapshot == nil && len(measured) > 0 && ip != "" {
		if colo := measured[0].Locations[ip]; colo != "" {
			snapshot = &cf.MeasurementRow{IP: ip, Location: colo}
		}
	}
	if snapshot == nil {
		return
	}
	f.Rows[fn+"|"+at] = *snapshot

	keys := []string{}
	for k := range f.Rows {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	// At most five metric snapshots per NAS, matching its visible history.
	count := map[string]int{}
	for i := len(keys) - 1; i >= 0; i-- {
		k := keys[i]
		name := k
		for j, c := range k {
			if c == '|' {
				name = k[:j]
				break
			}
		}
		count[name]++
		if count[name] > 5 {
			delete(f.Rows, k)
		}
	}
	b, e := json.Marshal(f)
	if e == nil {
		e = writeClientFileAtomic(m.entryHistoryPath(), b)
	}
	if e != nil {
		m.logger.Warn("save entry history metrics", "error", e)
	}
}
