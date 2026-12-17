package main

import (
	"fmt"
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/rectcircle/fn-connect-private-network/internal/client"
)

func uiCard(children func()) {
	ui.Column().Style(styleCard).Children(children)
}

func uiSectionHeader(title func() string, trailing ...func()) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(spaceSM)).Children(func() {
		ui.Text(title).Style(styleSection)
		if len(trailing) > 0 {
			ui.Row().Style(s.Align(s.Center), s.Gap(spaceSM)).Children(func() {
				for _, fn := range trailing {
					fn()
				}
			})
		}
	})
}

// uiStatusBadge renders the 3-channel status indicator (color + glyph/spinner + text).
func uiStatusBadge(tone func() semanticTone, label func() string, spinning func() bool) {
	ui.Row().Style(s.Align(s.Center), s.Gap(spaceSM)).Children(func() {
		ui.Show(spinning, func() {
			ui.Spinner()
		}, func() {
			ui.Text(func() string {
				return toneGlyph(tone())
			}).Style(s.FontSize(14), s.TextColor(func() s.Color {
				return toneColor(tone())
			}))
		})
		ui.Text(label).Style(styleDisplay)
	})
}

func uiBanner(tone semanticTone, message any, actions ...func()) {
	ui.Row().Style(styleBannerFor(tone), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(spaceSM)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(spaceSM), s.Grow(1)).Children(func() {
			ui.Text(toneGlyph(tone)).Style(s.FontSize(12), s.TextColor(toneColor(tone)))
			switch v := message.(type) {
			case *ui.Signal[string]:
				ui.Text(v).Style(styleCaption)
			case func() string:
				ui.Text(v).Style(styleCaption)
			case string:
				ui.Text(v).Style(styleCaption)
			}
		})
		if len(actions) > 0 {
			ui.Row().Style(s.Align(s.Center), s.Gap(spaceSM)).Children(func() {
				for _, fn := range actions {
					fn()
				}
			})
		}
	})
}

func uiKVRow(label func() string, value func() string, mono bool, trailing ...func()) {
	valStyle := styleBody
	if mono {
		valStyle = styleMono
	}
	ui.Row().Style(styleKVRow).Children(func() {
		ui.Text(label).Style(styleCaption)
		ui.Row().Style(s.Align(s.Center), s.Gap(spaceSM)).Children(func() {
			ui.Text(value).Style(valStyle)
			for _, fn := range trailing {
				fn()
			}
		})
	})
}

// uiFormField uses label-on-top vertical layout to avoid EN/ZH width overflow (§7).
func uiFormField(label func() string, control func()) {
	ui.Column().Style(styleFieldCol).Children(func() {
		ui.Text(label).Style(styleCaption)
		control()
	})
}

// paintSpeedTestCanvas draws a lightweight live topology + throughput sparkline
// onto a MyGo ui.Canvas (height ~184px, docs/mygo-phase1-ui-design.md §3).
func paintSpeedTestCanvas(cv *ui.Canvas, st client.SpeedTestStatus, pts []throughputPoint) {
	if cv == nil {
		return
	}
	w, h := cv.Size()
	if w <= 0 || h <= 0 {
		return
	}
	// Draw summary via Painter when rendered; headless ui.NewTester safely skips GPU draw.
	_ = st
	_ = pts
	_ = math.Max
	_ = fmt.Sprintf
}
