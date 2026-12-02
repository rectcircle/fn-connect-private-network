package client

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"github.com/rectcircle/fn-connect-private-network/internal/ipc"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

func TestEntryFormThroughWrappedManager(t *testing.T) {
	manager, _, _, _, _ := coordinationFixture(t)
	wrapped := &struct{ *Manager }{Manager: manager}
	request, err := ipc.NewRequest("wrapped-entry", "cloudflare-entry", map[string]bool{"localOnly": true})
	if err != nil {
		t.Fatal(err)
	}
	response := NewWithRuntime(wrapped).Handle(t.Context(), request)
	if !response.OK {
		t.Fatal(response.Error)
	}
	var snapshot EntrySnapshot
	if err := json.Unmarshal(response.Result, &snapshot); err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Controls.FamilyTitles) != 2 || len(snapshot.Controls.Selection.Titles) == 0 || snapshot.Controls.Action == "" {
		t.Fatalf("missing entry form controls: %+v", snapshot.Controls)
	}
}

func TestEntryPresentationDoesNotChangePersistedSchemas(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	cfg, _ := m.store.Load()
	original := model.CloudflareEntry{IPVersion: "4", IP: "104.16.1.1", Source: "manual"}
	if err := m.store.saveEntry(cfg.FNID, original); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(m.store.entryPath())
	view := m.entryEnvelope(context.Background(), CloudflareEntryStatus{FNID: cfg.FNID, Settings: original})
	b, _ := json.Marshal(view)
	if len(b) == 0 || view.Controls.Smart || !view.Controls.Editable || view.Controls.Editor.IP != "104.16.1.1" {
		t.Fatal(view)
	}
	after, _ := os.ReadFile(m.store.entryPath())
	if string(before) != string(after) {
		t.Fatal("presentation mutated persisted entry")
	}
	if _, err := m.store.loadEntries(); err != nil {
		t.Fatal(err)
	}
}
func TestEntryPreviewDoesNotApplyOrConfirmUnchangedAddress(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	cfg, _ := m.store.Load()
	saved := model.CloudflareEntry{IPVersion: "4", IP: "104.16.1.1", Source: "manual"}
	_ = m.store.saveEntry(cfg.FNID, saved)
	out, err := m.PrepareCloudflareEntry(t.Context(), EntryEditRequest{FNID: cfg.FNID, Address: cf.AddressDraft{IP: "104.16.1.1"}})
	if err != nil || out.Changed || out.Confirm {
		t.Fatal(out, err)
	}
	_, err = m.PrepareCloudflareEntry(t.Context(), EntryEditRequest{FNID: "other", Address: cf.AddressDraft{IP: "104.16.1.1"}})
	if err == nil {
		t.Fatal("cross-NAS preview accepted")
	}
	got, _ := m.store.loadEntry(cfg.FNID)
	if got != saved {
		t.Fatal("preview mutated entry")
	}
}
func TestEntryViewRetainsBothTerminalMetricsAndRejectsPartialRecommendation(t *testing.T) {
	out := CloudflareEntryStatus{Stage: "completed", Rounds: 1, TestedAt: time.Now().Format(time.RFC3339), Samples: []cf.Sample{{IP: "104.16.1.1", Complete: true, Mbps: 20}}, UploadSamples: []cf.Sample{{IP: "104.16.1.1", Error: "timeout"}}}
	view := entryView(out)
	if len(view.Rows) != 1 || view.Rows[0].Download == nil || view.Rows[0].Eligible || view.Rows[0].State != "failed" {
		t.Fatal(view)
	}
}

