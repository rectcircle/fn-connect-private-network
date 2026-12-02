package main

import (
	"math"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"
	"image/color"
)

// This is only a home-screen menu gesture, never a back gesture. Settings and
// login hide the strip entirely so their vertical scrolls cannot be intercepted.
type homeMenuEdge struct {
	widget.BaseWidget
	view      *clientView
	dx, dy    float32
	direction int
}

func (e *homeMenuEdge) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(canvas.NewRectangle(color.Transparent))
}
func (e *homeMenuEdge) Dragged(event *fyne.DragEvent) {
	if !e.view.homeMenuGestureAvailable() {
		return
	}
	e.dx += event.Dragged.DX
	e.dy += event.Dragged.DY
	if e.direction == 0 {
		if max(math.Abs(float64(e.dx)), math.Abs(float64(e.dy))) < 8 {
			return
		}
		if e.dx > 0 && e.dx > float32(math.Abs(float64(e.dy)))*1.3 {
			e.direction = 1
			e.view.prepareMenu()
		} else {
			e.direction = 2
		}
		accumulated := *event
		accumulated.Dragged = fyne.Delta{DX: e.dx, DY: e.dy}
		e.forward(&accumulated)
		return
	}
	e.forward(event)
}
func (e *homeMenuEdge) forward(event *fyne.DragEvent) {
	if e.direction == 1 {
		if e.view.drawer != nil {
			e.view.drawer.drag(event)
		}
	} else if e.view.mainScroll != nil {
		e.view.mainScroll.Dragged(event)
	}
}
func (e *homeMenuEdge) DragEnd() {
	if e.direction == 1 && e.view.drawer != nil {
		e.view.drawer.endDrag()
	}
	e.direction = 0
	e.dx = 0
	e.dy = 0
}
func (e *homeMenuEdge) ScrollContainer() *container.Scroll {
	if e.direction == 2 {
		return e.view.mainScroll
	}
	return nil
}
func (v *clientView) homeMenuGestureAvailable() bool {
	return v.statusReceived && !v.editing && (v.settings == nil || !v.settings.panel.Visible())
}

type homeMenuLayout struct{}

func (homeMenuLayout) MinSize([]fyne.CanvasObject) fyne.Size { return fyne.Size{} }
func (homeMenuLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	objects[0].Resize(size)
	objects[1].Move(fyne.NewPos(32, 0))
	objects[1].Resize(fyne.NewSize(min(float32(80), max(float32(0), size.Width-32)), size.Height))
}
