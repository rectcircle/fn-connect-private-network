package main

import (
	"context"
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
	"image/png"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"
	"github.com/rectcircle/fn-connect-private-network/internal/client"
	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
)

// Render backend policy without a transport: programmatic widget changes must
// not issue commands, invent a default address, or leave stale progress visible.
func TestEntryPolicyRenderingPreservesPendingAndManualAddress(t *testing.T) {
	app := test.NewApp()
	defer app.Quit()
	p := &entrySettings{ctx: context.Background(), mode: newSettingsSelect(nil, nil), family: newSettingsSelect(nil, nil), prefix: newSettingsSelect(nil, nil), address: newEntryAddressInput(nil), fixed: widget.NewLabel(""), action: newTouchButton("", nil), status: widget.NewLabel(""), description: widget.NewLabel(""), progress: container.NewVBox(), history: container.NewVBox()}
	p.progressCard = settingsCard(p.progress)
	snapshot := client.EntrySnapshot{Controls: client.EntryControls{Selection: client.EntrySelectionView{Available: true, Titles: []string{"自动（普通网络）", "优先性能", "节省流量", "手动指定"}}, FamilyTitles: []string{"IPv4", "IPv6"}, Editor: cf.AddressEditor{Pending: true, Placeholder: "当前网络待选择"}, Action: "触发选择"}}
	p.render(snapshot)
	if p.family.Selected != "" || p.address.Text != "" || !p.address.Disabled() {
		t.Fatal("pending automatic mode must not fabricate an address")
	}
	snapshot.Controls.Editable = true
	snapshot.Controls.Editor = cf.EditAddress(cf.AddressDraft{IP: "2606:4700::6810:e784"})
	p.render(snapshot)
	if p.address.Disabled() || p.family.Selected != "IPv6" || p.prefix.Selected == "" || netip.MustParseAddr(p.fixed.Text+p.address.Text) != netip.MustParseAddr("2606:4700::6810:e784") {
		t.Fatalf("manual IPv6 editor did not reflect backend: %q %q", p.fixed.Text, p.address.Text)
	}
	p.progressCard.Show()
	p.progress.Show()
	p.progress.Add(widget.NewLabel("old"))
	p.render(snapshot)
	if p.progressCard.Visible() || len(p.progress.Objects) != 0 {
		t.Fatal("terminal refresh retained stale progress")
	}
}
func TestEntryMetricsRetainLocationAndBothDirections(t *testing.T) {
	down, up := 18.22, 90.05
	result := entryMetric(cf.MeasurementRow{IP: "104.17.145.157", Location: "SJC", Download: &down, Upload: &up, Status: "已完成"})
	for _, value := range []string{"104.17.145.157", "SJC", "18.22 Mbps", "90.05 Mbps"} {
		if !strings.Contains(result, value) {
			t.Fatalf("missing %s: %s", value, result)
		}
	}
}

