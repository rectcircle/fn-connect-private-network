package main

import (
	"math"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/rectcircle/fn-connect-private-network/internal/client"
)

var (
	appIconOnce sync.Once
	appIconBmp  *ui.Bitmap
)

func embeddedAppIconBitmap() *ui.Bitmap {
	appIconOnce.Do(func() {
		raw := loadEmbeddedAppIcon()
		if len(raw) == 0 {
			return
		}
		if bmp, err := ui.DecodeBitmapScaled(raw, 76); err == nil {
			appIconBmp = bmp
		}
	})
	return appIconBmp
}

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

// uiNativeBrandHeader renders Option A's flat brand header (38×38 app icon + name + version).
func uiNativeBrandHeader(versionText string) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(spaceMD)).Children(func() {
		if bmp := embeddedAppIconBitmap(); bmp != nil {
			ui.Image(bmp).Style(s.Width(38), s.Height(38), s.Radius(9))
		}
		ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
			ui.Text("FnCPN").Style(styleNativeBrandName)
			ui.Text("v" + versionText).Style(styleNativeBrandVer)
		})
	})
}

// uiNativeStatusHero renders Option A's large semantic-colored status headline
// with a soft halo status indicator (preserving 3-channel color + glyph/spinner + text).
func uiNativeStatusHero(tone func() semanticTone, label func() string, spinning func() bool) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
		ui.Show(spinning, func() {
			ui.Spinner()
		}, func() {
			ui.Row().Style(
				s.Width(20),
				s.Height(20),
				s.Radius(radiusPill),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Background(func() s.Color { return nativeToneSoftBg(tone()) }),
			).Children(func() {
				ui.Text(func() string {
					return toneGlyph(tone())
				}).Style(s.FontSize(11), s.TextColor(func() s.Color {
					return nativeToneColor(tone())
				}))
			})
		})
		ui.Text(label).Style(styleNativeStatusTitle, s.TextColor(func() s.Color {
			return nativeToneColor(tone())
		}))
	})
}

