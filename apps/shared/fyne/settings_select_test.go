package main

import (
	"fmt"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/mobile"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

func TestSettingsSelectLongListFitsBottomAndScrollsToSelection(t *testing.T) {
	app := test.NewApp()
	defer app.Quit()
	app.Settings().SetTheme(clientTheme{theme.DefaultTheme()})
	window := app.NewWindow("options")
	defer window.Close()
	window.Resize(fyne.NewSize(320, 480))
	options := []string{}
	for i := 0; i < 40; i++ {
		options = append(options, fmt.Sprintf("104.%d.0.0/16", i))
	}
	changed := ""
	selectBox := newSettingsSelect(options, func(value string) { changed = value })
	window.SetContent(container.NewWithoutLayout(selectBox))
	selectBox.Move(fyne.NewPos(20, 420))
	selectBox.Resize(fyne.NewSize(280, 44))
	selectBox.SetSelectedIndex(39)
	changed = ""
	test.Tap(selectBox)
	popup := selectBox.popup
	if popup == nil {
		t.Fatal("missing options")
	}
	assertSettingsPopupBounds(t, window.Canvas(), popup)
	if popup.Position().Y >= 420 {
		t.Fatal("bottom selector must open above")
	}
	scroll := popup.Content.(*container.Scroll)
	if scroll.Direction != container.ScrollVerticalOnly || scroll.Offset.Y <= 0 || scroll.Content.Size().Height <= scroll.Size().Height {
		t.Fatal("long list must scroll to the existing selection", scroll.Offset, scroll.Size())
	}
	captureEntryUI(t, window, "subnet-list")
	rows := scroll.Content.(*container.ThemeOverride).Content.(*fyne.Container)
	for _, row := range rows.Objects {
		if _, capturesTouch := row.(mobile.Touchable); capturesTouch {
			t.Fatal("option row must leave drag gestures to its scroll container")
		}
	}
	test.Tap(rows.Objects[0].(*widget.Button))
	if changed != options[0] || selectBox.Selected != options[0] || popup.Visible() {
		t.Fatal("selection must update value and close popup")
	}
}
func TestAnchoredLinkChoicesRemainInsideShortCanvas(t *testing.T) {
	app := test.NewApp()
	defer app.Quit()
	app.Settings().SetTheme(clientTheme{theme.DefaultTheme()})
	window := app.NewWindow("links")
	defer window.Close()
	window.Resize(fyne.NewSize(320, 240))
	anchor := newTouchButton("links", nil)
	window.SetContent(container.NewWithoutLayout(anchor))
	anchor.Move(fyne.NewPos(20, 190))
	anchor.Resize(fyne.NewSize(240, 44))
	boxes := container.NewVBox()
	for _, link := range []string{"IPv6", "FN Connect", "Cloudflare WSS/WG", "Cloudflare HTTP"} {
		boxes.Add(widget.NewCheck(link, nil))
	}
	popup, scroll := showAnchoredSettingsPopup(window.Canvas(), anchor, boxes)
	defer popup.Hide()
	assertSettingsPopupBounds(t, window.Canvas(), popup)
	if popup.Position().Y >= 190 || scroll.Size().Height >= boxes.MinSize().Height {
		t.Fatal("bottom menu must flip above and scroll on a short canvas")
	}
	captureEntryUI(t, window, "bottom-link-picker")
}
func assertSettingsPopupBounds(t *testing.T, c fyne.Canvas, popup *widget.PopUp) {
	t.Helper()
	point, size, bounds := popup.Position(), popup.Size(), c.Size()
	if point.X < 0 || point.Y < 0 || point.X+size.Width > bounds.Width || point.Y+size.Height > bounds.Height {
		t.Fatalf("popup outside viewport: %v %v within %v", point, size, bounds)
	}
}
