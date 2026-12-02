package main

import (
	"fmt"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
)

// Keep the widget tree stable while streaming progress. Rebuilding every row
// on every speed sample causes repeated font measurement/layout during a drag.
type entryMetricCard struct {
	root                           *fyne.Container
	title, download, upload, state *widget.Label
	failure                        *widget.Hyperlink
	detail                         string
}

func newEntryMetricCard(open func(string)) *entryMetricCard {
	c := &entryMetricCard{title: entryText(""), download: entryText(""), upload: entryText(""), state: entryText("")}
	c.title.TextStyle.Bold = true
	c.title.Wrapping = fyne.TextWrapOff
	c.state.Importance = widget.LowImportance
	for _, label := range []*widget.Label{c.download, c.upload} {
		label.TextStyle.Bold = true
		label.Wrapping = fyne.TextWrapOff
	}
	c.failure = widget.NewHyperlink("", nil)
	c.failure.Wrapping = fyne.TextWrapWord
	c.failure.OnTapped = func() { open(c.detail) }
	c.failure.Hide()
	metric := func(title string, label *widget.Label) fyne.CanvasObject {
		return container.NewVBox(entryCaption(title), container.NewThemeOverride(label, textSizeTheme{theme.Current(), 18}))
	}
	c.root = container.NewVBox(container.NewHScroll(container.NewThemeOverride(c.title, textSizeTheme{theme.Current(), 14})), container.NewGridWithColumns(2, metric(tr("下载"), c.download), metric(tr("上传"), c.upload)), container.NewThemeOverride(c.state, textSizeTheme{theme.Current(), 12}), container.NewThemeOverride(c.failure, textSizeTheme{theme.Current(), 12}))
	return c
}
func (c *entryMetricCard) update(row cf.MeasurementRow) {
	family := row.Family
	if family == "4" || family == "6" {
		family = "IPv" + family
	}
	target := strings.Join(nonemptyEntryParts([]string{family, row.IP, row.Location}), " · ")
	if target == "" {
		target = row.Label
	}
	c.title.SetText(target)
	speed := func(value *float64) string {
		if value == nil {
			return "—"
		}
		return fmt.Sprintf("%.2f Mbps", *value)
	}
	c.download.SetText(speed(row.Download))
	c.upload.SetText(speed(row.Upload))
	status := tr(row.Status)
	if row.ElapsedMS > 0 {
		status += fmt.Sprintf(" · %.1f s", float64(row.ElapsedMS)/1000)
	}
	c.detail = row.Detail
	if row.State == "failed" && row.Detail != "" {
		c.state.Hide()
		c.failure.SetText(status)
		c.failure.Show()
	} else {
		c.failure.Hide()
		c.state.SetText(status)
		c.state.Show()
	}
}

type entryProgressWidgets struct {
	steps          *fyne.Container
	scroll         *container.Scroll
	labels         []*widget.Label
	icons          []*widget.Icon
	states         []string
	scope, summary *widget.Label
	rows           *fyne.Container
	cards          map[string]*entryMetricCard
	keys           []string
}

func (p *entrySettings) renderProgress(view cf.MeasurementView) {
	ui := p.progressUI
	if ui == nil || len(p.progress.Objects) == 0 {
		ui = &entryProgressWidgets{steps: container.NewHBox(), scope: entryText(""), summary: entryText(""), rows: container.NewVBox(), cards: map[string]*entryMetricCard{}}
		ui.scope.Importance = widget.LowImportance
		ui.summary.Importance = widget.LowImportance
		ui.scroll = container.NewHScroll(ui.steps)
		p.progress.RemoveAll()
		p.progress.Add(quietScrollView(ui.scroll, ui.scroll))
		p.progress.Add(container.NewThemeOverride(ui.scope, textSizeTheme{theme.Current(), 12}))
		p.progress.Add(container.NewThemeOverride(ui.summary, textSizeTheme{theme.Current(), 12}))
		p.progress.Add(ui.rows)
		p.progressUI = ui
	}
	if len(ui.labels) != len(view.Steps) {
		ui.steps.RemoveAll()
		ui.labels = nil
		ui.icons = nil
		ui.states = nil
		for range view.Steps {
			label := entryText("")
			label.Wrapping = fyne.TextWrapOff
			ui.labels = append(ui.labels, label)
			stage, icon := newEntryStage(label)
			ui.icons = append(ui.icons, icon)
			ui.states = append(ui.states, "")
			ui.steps.Add(stage)
		}
	}
	stageTextChanged := false
	for i, step := range view.Steps {
		resource := fyne.Resource(theme.NewDisabledResource(theme.RadioButtonIcon()))
		importance := widget.LowImportance
		if step.State == "complete" {
			resource = theme.NewDisabledResource(theme.ConfirmIcon())
		} else if step.State == "running" {
			resource = theme.NewPrimaryThemedResource(theme.RadioButtonCheckedIcon())
			importance = widget.HighImportance
		}
		label := ui.labels[i]
		text := tr(step.Label)
		if label.Text != text {
			label.SetText(text)
			ui.steps.Objects[i].Refresh()
			stageTextChanged = true
		}
		if ui.states[i] != step.State {
			ui.icons[i].SetResource(resource)
			ui.states[i] = step.State
		}
		if label.Importance != importance {
			label.Importance = importance
			label.Refresh()
		}
	}
	if stageTextChanged {
		ui.steps.Refresh()
		ui.scroll.Refresh()
	}
	ui.scope.SetText(tr(view.Scope))
	ui.summary.SetText(tr(view.Summary))
	if view.Scope == "" {
		ui.scope.Hide()
	} else {
		ui.scope.Show()
	}
	if view.Summary == "" {
		ui.summary.Hide()
	} else {
		ui.summary.Show()
	}
	keys := make([]string, len(view.Rows))
	same := len(keys) == len(ui.keys)
	for i, row := range view.Rows {
		key := fmt.Sprintf("%s|%s|%d", row.ID, row.IP, i)
		keys[i] = key
		if same && ui.keys[i] != key {
			same = false
		}
		card := ui.cards[key]
		if card == nil {
			card = p.newMetricCard()
			ui.cards[key] = card
		}
		card.update(row)
	}
	if !same {
		ui.rows.RemoveAll()
		next := map[string]*entryMetricCard{}
		for _, key := range keys {
			card := ui.cards[key]
			next[key] = card
			ui.rows.Add(widget.NewSeparator())
			ui.rows.Add(card.root)
		}
		ui.cards = next
		ui.keys = keys
	}
	p.progress.Show()
	p.progressCard.Show()
}
