package main

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"math"
	"time"
)

// Gesture arbitration belongs to the shared Fyne UI, not the Android adapter.
// Lock a direction after a small threshold so vertical menu scrolling remains usable.
func (d *navigationDrawer) drag(e *fyne.DragEvent) {
	if !d.dragging {
		d.dragging = true
		d.dragX = 0
		d.dragY = 0
		d.dragDirection = 0
		d.dragStartProgress = d.layout.progress
		d.dragLastTime = time.Now()
		d.dragVelocity = 0
	}
	direction := float32(1)
	if d.layout.right {
		direction = -1
	}
	now := time.Now()
	if elapsed := now.Sub(d.dragLastTime).Seconds(); elapsed >= 0.002 {
		speed := direction * e.Dragged.DX / float32(elapsed)
		d.dragVelocity = 0.3*d.dragVelocity + 0.7*speed
	}
	d.dragLastTime = now
	d.dragX += direction * e.Dragged.DX
	d.dragY += e.Dragged.DY
	if d.dragDirection == 0 {
		if max(math.Abs(float64(d.dragX)), math.Abs(float64(d.dragY))) < 8 {
			return
		}
		if math.Abs(float64(d.dragX)) > math.Abs(float64(d.dragY))*1.3 {
			d.dragDirection = 1
		} else {
			d.dragDirection = 2
			return
		}
		if d.animation != nil {
			d.animation.Stop()
		}
		d.generation++
		d.attach()
		d.position(d.layout.progress + d.dragX/drawerWidth(d.canvas.Size().Width))
		return
	}
	if d.dragDirection == 1 {
		d.position(d.layout.progress + direction*e.Dragged.DX/drawerWidth(d.canvas.Size().Width))
	}
}
func (d *navigationDrawer) endDrag() {
	if !d.dragging {
		return
	}
	horizontal := d.dragDirection == 1
	d.dragging = false
	if !horizontal {
		return
	}
	if drawerSettleOpen(d.dragStartProgress, d.layout.progress, drawerWidth(d.canvas.Size().Width), d.dragVelocity, time.Since(d.dragLastTime)) {
		d.animate(1, nil)
	} else {
		d.Hide()
	}
}
func (s *drawerScrim) Dragged(e *fyne.DragEvent) { s.drawer.drag(e) }
func (s *drawerScrim) DragEnd()                  { s.drawer.endDrag() }

type drawerScroll struct {
	container.Scroll
	drawer *navigationDrawer
}

func newDrawerScroll(content fyne.CanvasObject, d *navigationDrawer) fyne.CanvasObject {
	s := &drawerScroll{drawer: d}
	d.scroll = s
	s.Content = content
	s.Direction = container.ScrollVerticalOnly
	s.ExtendBaseWidget(s)
	return quietScrollView(&s.Scroll, s)
}
func (s *drawerScroll) Dragged(e *fyne.DragEvent) {
	s.drawer.drag(e)
	if s.drawer.dragDirection == 2 {
		if sc, ok := any(&s.Scroll).(fyne.Draggable); ok {
			sc.Dragged(e)
		}
	}
}
func (s *drawerScroll) DragEnd() {
	s.drawer.endDrag()
	if sc, ok := any(&s.Scroll).(fyne.Draggable); ok {
		sc.DragEnd()
	}
}

type drawerButton struct {
	touchButton
	view *clientView
}

func (b *drawerButton) Dragged(e *fyne.DragEvent) {
	b.TouchCancel(nil)
	if b.view.drawer == nil {
		return
	}
	if s := b.view.drawer.scroll; s != nil {
		s.Dragged(e)
	}
}
func (b *drawerButton) DragEnd() {
	if b.view.drawer != nil {
		b.view.drawer.endDrag()
	}
}

// Track the finger 1:1 while dragging. On release, a short intentional swipe
// or a recent flick is enough; do not require dragging through half the panel.
func drawerSettleOpen(start, progress, width, velocity float32, age time.Duration) bool {
	if age <= 100*time.Millisecond && float32(math.Abs(float64(velocity))) >= 450 {
		return velocity > 0
	}
	distance := (progress - start) * width
	if distance >= 48 {
		return true
	}
	if distance <= -48 {
		return false
	}
	return progress >= 0.5
}

// The driver may coast vertical menu content, never the drawer itself.
func (s *drawerScroll) ScrollContainer() *container.Scroll { return &s.Scroll }

func (b *drawerButton) ScrollContainer() *container.Scroll {
	if b.view.drawer != nil && b.view.drawer.dragDirection == 2 && b.view.drawer.scroll != nil {
		return &b.view.drawer.scroll.Scroll
	}
	return nil
}
