//go:build !windows

package server

import (
	"bytes"
	"encoding/json"
	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOptimizationPresentationRetainsTargetsAndFailureDetails(t *testing.T) {
	s := experimentServer(t)
	p := cfOptimizationPresenter{}
	target := model.CloudflareSettings{Protocol: "http2", IPVersion: "4", EdgeIP: "198.41.192.7"}
	row := CloudflareOptimization{Mode: "protocol", Stage: "testing", Phase: "testing", Targets: []model.CloudflareSettings{target}, Candidate: 1, Direction: "upload", Samples: []cf.Sample{{IP: "104.16.1.1", TunnelIP: target.EdgeIP, Protocol: "http2", Mbps: 25, Complete: true}}, UploadSamples: []cf.Sample{{IP: "104.16.1.1", TunnelIP: target.EdgeIP, Protocol: "http2", Error: `Post https://private.test/upload?key=secret: timeout`}}}
	row.Stage = "completed"
	view := p.render(s, row).View
	if len(view.Rows) != 1 || view.Rows[0].Group != "隧道协议" || view.Rows[0].Download == nil || view.Rows[0].Eligible || view.Rows[0].Detail == "" {
		t.Fatal(view)
	}
	next := p.render(s, CloudflareOptimization{Mode: "family", Step: 2, Stage: "testing", Phase: "preparing"}).View
	if len(next.Rows) != 1 || next.Rows[0].ID != view.Rows[0].ID {
		t.Fatal("finished row disappeared", next)
	}
}

func TestFormPreviewOwnsBaselineSourceAndSaveEligibility(t *testing.T) {
	s := experimentServer(t)
	before := s.Snapshot().Settings.Cloudflare.WithDefaults()
	candidate := before
	candidate.Protocol = "quic"
	candidate.TCP.WindowBytes *= 2
	data, _ := json.Marshal(cfFormRequest{Settings: candidate})
	w := httptest.NewRecorder()
	s.cloudflareFormPreview(w, httptest.NewRequest("POST", "/", bytes.NewReader(data)))
	var view struct {
		Settings model.CloudflareSettings `json:"settings"`
		Dirty    bool                     `json:"dirty"`
		CanSave  bool                     `json:"canSave"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if !view.Dirty || !view.CanSave || view.Settings.TCP.Source != "manual" {
		t.Fatal(w.Body.String())
	}
	after := s.Snapshot().Settings.Cloudflare.WithDefaults()
	if after != before {
		t.Fatal("preview applied draft")
	}
	candidate.EdgeMode = "manual"
	candidate.EdgeIP = "2606:4700:a0::1"
	candidate.IPVersion = "4"
	data, _ = json.Marshal(cfFormRequest{Settings: candidate})
	w = httptest.NewRecorder()
	s.cloudflareFormPreview(w, httptest.NewRequest("POST", "/", bytes.NewReader(data)))
	if err := json.Unmarshal(w.Body.Bytes(), &view); err != nil || view.CanSave {
		t.Fatal("cross-family draft accepted", w.Body.String(), err)
	}
}

func TestOptimizationRetainsAccessScreeningConclusionAcrossPhases(t *testing.T) {
	s := experimentServer(t)
	s.cfEntryCache.Screening = "筛选完成：已检查 200 个入口，可用 38 个，进入测试 6 个"
	p := cfOptimizationPresenter{}
	for _, phase := range []string{"entry", "preparing", "testing"} {
		v := p.render(s, CloudflareOptimization{Stage: "testing", Phase: phase, Reason: "正在进行下一阶段"}).View
		if !strings.Contains(v.Summary, s.cfEntryCache.Screening) || !strings.Contains(v.Summary, "正在进行下一阶段") {
			t.Fatal(v.Summary)
		}
	}
}

func TestBatchRecommendationIncludesUnchangedConnectionChoices(t *testing.T) {
	s := experimentServer(t)
	original := s.Snapshot().Settings.Cloudflare.WithDefaults()
	p := cfOptimizationPresenter{}
	p.render(s, CloudflareOptimization{Mode: "protocol", Stage: "testing", Settings: original})
	next := original
	next.TCP.WindowBytes /= 2
	result := p.render(s, CloudflareOptimization{Mode: "all", Stage: "recommended", Settings: next})
	if len(result.Recommendations) != 4 || !result.Changed || len(result.Changes) != 1 {
		t.Fatal(result)
	}
	for _, line := range result.Recommendations[:3] {
		if !strings.Contains(line, "保持不变") {
			t.Fatal(line)
		}
	}
	same := p.render(s, CloudflareOptimization{Mode: "all", Stage: "recommended", Settings: original})
	if same.Changed || len(same.Recommendations) != 4 {
		t.Fatal(same)
	}
}

func TestOptimizationGroupsSelectSummaryAndRetainUnsuccessfulRows(t *testing.T) {
	rows := []cf.MeasurementRow{
		{ID: "a", Group: "准备访问入口", IP: "104.16.1.1"},
		{ID: "b", Group: "隧道协议", Protocol: "quic", State: "failed", Status: "上传失败"},
		{ID: "c", Group: "隧道协议", Protocol: "http2", Recommended: true},
		{ID: "d", Group: "IP 版本", State: "failed"},
	}
	groups := optimizationGroups(rows, map[string]string{"隧道协议": "complete", "IP 版本": "failed"}, "104.16.1.1", "failed")
	if len(groups) != 3 || groups[0].Summary.IP != "104.16.1.1" || groups[1].Summary.ID != "c" || len(groups[1].Rows) != 2 || groups[2].Summary.Status != "未选出结果" {
		t.Fatal(groups)
	}
}
func TestTCPGroupSummaryUsesMeasuredTargetWithAutomaticEntry(t *testing.T) {
	s := experimentServer(t)
	p := cfOptimizationPresenter{}
	settings := s.Snapshot().Settings.Cloudflare.WithDefaults()
	settings.EdgeIP = ""
	target := settings
	target.EdgeIP = "198.41.192.7"
	row := CloudflareOptimization{Mode: "tcp", Stage: "recommended", Phase: "testing", Settings: settings, Targets: []model.CloudflareSettings{target}, Samples: []cf.Sample{{TunnelIP: target.EdgeIP, Protocol: target.Protocol, Mbps: 20, Complete: true}}, UploadSamples: []cf.Sample{{TunnelIP: target.EdgeIP, Protocol: target.Protocol, Mbps: 10, Complete: true}}}
	view := p.render(s, row).View
	if len(view.Groups) != 1 || view.Groups[0].Summary.IP != target.EdgeIP || !view.Groups[0].Summary.Recommended {
		t.Fatal(view.Groups)
	}
}

func TestFailedCollapsedGroupSummarizesEachTargetWithoutPollutingWinner(t *testing.T) {
	failed := []cf.MeasurementRow{
		{ID: "a", Group: "隧道协议", Protocol: "http2", Family: "4", IP: "198.41.192.27", State: "failed", Status: "下载失败", Detail: "download timeout"},
		{ID: "b", Group: "隧道协议", Protocol: "quic", Family: "4", IP: "198.41.192.27", State: "failed", Status: "上传失败", Detail: "upload timeout"},
	}
	group := optimizationGroups(failed, map[string]string{"隧道协议": "complete"}, "", "completed")[0]
	if group.Summary.State != "failed" || group.Summary.Status != "未选出结果" {
		t.Fatal(group.Summary)
	}
	for _, want := range []string{"http2", "quic", "198.41.192.27", "下载失败", "上传失败", "download timeout", "upload timeout"} {
		if !strings.Contains(group.Summary.Detail, want) {
			t.Fatal(want, group.Summary.Detail)
		}
	}
	winner := cf.MeasurementRow{ID: "c", Group: "隧道协议", Recommended: true, State: "complete", Status: "已完成"}
	failed = append(failed, winner)
	group = optimizationGroups(failed, map[string]string{"隧道协议": "complete"}, "", "completed")[0]
	if group.Summary.ID != "c" || group.Summary.Detail != "" {
		t.Fatal("failure leaked into successful summary", group.Summary)
	}
}

func TestRunningCollapsedGroupShowsLiveTargetRatherThanPreviousWinner(t *testing.T) {
	for _, label := range []string{"准备访问入口", "隧道协议", "IP 版本", "NAS 入口 IP", "TCP 基线"} {
		rate := 8.26
		live := cf.MeasurementRow{ID: "live", Group: label, IP: "104.18.215.79", State: "running", Status: "正在上传", Upload: &rate, ElapsedMS: 5600}
		rows := []cf.MeasurementRow{{ID: "old", Group: label, State: "complete", Recommended: true}, live, {ID: "next", Group: label, State: "pending"}}
		group := optimizationGroups(rows, map[string]string{label: "running"}, "", "testing")[0]
		if group.Summary.ID != "live" || group.Summary.Upload == nil || *group.Summary.Upload != rate || group.Summary.ElapsedMS != 5600 {
			t.Fatal(label, group.Summary)
		}
	}
}
