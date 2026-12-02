package main

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"
)

// Keep Select's keyboard/value/accessibility behavior, but bound the options
// to the visible canvas rather than making an unbounded PopUpMenu.
type settingsSelect struct {
	widget.Select
	popup   *widget.PopUp
	onPopup func(*widget.PopUp)
}

func newSettingsSelect(options []string, changed func(string)) *settingsSelect {
	s := &settingsSelect{}
	s.Options = options
	s.OnChanged = changed
	s.PlaceHolder = tr("待选择")
	s.ExtendBaseWidget(s)
	return s
}
func (s *settingsSelect) Tapped(*fyne.PointEvent) { s.showChoices() }
func (s *settingsSelect) TypedKey(event *fyne.KeyEvent) {
	if s.Disabled() {
		return
	}
	switch event.Name {
	case fyne.KeySpace, fyne.KeyReturn, fyne.KeyUp, fyne.KeyDown:
		s.showChoices()
	default:
		s.Select.TypedKey(event)
	}
}
func (s *settingsSelect) Hide() {
	if s.popup != nil {
		s.popup.Hide()
		s.popup = nil
	}
	s.Select.Hide()
}
func (s *settingsSelect) showChoices() {
	if s.Disabled() || len(s.Options) == 0 {
		return
	}
	c := fyne.CurrentApp().Driver().CanvasForObject(s)
	if c == nil {
		return
	}
	if s.popup != nil {
		s.popup.Hide()
	}
	rows := container.NewVBox()
	var selected fyne.CanvasObject
	for _, option := range s.Options {
		value := option
		// Do not implement mobile.Touchable here: the mobile driver must
		// find the enclosing Scroll when a finger starts dragging on a row.
		b := widget.NewButton(value, func() {
			s.SetSelected(value)
			if s.popup != nil {
				s.popup.Hide()
				s.popup = nil
			}
		})
		b.Importance = widget.LowImportance
		if value == s.Selected {
			b.Importance = widget.HighImportance
			selected = b
		}
		rows.Add(b)
	}
	content := container.NewThemeOverride(rows, textSizeTheme{s.Theme(), 14})
	popup, scroll := showAnchoredSettingsPopup(c, s, content)
	s.popup = popup
	if selected != nil {
		scroll.ScrollToOffset(fyne.NewPos(0, max(float32(0), selected.Position().Y-scroll.Size().Height/2)))
	}
	if s.onPopup != nil {
		s.onPopup(popup)
	}
}

// Prefer below the anchor, flip above at the bottom, and keep the entire
// popup (including its vertical scrollbar) within the current canvas.
func showAnchoredSettingsPopup(c fyne.Canvas, anchor, content fyne.CanvasObject) (*widget.PopUp, *container.Scroll) {
	bounds := c.Size()
	point := fyne.CurrentApp().Driver().AbsolutePositionForObject(anchor)
	width := min(max(anchor.Size().Width, content.MinSize().Width+20), max(float32(32), bounds.Width-24))
	natural := min(content.MinSize().Height+16, min(float32(360), bounds.Height*.55))
	below := max(float32(0), bounds.Height-12-point.Y-anchor.Size().Height-6)
	above := max(float32(0), point.Y-18)
	space := below
	up := natural > below && above > below
	if up {
		space = above
	}
	height := min(natural, space)
	if height < 44 {
		height = min(natural, max(float32(32), bounds.Height-24))
	}
	// A normal Scroll, rather than the page's quiet scroller, retains Fyne's
	// visible scrollbar thumb and supports drag, touch and wheel navigation.
	scroll := container.NewVScroll(content)
	popup := widget.NewPopUp(scroll, c)
	popup.Resize(fyne.NewSize(width, height))
	x := max(float32(12), min(point.X, bounds.Width-popup.Size().Width-12))
	y := point.Y + anchor.Size().Height + 6
	if up {
		y = point.Y - popup.Size().Height - 6
	}
	y = max(float32(12), min(y, bounds.Height-popup.Size().Height-12))
	popup.ShowAtPosition(fyne.NewPos(x, y))
	return popup, scroll
}