// uiNativeKVRow renders Option A's left-aligned fixed-column (96px) key-value row
// with selectable value text (aligned with legacy macOS isSelectable = true).
func uiNativeKVRow(label func() string, value func() string, mono bool, trailing ...func()) {
	valStyle := styleNativeKVVal
	if mono {
		valStyle = styleNativeKVValMono
	}
	ui.Row().Style(styleNativeKVRow).Children(func() {
		ui.Text(label).Style(styleNativeKVKey, s.Shrink(0))
		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(spaceSM), s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.Text(value).Selectable().Style(valStyle, s.Grow(1), s.MinWidth(0))
			if len(trailing) > 0 {
				ui.Row().Style(s.Align(s.Center), s.Gap(spaceSM), s.Shrink(0)).Children(func() {
					for _, fn := range trailing {
						fn()
					}
				})
			}
		})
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

// speedTestAnimSnapshot carries an immutable paint snapshot for paintSpeedTestCanvas.
type speedTestAnimSnapshot struct {
	status       client.SpeedTestStatus
	points       []throughputPoint
	echoSent     uint64
	echoReceived uint64
	pingAt       time.Time
	pongAt       time.Time
	epoch        time.Time
}

// paintSpeedTestCanvas draws the 4-layer live topology, directional pulse
// particles, stage-specific metric, and sliding-window throughput sparkline
// onto a MyGo ui.Box().Draw(Painter) surface (height 184px).
type speedTestLineSeg struct {
	x1, y1, x2, y2 float32
	dir            int // -1 for idle single line, 0 for upload lane, 1 for download lane
}

func speedTestLinkSegments(xs []float32, nodeY float32, active bool) []speedTestLineSeg {
	var segs []speedTestLineSeg
	for i := 0; i < len(xs)-1; i++ {
		segA := xs[i] + 31
		segB := xs[i+1] - 31
		if segB <= segA {
			continue
		}
		if !active {
			segs = append(segs, speedTestLineSeg{x1: segA, y1: nodeY, x2: segB, y2: nodeY, dir: -1})
			continue
		}
		segs = append(segs,
			speedTestLineSeg{x1: segA, y1: nodeY - 8, x2: segB, y2: nodeY - 8, dir: 0},
			speedTestLineSeg{x1: segA, y1: nodeY + 8, x2: segB, y2: nodeY + 8, dir: 1},
		)
	}
	return segs
}

func paintSpeedTestCanvas(p *ui.Painter, r ui.Rect, anim speedTestAnimSnapshot, tr func(string) string) {
	if p == nil || r.W <= 0 || r.H <= 0 {
		return
	}
	th := p.Theme()
	bg := th.Background
	cardBg := th.Surface
	border := th.Border
	textCol := th.Text
	mutedCol := th.TextMuted
	accent := th.Accent

	// Canvas container background + 1px border.
	p.Fill(r, bg, 12)
	p.Border(r, border, 1, 12)

	st := anim.status
	stage := strings.TrimSpace(st.Stage)
	if stage == "" {
		stage = "idle"
	}
	flow := strings.TrimSpace(st.Topology.Flow)
	active := st.Active
	moving := active && flow != ""
	reduced := p.ReduceMotion()

	// Layer 1: Top title row (topology.Title · stage localized label).
	var titleParts []string
	if title := strings.TrimSpace(st.Topology.Title); title != "" {
		if tr != nil {
			title = tr(title)
		}
		titleParts = append(titleParts, title)
	}
	if stageText := speedTestStageLabel(stage, tr); stageText != "" {
		titleParts = append(titleParts, stageText)
	}
	header := strings.Join(titleParts, " · ")
	drawCenteredText(p, header, r.X+12, r.Y+10, r.W-24, 13, s.Medium, textCol)

	// Layer 2: 2/3-node topology + dual-channel arrows + directional pulse particles.
	nodes := st.Topology.Nodes
	if len(nodes) < 2 {
		nodes = []client.MeasurementNode{
			{Kind: "device", Label: "当前设备"},
			{Kind: "nas", Label: "NAS"},
		}
	}
	var xs []float32
	if len(nodes) == 3 {
		xs = []float32{r.X + 58, r.X + r.W/2, r.X + r.W - 58}
	} else {
		xs = []float32{r.X + 58, r.X + r.W - 58}
		if len(nodes) > 2 {
			nodes = []client.MeasurementNode{nodes[0], nodes[len(nodes)-1]}
		}
	}

	nodeY := r.Y + 68
	leftEdge := xs[0] + 31
	rightEdge := xs[len(xs)-1] - 31
	now := p.Now()
	if now.IsZero() {
		now = time.Now()
	}
	epoch := anim.epoch
	if epoch.IsZero() {
		epoch = now
	}
	nowSec := now.Sub(epoch).Seconds()
	if nowSec < 0 {
		nowSec = 0
	}

	for _, seg := range speedTestLinkSegments(xs, nodeY, active) {
		if seg.dir < 0 {
			p.Line(seg.x1, seg.y1, seg.x2, seg.y2, 1.5, border)
			continue
		}
		highlight := moving && (flow == "bidirectional" || (flow == "upload" && seg.dir == 0) || (flow == "download" && seg.dir == 1))
		lineCol := border
		lineW := float32(1.5)
		if highlight {
			lineCol = accent
			lineW = 2.5
		}
		p.Line(seg.x1, seg.y1, seg.x2, seg.y2, lineW, lineCol)

		// Directional pulse particles (suppressed under Reduced Motion).
		if highlight && !reduced {
			var positions []float64
			if stage == "latency" {
				var ref time.Time
				hasPulse := false
				if seg.dir == 0 {
					ref = anim.pingAt
					hasPulse = anim.echoSent > 0 && !ref.IsZero()
				} else {
					ref = anim.pongAt
					hasPulse = anim.echoReceived > 0 && !ref.IsZero()
				}
				if hasPulse {
					age := now.Sub(ref).Seconds()
					if age >= 0 && age < 0.25 {
						t := age / 0.25
						positions = []float64{t * t * (3 - 2*t)}
					}
				}
			} else {
				positions = make([]float64, 3)
				for k := 0; k < 3; k++ {
					positions[k] = math.Mod(nowSec*0.65+float64(k)/3.0, 1.0)
				}
			}
			span := float64(rightEdge - leftEdge)
			for _, prog := range positions {
				var px float32
				if seg.dir == 0 {
					px = leftEdge + float32(span*prog)
				} else {
					px = rightEdge - float32(span*prog)
				}
				if px >= seg.x1 && px <= seg.x2 {
					p.Fill(ui.Rect{X: px - 3, Y: seg.y1 - 3, W: 6, H: 6}, accent, 3)
				}
			}
		}
	}

	// Node cards + crisp vector icons + labels.
	for i, nx := range xs {
		box := ui.Rect{X: nx - 27, Y: nodeY - 22, W: 54, H: 44}
		p.Fill(box, cardBg, 10)
		strokeCol := border
		if moving {
			strokeCol = accent
		}
		p.Border(box, strokeCol, 1, 10)
		drawTopologyNodeIcon(p, nodes[i].Kind, nx, nodeY, textCol)

		lbl := nodes[i].Label
		if tr != nil && lbl != "" {
			lbl = tr(lbl)
		}
		drawCenteredText(p, lbl, nx-56, nodeY+26, 112, 10, s.Regular, mutedCol)
	}

	// Layer 3: Large stage-specific semantic metric.
	metric := speedTestStageMetric(st)
	if metric != "" {
		drawCenteredText(p, metric, r.X+12, r.Y+114, r.W-24, 22, s.Semibold, accent)
	}

	// Layer 4: Sliding-window throughput sparkline + baseline.
	baseY := r.Y + r.H - 12
	graphLeft := r.X + 24
	graphW := r.W - 48
	graphH := float32(22)
	if metric == "" {
		graphH = 30
	}
	if graphW > 0 {
		p.Line(graphLeft, baseY, graphLeft+graphW, baseY, 1, border)
		if len(anim.points) > 1 {
			origin, window, winPts := windowThroughputPoints(anim.points, st.TargetSampleMS)
			maxRate := 1.0
			for _, pt := range winPts {
				if pt.Mbps > maxRate {
					maxRate = pt.Mbps
				}
			}
			poly := make([][2]float32, 0, len(winPts))
			for _, pt := range winPts {
				xFrac := (pt.ElapsedMS - origin) / window
				if xFrac < 0 {
					xFrac = 0
				}
				if xFrac > 1 {
					xFrac = 1
				}
				yFrac := pt.Mbps / maxRate
				if yFrac < 0 {
					yFrac = 0
				}
				if yFrac > 1 {
					yFrac = 1
				}
				px := graphLeft + graphW*float32(xFrac)
				py := (baseY - 2) - graphH*float32(yFrac)
				poly = append(poly, [2]float32{px, py})
			}
			if len(poly) > 1 {
				p.StrokePolyline(poly, 1.8, accent)
			}
		}
	}

	// 30 FPS frame driver when active & flowing; static under Reduced Motion.
	if moving && !reduced {
		p.AnimationFrameRate(30)
	}
}

func drawCenteredText(p *ui.Painter, text string, x, y, maxW, fontSize float32, weight s.Weight, col s.Color) {
	if text == "" || maxW <= 0 {
		return
	}
	layout := p.ShapeText(text, s.Of(s.FontSize(fontSize), s.FontWeight(weight)), maxW)
	if layout == nil {
		return
	}
	tx := x + (maxW-layout.Width)/2
	if tx < x {
		tx = x
	}
	p.Text(layout, tx, y, col)
}

func drawTopologyNodeIcon(p *ui.Painter, kind string, cx, cy float32, col s.Color) {
	switch kind {
	case "relay", "cloudflare":
		// Server rack / relay node: two stacked horizontal units with status dots.
		top := ui.Rect{X: cx - 12, Y: cy - 9, W: 24, H: 8}
		bot := ui.Rect{X: cx - 12, Y: cy + 1, W: 24, H: 8}
		p.Border(top, col, 1.3, 2)
		p.Border(bot, col, 1.3, 2)
		p.Fill(ui.Rect{X: cx - 8, Y: cy - 6, W: 2.5, H: 2.5}, col, 1.25)
		p.Fill(ui.Rect{X: cx - 8, Y: cy + 4, W: 2.5, H: 2.5}, col, 1.25)
	case "nas":
		// NAS enclosure: vertical chassis with two drive slots and LED dot.
		body := ui.Rect{X: cx - 10, Y: cy - 11, W: 20, H: 22}
		p.Border(body, col, 1.4, 3)
		p.Line(cx-6, cy-4, cx+6, cy-4, 1.2, col)
		p.Line(cx-6, cy+1, cx+6, cy+1, 1.2, col)
		p.Fill(ui.Rect{X: cx + 3, Y: cy + 5, W: 3, H: 3}, col, 1.5)
	default:
		// Device / laptop: screen rectangle + keyboard base line.
		screen := ui.Rect{X: cx - 11, Y: cy - 9, W: 22, H: 14}
		p.Border(screen, col, 1.4, 2)
		p.Line(cx-14, cy+8, cx+14, cy+8, 1.6, col)
	}
}