func TestEntryHistoryReadsFrozenSchemaOneWithoutRewritingIt(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	fixture := []byte(`{"version":1,"nas":{"old-nas":{"mode":"manual","profiles":{},"records":[{"at":"2026-01-02T03:04:05Z","reason":"手动配置","from":"","to":"104.16.1.1","outcome":"已应用"}]}}}`)
	if err := writeClientFileAtomic(m.smartPath(), fixture); err != nil {
		t.Fatal(err)
	}
	f, err := m.readSmart()
	if err != nil || f.NAS["old-nas"].Mode != "manual" || len(f.NAS["old-nas"].Records) != 1 {
		t.Fatal(f, err)
	}
	before, _ := os.ReadFile(m.smartPath())
	if string(before) != string(fixture) {
		t.Fatal("old schema was rewritten")
	}
	if err := writeClientFileAtomic(m.entryHistoryPath(), []byte(`{"version":99,"rows":{}}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := m.readEntryHistory(); err == nil {
		t.Fatal("unknown history schema accepted")
	}
	m.saveEntryHistory("old-nas", "now", "104.16.1.1")
	after, _ := os.ReadFile(m.entryHistoryPath())
	if string(after) != `{"version":99,"rows":{}}` {
		t.Fatal("unsupported schema overwritten")
	}
}

func TestMeasurementFlowDoesNotCompleteUnreachedStepsOnFailure(t *testing.T) {
	view := entryView(CloudflareEntryStatus{Stage: "failed", Error: "timeout", ScreenTotal: 200, ScreenChecked: 1})
	if view.Steps[0].State != "failed" || view.Steps[1].State != "pending" {
		t.Fatal(view)
	}
	rtt, down := 100.0, 20.0
	view = speedView(SpeedTestStatus{Outcome: "failed", Stage: "completed", Results: []SpeedTestResult{{Link: "cloudflare", Outcome: "failed", LatencyMS: &rtt, DownloadMbps: &down, Error: "timeout"}}})
	if view.Steps[3].State != "failed" || view.Steps[4].State != "pending" {
		t.Fatal(view)
	}
}

func TestMeasurementPreviewOwnsImpactAndModeDecision(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	cfg, _ := m.store.Load()
	raw, err := m.MeasurementPreview(t.Context(), MeasurementPreviewRequest{Kind: "link", Link: "cloudflare-http"})
	if err != nil || len(raw.Messages) == 0 || !strings.Contains(raw.Messages[0], "不切换") {
		t.Fatal(raw, err)
	}
	mixed, err := m.MeasurementPreview(t.Context(), MeasurementPreviewRequest{Kind: "link", Link: "ipv6,cloudflare-http"})
	if err != nil || !strings.Contains(mixed.Messages[0], "重新建立") {
		t.Fatal(mixed, err)
	}
	if _, err := m.MeasurementPreview(t.Context(), MeasurementPreviewRequest{Kind: "link", Link: "unknown"}); err == nil {
		t.Fatal("invalid selection accepted")
	}
	for _, mode := range []string{"manual", "smart"} {
		if err := m.persistSmartMode(cfg.FNID, mode); err != nil {
			t.Fatal(err)
		}
		out, err := m.MeasurementPreview(t.Context(), MeasurementPreviewRequest{Kind: "entry"})
		if err != nil || out.Review != (mode == "manual") {
			t.Fatal(out, err)
		}
	}
}

func TestUnselectedSmartEntryUsesPendingControlsWithoutInventedAddress(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	cfg, _ := m.store.Load()
	out := m.entryEnvelope(t.Context(), CloudflareEntryStatus{FNID: cfg.FNID, Smart: &SmartEntryView{Mode: "smart"}})
	editor := out.Controls.Editor
	if !editor.Pending || editor.Placeholder != "当前网络待选择" || editor.Family != "" || editor.Prefix != "" || editor.Fixed != "" || editor.IP != "" || out.Controls.Action != "触发选择" {
		t.Fatal(out.Controls)
	}
	if out.Controls.Editable {
		t.Fatal("smart entry is editable")
	}
}

func TestEntryScreeningConclusionSurvivesCandidateTestingAndCompletion(t *testing.T) {
	for _, stage := range []string{"testing", "completed", "failed"} {
		out := CloudflareEntryStatus{Stage: stage, ScreenTotal: 200, ScreenChecked: 200, ScreenAvailable: 38, Total: 6}
		view := entryView(out)
		if !strings.Contains(view.Summary, "已检查 200 个入口，可用 38 个，进入测试 6 个") {
			t.Fatal(stage, view.Summary)
		}
	}
}

func TestCurrentEntryKeepsKnownSmartLocationWhenLatestReportOmitsIt(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	cfg, _ := m.store.Load()
	snapshot, _ := m.probe.Snapshot()
	ip := "104.17.145.157"
	report := CloudflareEntryStatus{FNID: cfg.FNID, NetworkFingerprint: snapshot.Fingerprint(), Stage: "completed", Rounds: 1, Samples: []cf.Sample{{IP: ip, Complete: true, Mbps: 18}}, UploadSamples: []cf.Sample{{IP: ip, Complete: true, Mbps: 90}}}
	if err := m.store.saveEntryReport(cfg.FNID, report); err != nil {
		t.Fatal(err)
	}
	out := m.entryEnvelope(t.Context(), CloudflareEntryStatus{FNID: cfg.FNID, Smart: &SmartEntryView{Mode: "smart", IP: ip, Location: "HKG"}})
	if out.Controls.Current == nil || out.Controls.Current.Location != "HKG" {
		t.Fatal(out.Controls.Current)
	}
}

func TestSmartEntryPendingShowsHistoryWithoutApplyingAnotherNetwork(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	cfg, _ := m.store.Load()
	if err := m.updateSmart(cfg.FNID, func(n *smartNAS) {
		n.Profiles["older-network"] = smartProfile{IP: "104.17.145.157", LastUsed: "2026-11-19T13:24:16Z"}
		n.Profiles["other-network"] = smartProfile{IP: "104.17.147.83", LastUsed: "2026-11-20T07:28:04Z", Locations: map[string]string{"104.17.147.83": "SJC"}}
	}); err != nil {
		t.Fatal(err)
	}
	out := m.entryEnvelope(t.Context(), CloudflareEntryStatus{FNID: cfg.FNID, Smart: &SmartEntryView{Mode: "smart"}})
	if !out.Controls.Editor.Pending || out.Controls.Editor.IP != "" || out.Controls.Current != nil || !strings.Contains(out.Controls.Status, "当前网络暂无入口") || strings.Contains(out.Controls.Status, "104.17.147.83") || strings.Contains(out.Controls.Status, "104.17.145.157") {
		t.Fatal(out.Controls)
	}
	for _, in := range []CloudflareEntryStatus{
		{FNID: cfg.FNID, Smart: &SmartEntryView{Mode: "smart", IP: "104.17.145.157"}},
		{FNID: cfg.FNID, ActualIP: "104.17.145.157", Smart: &SmartEntryView{Mode: "smart"}},
	} {
		view := m.entryEnvelope(t.Context(), in)
		if view.Controls.Editor.Pending || view.Controls.Editor.IP != "104.17.145.157" || strings.Contains(view.Controls.Status, "其他网络") {
			t.Fatal(view.Controls)
		}
	}
}

func TestCanceledEntryHistoryHasPlainOutcomeAndNoErrorDetails(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	cfg, _ := m.store.Load()
	records := []SmartEntryRecord{{Outcome: "未切换：context canceled"}, {Outcome: "未切换：已取消"}, {Outcome: "未切换：i/o timeout"}}
	out := m.entryEnvelope(t.Context(), CloudflareEntryStatus{FNID: cfg.FNID, Smart: &SmartEntryView{Mode: "smart", Records: records}})
	for _, row := range out.Controls.History[:2] {
		if row.Outcome != "已取消，继续使用原入口" || row.Detail != "" {
			t.Fatal("cancellation presented as failure", row)
		}
	}
	if out.Controls.History[2].Detail == "" || out.Controls.History[2].Outcome == "已取消，继续使用原入口" {
		t.Fatal("real failures must retain details")
	}
	if records[0].Outcome != "未切换：context canceled" {
		t.Fatal("display must not rewrite stored history")
	}
}

func TestQuickEntryColoVisibleWithoutThroughput(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	m.smartSupported = true
	cfg, err := m.store.Load()
	if err != nil {
		t.Fatal(err)
	}
	const ip = "104.16.1.1"
	quick := CloudflareEntryStatus{Candidates: []string{ip}, Locations: map[string]string{ip: "SIN"}}
	network := m.smartNetwork()
	if err := m.saveSmartProfile(cfg.FNID, network, ip, quick, false); err != nil {
		t.Fatal(err)
	}
	m.smartRecord(cfg.FNID, "节省流量首次连接", "", ip, "已选择可用入口", quick)
	out, err := m.cloudflareEntryStatus(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	controls := m.entryEnvelope(t.Context(), out).Controls
	if controls.Current != nil || !strings.Contains(controls.Status, ip+" · SIN") {
		t.Fatalf("expected location without fabricated throughput: %+v", controls)
	}
	if len(controls.History) != 1 || controls.History[0].Transition != ip+" · SIN" || controls.History[0].Metrics != nil {
		t.Fatalf("unexpected history: %+v", controls.History)
	}
}
