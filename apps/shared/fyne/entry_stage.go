package main

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// Separate vector marks from the text. Unicode circle/check marks can select
// fallback fonts with different ascent metrics on Android, shifting a whole label.
type entryStageLayout struct{}

func (entryStageLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	return fyne.NewSize(18+objects[1].MinSize().Width, max(float32(28), objects[1].MinSize().Height))
}
func (entryStageLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	objects[0].Move(fyne.NewPos(0, (size.Height-12)/2))
	objects[0].Resize(fyne.NewSize(12, 12))
	objects[1].Move(fyne.NewPos(18, 0))
	objects[1].Resize(fyne.NewSize(max(float32(0), size.Width-18), size.Height))
}
func newEntryStage(label *widget.Label) (fyne.CanvasObject, *widget.Icon) {
	icon := widget.NewIcon(theme.NewDisabledResource(theme.RadioButtonIcon()))
	return container.New(entryStageLayout{}, icon, container.NewThemeOverride(label, textSizeTheme{theme.Current(), 12})), icon
}
