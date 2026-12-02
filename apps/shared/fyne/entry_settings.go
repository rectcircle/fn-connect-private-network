package main

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/rectcircle/fn-connect-private-network/internal/client"
	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
)

type entryAddressInput struct {
	widget.Entry
	commit func()
}

func newEntryAddressInput(commit func()) *entryAddressInput {
	v := &entryAddressInput{commit: commit}
	v.ExtendBaseWidget(v)
	return v
}
func (v *entryAddressInput) FocusLost() {
	v.Entry.FocusLost()
	if v.commit != nil {
		v.commit()
	}
}

type entrySettings struct {
	popup                             interface{ Hide() }
	s                                 *nativeSettings
	ctx                               context.Context
	stop                              context.CancelFunc
	cancel                            context.CancelFunc
	mode, family, prefix              *settingsSelect
	address                           *entryAddressInput
	fixed                             *widget.Label
	action                            *touchButton
	status, description               *widget.Label
	progress, history, current        *fyne.Container
	snapshot                          client.EntrySnapshot
	progressCard                      fyne.CanvasObject
	progressUI                        *entryProgressWidgets
	rendering, busy, loading, editing bool
}

func entryText(text string) *widget.Label {
	v := widget.NewLabel(text)
	v.Wrapping = fyne.TextWrapWord
	return v
}
func (s *nativeSettings) newEntrySettings() fyne.CanvasObject {
	ctx, stop := context.WithCancel(s.view.ctx)
	p := &entrySettings{s: s, ctx: ctx, stop: stop}
	s.entry = p
	p.mode = newSettingsSelect(nil, func(value string) {
		if p.rendering {
			return
		}
		i := p.mode.SelectedIndex()
		if i < 0 || i > 4 {
			return
		}
		p.editing = false
		mode := []string{"auto", "performance", "saving", "manual", "dns"}[i]
		p.call("entry-selection", map[string]string{"fnId": p.snapshot.FNID, "mode": mode}, nil)
	})
	p.family = newSettingsSelect([]string{"IPv4", "IPv6"}, func(string) {
		if p.rendering {
			return
		}
		p.editing = true
		i := p.family.SelectedIndex()
		if i < 0 || i > 1 {
			return
		}
		family := []string{"4", "6"}[i]
		var editor cf.AddressEditor
		p.call("cloudflare-address", cf.AddressDraft{Family: family}, func(raw json.RawMessage) {
			_ = json.Unmarshal(raw, &editor)
			p.rendering = true
			p.prefix.Options = editor.Prefixes
			p.prefix.Refresh()
			p.address.SetText("")
			p.fixed.SetText(editor.Fixed + editor.Separator)
			p.prefix.SetSelected(editor.Prefix)
			p.rendering = false
		})
	})
	p.prefix = newSettingsSelect(nil, func(value string) {
		if p.rendering {
			return
		}
		p.editing = true
		family := "4"
		if p.family.SelectedIndex() == 1 {
			family = "6"
		}
		p.call("cloudflare-address", cf.AddressDraft{Family: family, Prefix: value}, func(raw json.RawMessage) {
			var e cf.AddressEditor
			if json.Unmarshal(raw, &e) == nil {
				p.fixed.SetText(e.Fixed + e.Separator)
				p.address.SetText("")
			}
		})
	})
	for _, selectBox := range []*settingsSelect{p.mode, p.family, p.prefix} {
		selectBox.onPopup = func(popup *widget.PopUp) { s.popup = popup }
	}
	p.fixed = widget.NewLabel("")
	p.address = newEntryAddressInput(func() {
		if p.editing && !p.busy {
			p.save()
		}
	})
	p.address.OnChanged = func(string) {
		if !p.rendering {
			p.editing = true
		}
	}
	p.address.SetPlaceHolder(tr("填写地址后缀或粘贴完整 IP"))
	p.address.OnSubmitted = func(string) { p.save() }
	p.action = newTouchButton(tr("触发选择"), p.optimize)
	p.action.Hide()
	p.mode.Disable()
	p.family.Disable()
	p.prefix.Disable()
	p.address.Disable()
	p.address.SetPlaceHolder(tr("待选择"))
	p.status = entryText(tr("正在加载连接状态…"))
	p.description = entryText("")
	p.progress = container.NewVBox()
	p.progress.Hide()
	p.history = container.NewVBox()
	p.current = container.NewVBox()
	p.current.Hide()

	surface := newThemeSurface(theme.ColorNameBackground)
	surface.radius = 10
	p.progressCard = container.NewStack(surface, container.New(layout.NewCustomPaddedLayout(12, 12, 12, 12), p.progress))
	p.progressCard.Hide()
	field := func(label string, input fyne.CanvasObject) fyne.CanvasObject {
		return container.NewVBox(entryCaption(label), container.NewThemeOverride(input, textSizeTheme{theme.Current(), 14}))
	}
	form := container.NewVBox(field(tr("IP 版本"), p.family), field(tr("网段"), p.prefix), field(tr("入口 IP"), container.NewBorder(nil, nil, p.fixed, nil, p.address)), field(tr("入口选择"), p.mode))
	p.description.Importance = widget.LowImportance
	p.status.Importance = widget.LowImportance
	p.action.Importance = widget.HighImportance
	help := entryText(tr("选择本设备连接当前 NAS 时使用的 Cloudflare 入口 IP。可由客户端自动选择，也可手动指定。仅在使用 Cloudflare 隧道时生效。"))
	info := newTouchButtonWithIcon("", theme.QuestionIcon(), nil)
	info.Importance = widget.LowImportance
	info.OnTapped = func() { s.popup = showSettingsHint(s.view.window, info, help) }
	heading := container.NewHBox(settingsSectionTitle(tr("Cloudflare 入口配置")), info)
	card := settingsCard(container.NewVBox(heading, form, container.NewThemeOverride(p.description, textSizeTheme{theme.Current(), 12}), container.NewHBox(p.action), container.NewThemeOverride(p.status, textSizeTheme{theme.Current(), 12}), p.current, p.progressCard, p.history))
	p.load()
	go func() {
		timer := time.NewTicker(2 * time.Second)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				fyne.Do(func() {
					if ctx.Err() == nil {
						p.load()
					}
				})
			}
		}
	}()
	return card
}
func (p *entrySettings) call(method string, in any, done func(json.RawMessage)) {
	if p.ctx.Err() != nil || p.busy {
		return
	}
	p.busy = true
	p.action.Disable()
	go func() {
		var raw json.RawMessage
		err := p.s.view.backend.Call(p.ctx, method, in, &raw)
		fyne.Do(func() {
			if p.ctx.Err() != nil {
				return
			}
			p.busy = false
			p.action.Enable()
			if err != nil {
				dialog.ShowError(err, p.s.view.window)
				return
			}
			if done != nil {
				done(raw)
			} else {
				p.load()
			}
		})
	}()
}
func (p *entrySettings) load() {
	if p.ctx.Err() != nil || p.busy || p.loading || p.editing || p.popup != nil || p.s.view.window.Canvas().Focused() == p.address {
		return
	}
	p.loading = true
	go func() {
		var snapshot client.EntrySnapshot
		err := p.s.view.backend.Call(p.ctx, "cloudflare-entry", map[string]bool{"localOnly": true}, &snapshot)
		fyne.Do(func() {
			p.loading = false
			if p.ctx.Err() != nil {
				return
			}
			if err != nil {
				p.status.SetText(err.Error())
				p.status.Show()
				return
			}
			if len(snapshot.Controls.FamilyTitles) == 0 {
				p.status.SetText(tr("入口选择设置读取失败"))
				p.status.Show()
				return
			}
			p.render(snapshot)
		})
	}()
}
func (p *entrySettings) render(snapshot client.EntrySnapshot) {
	oldHistory := p.snapshot.Controls.History
	p.snapshot = snapshot
	c := snapshot.Controls
	p.rendering = true
	defer func() { p.rendering = false }()
	p.mode.Options = append([]string{}, c.Selection.Titles...)
	for i := range p.mode.Options {
		p.mode.Options[i] = tr(p.mode.Options[i])
	}
	p.mode.Refresh()
	if c.Selection.Index >= 0 && c.Selection.Index < len(p.mode.Options) {
		p.mode.SetSelectedIndex(c.Selection.Index)
	}
	p.family.Options = append([]string{}, c.FamilyTitles...)
	for i := range p.family.Options {
		p.family.Options[i] = tr(p.family.Options[i])
	}
	p.family.Refresh()
	if c.Editor.Pending {
		p.family.ClearSelected()
	} else if c.Editor.Family == "6" {
		p.family.SetSelectedIndex(1)
	} else {
		p.family.SetSelectedIndex(0)
	}
	p.prefix.Options = c.Editor.Prefixes
	p.prefix.Refresh()
	p.prefix.SetSelected(c.Editor.Prefix)
	p.address.SetText(c.Editor.Suffix)
	p.fixed.SetText(c.Editor.Fixed + c.Editor.Separator)
	if c.Editor.Placeholder != "" {
		p.family.PlaceHolder = tr(c.Editor.Placeholder)
		p.prefix.PlaceHolder = tr(c.Editor.Placeholder)
	}
	p.family.Refresh()
	p.prefix.Refresh()
	p.address.SetPlaceHolder(tr(c.Editor.Placeholder))
	if c.Selection.Available && !p.busy {
		p.mode.Enable()
	} else {
		p.mode.Disable()
	}
	p.description.Importance = widget.LowImportance
	p.status.Importance = widget.LowImportance
	p.description.SetText(tr(c.Selection.Description))
	p.action.SetText(tr(c.Action))
	if c.Action == "" {
		p.action.Hide()
	} else {
		p.action.Show()
	}
	p.action.Importance = widget.HighImportance
	if c.Editable {
		p.family.Enable()
		p.prefix.Enable()
		p.address.Enable()
	} else {
		p.family.Disable()
		p.prefix.Disable()
		p.address.Disable()
	}
	statusLines := strings.Split(c.Status, "\n")
	for i, line := range statusLines {
		if line != "" && !strings.HasPrefix(line, c.Editor.IP+" · ") {
			statusLines[i] = tr(line)
		}
	}
	p.status.SetText(strings.Join(statusLines, "\n"))
	if p.current != nil {
		p.current.RemoveAll()
		p.current.Hide()
	}
	if c.Current != nil {
		if p.current != nil {
			p.status.Hide()
			p.current.Add(entryCaption(tr("当前入口最新测试结果")))
			p.current.Add(p.measurementRow(*c.Current))
			p.current.Show()
		} else {
			p.status.SetText(entryMetric(*c.Current))
		}
	} else {
		p.status.Show()
	}
	if c.Progress != nil {
		p.renderProgress(*c.Progress)
	} else if !p.busy && p.popup == nil {
		p.progress.RemoveAll()
		p.progress.Hide()
		p.progressCard.Hide()
	}
	if !reflect.DeepEqual(oldHistory, c.History) || len(p.history.Objects) == 0 {
		p.history.RemoveAll()
		if len(c.History) > 0 {
			p.history.Add(settingsSectionTitle(tr("最近入口记录")))
		}
		for i := len(c.History) - 1; i >= 0; i-- {
			r := c.History[i]
			timestamp := r.At
			if at, err := time.Parse(time.RFC3339Nano, r.At); err == nil {
				timestamp = at.Local().Format("2006/01/02 15:04")
			}
			heading := entryText(tr(r.Outcome))
			heading.TextStyle.Bold = true
			record := container.NewVBox(entryCaption(timestamp+" · "+tr(r.Reason)), heading)
			if r.Transition != "" {
				record.Add(entryCaption(r.Transition))
			}
			if r.Metrics != nil {
				record.Add(p.measurementRow(*r.Metrics))
			}
			if r.Detail != "" {
				detail := r.Detail
				link := widget.NewHyperlink(tr(r.Outcome), nil)
				link.OnTapped = func() { dialog.ShowInformation(tr("详细信息"), detail, p.s.view.window) }
				record.Objects[1] = link
			}
			p.history.Add(record)
			if i > 0 {
				p.history.Add(widget.NewSeparator())
			}
		}
	}
}
func entryMetric(row cf.MeasurementRow) string {
	parts := []string{row.IP, row.Location}
	if row.Download != nil {
		parts = append(parts, fmt.Sprintf("%s %.2f Mbps", tr("下载"), *row.Download))
	}
	if row.Upload != nil {
		parts = append(parts, fmt.Sprintf("%s %.2f Mbps", tr("上传"), *row.Upload))
	}
	parts = append(parts, tr(row.Status))
	nonempty := parts[:0]
	for _, part := range parts {
		if part != "" {
			nonempty = append(nonempty, part)
		}
	}
	return strings.Join(nonempty, " · ")
}
func entryCaption(text string) fyne.CanvasObject {
	label := entryText(text)
	label.Importance = widget.LowImportance
	return container.NewThemeOverride(label, textSizeTheme{theme.Current(), 12})
}
func (p *entrySettings) newMetricCard() *entryMetricCard {
	return newEntryMetricCard(func(detail string) { dialog.ShowInformation(tr("详细信息"), detail, p.s.view.window) })
}
func (p *entrySettings) measurementRow(row cf.MeasurementRow) fyne.CanvasObject {
	card := p.newMetricCard()
	card.update(row)
	return card.root
}
func nonemptyEntryParts(parts []string) []string {
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}
func (p *entrySettings) save() {
	p.editing = false
	family := "4"
	if p.family.SelectedIndex() == 1 {
		family = "6"
	}
	in := client.EntryEditRequest{FNID: p.snapshot.FNID, Address: cf.AddressDraft{Family: family, Prefix: p.prefix.Selected, Suffix: p.address.Text}}
	p.call("prepare-cloudflare-entry", in, func(raw json.RawMessage) {
		var preview client.EntryEditPreview
		_ = json.Unmarshal(raw, &preview)
		if preview.Editor.Error != "" {
			dialog.ShowInformation(tr("地址校验失败"), tr(preview.Editor.Error), p.s.view.window)
			return
		}
		if !preview.Changed {
			return
		}
		apply := func() {
			p.call("set-cloudflare-entry", client.CloudflareEntryRequest{FNID: in.FNID, ManualAddress: true, Settings: preview.Settings, ExpectedSettings: &preview.Previous}, nil)
		}
		if preview.Confirm {
			p.confirm(tr("应用入口设置？"), tr("当前使用 Cloudflare 时会立即重新连接，正在进行的访问可能中断。"), tr("应用"), func(ok bool) {
				if ok {
					apply()
				} else {
					p.load()
				}
			})
		} else {
			apply()
		}
	})
}
func (p *entrySettings) optimize() {
	if p.cancel != nil {
		p.cancel()
		p.action.Disable()
		return
	}
	p.call("measurement-preview", client.MeasurementPreviewRequest{Kind: "entry"}, func(raw json.RawMessage) {
		var preview client.MeasurementPreview
		_ = json.Unmarshal(raw, &preview)
		p.confirm(tr(preview.Title), strings.Join(preview.Messages, "\n\n"), tr("开始测试"), func(ok bool) {
			if ok {
				p.run(preview)
			}
		})
	})
}
func (p *entrySettings) run(preview client.MeasurementPreview) {
	backend, ok := p.s.view.backend.(streamClient)
	if !ok {
		return
	}
	ctx, cancel := context.WithCancel(p.ctx)
	p.cancel = cancel
	p.s.start.Disable()
	p.busy = true
	p.mode.Disable()
	p.family.Disable()
	p.prefix.Disable()
	p.address.Disable()
	p.action.Enable()
	p.action.SetText(tr("取消入口测试"))
	p.action.Importance = widget.MediumImportance
	var last client.EntrySnapshot
	go func() {
		err := backend.Stream(ctx, preview.Action, nil, func(raw json.RawMessage) (bool, error) {
			var next client.EntrySnapshot
			if e := json.Unmarshal(raw, &next); e != nil {
				return false, e
			}
			last = next
			fyne.Do(func() {
				if ctx.Err() == nil {
					p.renderProgress(next.View)
				}
			})
			return next.Stage == "completed", nil
		})
		fyne.Do(func() {
			p.cancel = nil
			p.busy = false
			p.action.Enable()
			if p.ctx.Err() != nil {
				return
			}
			if ctx.Err() != nil {
				p.finish()
				return
			}
			if err != nil {
				dialog.ShowError(err, p.s.view.window)
				p.finish()
				return
			}
			if preview.Review {
				p.review(last)
			} else {
				p.finish()
			}
		})
	}()
}
func (p *entrySettings) close() {
	p.stop()
	if p.cancel != nil {
		p.cancel()
	}
	if p.popup != nil {
		p.popup.Hide()
		p.popup = nil
	}
}
func (p *entrySettings) confirm(title, message, action string, answer func(bool)) {
	body := container.NewVBox()
	for i, paragraph := range strings.Split(message, "\n\n") {
		if i == 0 {
			body.Add(entryText(tr(paragraph)))
		} else {
			body.Add(entryCaption(tr(paragraph)))
		}
	}
	p.popup = showSettingsConfirmation(p.s.view.window, title, action, body, func(ok bool) {
		p.popup = nil
		if p.ctx.Err() == nil {
			answer(ok)
		}
	})
}
func (p *entrySettings) finish() {
	p.s.start.Enable()
	p.progress.RemoveAll()
	p.progress.Hide()
	p.progressCard.Hide()
	p.load()
}
func (p *entrySettings) review(result client.EntrySnapshot) {
	list := container.NewVBox()
	selected := ""
	var labels, ids []string
	var choices []*widget.RadioGroup
	recommended := ""
	for _, row := range result.View.Rows {
		if row.Eligible && !result.ApplyBlocked {
			label := fmt.Sprintf("%d", len(choices)+1)
			labels = append(labels, label)
			ids = append(ids, row.IP)
			choice := widget.NewRadioGroup([]string{label}, nil)
			choices = append(choices, choice)
			list.Add(container.NewBorder(nil, nil, choice, nil, p.measurementRow(row)))
			list.Add(widget.NewSeparator())
			if row.Recommended {
				recommended = label
			}
		}
	}
	for _, row := range result.View.Rows {
		if !row.Eligible || result.ApplyBlocked {
			list.Add(p.measurementRow(row))
			list.Add(widget.NewSeparator())
		}
	}
	applying := false
	resultDialog := dialog.NewCustom(tr("选择 Cloudflare 入口"), tr("保留当前配置"), container.NewVScroll(list), p.s.view.window)
	resultDialog.SetOnClosed(func() {
		p.popup = nil
		if !applying {
			p.finish()
		}
	})
	applyButton := newTouchButton(tr("应用所选入口"), func() {
		if selected == "" {
			return
		}
		ip := ""
		for i, label := range labels {
			if label == selected {
				ip = ids[i]
			}
		}
		applying = true
		resultDialog.Hide()
		p.call("prepare-entry-application", client.EntryApplicationSelection{FNID: result.FNID, IP: ip, TestedAt: result.TestedAt}, func(raw json.RawMessage) {
			var preview client.EntryApplicationPreview
			if err := json.Unmarshal(raw, &preview); err != nil {
				dialog.ShowError(err, p.s.view.window)
				p.finish()
				return
			}
			if !preview.Changed {
				dialog.ShowInformation(tr(preview.Title), "", p.s.view.window)
				p.finish()
				return
			}
			apply := func() { p.call("set-cloudflare-entry", preview.Request, func(json.RawMessage) { p.finish() }) }
			if preview.Confirm {
				p.confirm(tr(preview.Title), tr(preview.Message), tr("应用所选入口"), func(ok bool) {
					if ok {
						apply()
					} else {
						p.finish()
					}
				})
			} else {
				apply()
			}
		})
	})
	applyButton.Importance = widget.HighImportance
	applyButton.Disable()
	for _, choice := range choices {
		this := choice
		this.OnChanged = func(value string) {
			if value != "" {
				for _, other := range choices {
					if other != this && other.Selected != "" {
						other.SetSelected("")
					}
				}
			}
			selected = value
			if value != "" {
				applyButton.Enable()
			} else {
				applyButton.Disable()
			}
		}
	}
	for _, choice := range choices {
		if choice.Options[0] == recommended {
			choice.SetSelected(recommended)
		}
	}

	resultDialog.SetButtons([]fyne.CanvasObject{newTouchButton(tr("保留当前配置"), resultDialog.Hide), applyButton})
	size := p.s.view.window.Canvas().Size()
	resultDialog.Resize(fyne.NewSize(min(size.Width-24, 640), min(size.Height-48, 520)))
	p.popup = resultDialog
	resultDialog.Show()
}