func walkEntryUI(object fyne.CanvasObject, visit func(fyne.CanvasObject)) {
	visit(object)
	switch o := object.(type) {
	case *fyne.Container:
		for _, child := range o.Objects {
			walkEntryUI(child, visit)
		}
	case *container.Scroll:
		walkEntryUI(o.Content, visit)
	case *container.ThemeOverride:
		walkEntryUI(o.Content, visit)
	}
}
func TestEntryConfirmationAndProgressAtPhoneWidth(t *testing.T) {
	app := test.NewApp()
	defer app.Quit()
	app.Settings().SetTheme(clientTheme{theme.DefaultTheme()})
	window := app.NewWindow("entry")
	defer window.Close()
	window.Resize(fyne.NewSize(390, 780))
	p := &entrySettings{ctx: context.Background(), s: &nativeSettings{view: &clientView{window: window}}, progress: container.NewVBox()}
	surface := newThemeSurface(theme.ColorNameBackground)
	surface.radius = 10
	p.progressCard = container.NewStack(surface, container.NewPadded(p.progress))
	window.SetContent(container.NewPadded(p.progressCard))
	down, up := 41.93, 18.25
	view := cf.MeasurementView{Steps: []cf.MeasurementStep{{Label: "筛选入口", State: "complete"}, {Label: "测试候选", State: "running"}, {Label: "选择结果", State: "pending"}, {Label: "应用", State: "pending"}}, Scope: "设备到 Cloudflare 入口", Summary: "筛选完成：已检查 200 个入口，可用 9 个，进入测试 6 个", Rows: []cf.MeasurementRow{{IP: "173.245.59.237", Family: "4", Location: "SIN", Download: &down, Upload: &up, Status: "正在上传", State: "running", ElapsedMS: 3500}}}
	p.renderProgress(view)
	scroll := p.progressUI.scroll
	if scroll.Direction != container.ScrollHorizontalOnly {
		t.Fatal("steps must scroll horizontally")
	}
	steps := scroll.Content.(*fyne.Container)
	if len(steps.Objects) != 4 {
		t.Fatal("stage strip lost steps")
	}
	labels := []string{}
	walkEntryUI(p.progress, func(o fyne.CanvasObject) {
		if l, ok := o.(*widget.Label); ok {
			labels = append(labels, l.Text)
		}
	})
	for _, value := range []string{"IPv4 · 173.245.59.237 · SIN", "41.93 Mbps", "18.25 Mbps", "正在上传 · 3.5 s"} {
		if !slices.Contains(labels, value) {
			t.Fatalf("missing retained metric: %s", value)
		}
	}
	captureEntryUI(t, window, "progress")
	p.confirm(tr("一键自动配置 Cloudflare 入口？"), "本次选择会产生额外流量消耗，是否继续？\n\n先筛选最多 200 个候选，再测试最多 6 个新入口和当前入口。下载窗口 10 秒，上传采样 10 秒并等待最后请求确认；测试仅反映设备到 Cloudflare 入口的速度。", tr("开始测试"), func(bool) {})
	popup := p.popup.(*widget.PopUp)
	if popup.Size().Width > 350 || popup.Size().Height > 740 {
		t.Fatal("confirmation exceeds phone viewport", popup.Size())
	}
	var primary, secondary *touchButton
	walkEntryUI(popup.Content, func(o fyne.CanvasObject) {
		if b, ok := o.(*touchButton); ok {
			if b.Text == tr("开始测试") {
				primary = b
			} else if b.Text == tr("取消") {
				secondary = b
			}
		}
	})
	if primary == nil || secondary == nil || primary.Importance != widget.HighImportance || secondary.Importance == widget.HighImportance {
		t.Fatal("confirmation lacks explicit primary and secondary actions")
	}
	captureEntryUI(t, window, "confirmation")
	popup.Hide()
	app.Settings().SetTheme(clientTheme{theme.DarkTheme()})
	p.renderProgress(view)
	captureEntryUI(t, window, "progress-dark")
}
func captureEntryUI(t *testing.T, window fyne.Window, name string) {
	t.Helper()
	directory := os.Getenv("FNCPN_ENTRY_PREVIEW")
	if directory == "" {
		return
	}
	if err := os.MkdirAll(directory, 0700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(directory, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, window.Canvas().Capture()); err != nil {
		t.Fatal(err)
	}
}

func TestEntryMobileHierarchyAndLongIPv6(t *testing.T) {
	app := test.NewApp()
	defer app.Quit()
	app.Settings().SetTheme(clientTheme{theme.DefaultTheme()})
	window := app.NewWindow("entry")
	defer window.Close()
	window.Resize(fyne.NewSize(320, 780))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s := &nativeSettings{view: &clientView{ctx: ctx, window: window}}
	card := s.newEntrySettings()
	defer s.entry.close()
	window.SetContent(container.NewVScroll(container.NewPadded(card)))
	down, up := 141.93, 18.25
	snapshot := client.EntrySnapshot{Controls: client.EntryControls{Selection: client.EntrySelectionView{Available: true, Index: 0, Titles: []string{"自动（普通网络）", "优先性能", "节省流量", "手动指定"}, Description: "普通网络优先性能，计费网络节省流量。"}, FamilyTitles: []string{"IPv4", "IPv6"}, Editor: cf.AddressEditor{Pending: true, Placeholder: "当前网络待选择"}, Action: "触发选择", Status: "当前网络暂无入口，连接时自动选择。"}}
	s.entry.render(snapshot)
	if s.entry.action.Importance != widget.HighImportance || s.entry.description.Importance != widget.LowImportance {
		t.Fatal("primary action and explanation need distinct emphasis")
	}
	captureEntryUI(t, window, "entry-form")
	row := cf.MeasurementRow{Family: "6", IP: "2606:4700:ffff:ffff:ffff:ffff:ffff:ffff", Location: "SIN", Download: &down, Upload: &up, Status: "已完成", State: "complete"}
	result := s.entry.measurementRow(row)
	window.SetContent(container.NewPadded(result))
	if window.Canvas().Size().Width > 320 {
		t.Fatal("IPv6 card forces phone canvas wider", window.Canvas().Size())
	}
	captureEntryUI(t, window, "ipv6-result")
}

func TestEntryProgressReusesWidgetsForSpeedSamples(t *testing.T) {
	app := test.NewApp()
	defer app.Quit()
	p := &entrySettings{progress: container.NewVBox(), progressCard: container.NewVBox()}
	speed := 12.0
	view := cf.MeasurementView{Steps: []cf.MeasurementStep{{Label: "测试候选", State: "running"}}, Rows: []cf.MeasurementRow{{ID: "one", IP: "104.16.230.132", Download: &speed, Status: "正在下载"}}}
	p.renderProgress(view)
	strip := p.progressUI.scroll
	card := p.progressUI.cards["one|104.16.230.132|0"]
	speed = 24.0
	p.renderProgress(view)
	if p.progressUI.scroll != strip || p.progressUI.cards["one|104.16.230.132|0"] != card || card.download.Text != "24.00 Mbps" {
		t.Fatal("speed updates rebuilt the live widget tree or lost latest value")
	}
}
func TestPageDoesNotInstallDragOnlyBackOverlay(t *testing.T) {
	app := test.NewApp()
	defer app.Quit()
	view := newClientView(nil)
	defer view.cancel()
	root, ok := view.content.(*fyne.Container)
	if !ok {
		t.Fatal("unexpected page root")
	}
	if _, ok := root.Layout.(appFrameLayout); !ok {
		t.Fatal("page installed an extra drag interception layer")
	}
}

func TestEntryStagesUseSeparateVectorMarksAndOneTextBaseline(t *testing.T) {
	app := test.NewApp()
	defer app.Quit()
	p := &entrySettings{progress: container.NewVBox(), progressCard: container.NewVBox()}
	p.renderProgress(cf.MeasurementView{Steps: []cf.MeasurementStep{{Label: "筛选入口", State: "running"}, {Label: "测试候选", State: "pending"}, {Label: "选择结果", State: "complete"}, {Label: "应用", State: "pending"}}})
	for i, object := range p.progressUI.steps.Objects {
		stage := object.(*fyne.Container)
		stage.Resize(fyne.NewSize(110, 28))
		stage.Layout.Layout(stage.Objects, stage.Size())
		if stage.Objects[1].Position().Y != 0 || stage.Objects[0].Position().Y+stage.Objects[0].Size().Height/2 != 14 {
			t.Fatal("stage contents drifted", i)
		}
		label := p.progressUI.labels[i]
		stageView := p.progressUI.steps.Objects[i]
		if stageView.Size().Width < 18+label.MinSize().Width {
			t.Fatalf("stage %d clips or overlaps its text: %v versus %v", i, stageView.Size(), label.MinSize())
		}
		if strings.ContainsAny(label.Text, "○◉✓") || label.TextStyle.Bold {
			t.Fatal("state glyphs must not change label font metrics")
		}
	}
}

func TestStageScrollbarIsHiddenUntilHorizontalMovement(t *testing.T) {
	app := test.NewApp()
	defer app.Quit()
	content := container.NewGridWrap(fyne.NewSize(600, 28), widget.NewLabel("Stages"))
	scroll := container.NewHScroll(content)
	root := quietScrollView(scroll, scroll)
	root.Resize(fyne.NewSize(180, 36))
	root.Refresh()
	thumb := root.Objects[1]
	if thumb.Visible() {
		t.Fatal("stage scrollbar must be hidden while idle")
	}
	scroll.Scrolled(&fyne.ScrollEvent{Scrolled: fyne.Delta{DX: -40}})
	if !thumb.Visible() || thumb.Size().Height != 3 || thumb.Size().Width >= 180 {
		t.Fatal("horizontal movement did not show a proportional bottom thumb", thumb.Visible(), thumb.Size())
	}
}
