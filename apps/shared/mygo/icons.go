package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Monochrome 16×16 vector icons matching the legacy macOS SF Symbols and
// Windows Segoe MDL2 Assets icon set. ui.Icon automatically tints stroke/fill
// using the element's resolved text color across Light, Dark, Accent, and
// Disabled states.
var (
	iconBolt = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="currentColor">` +
			`<path d="M9.2 1.2L3.1 8.9h4.1l-.9 5.9 6.6-7.8H8.7l.5-5.8z"/></svg>`,
	))
	iconStop = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="currentColor">` +
			`<rect x="3" y="3" width="10" height="10" rx="2"/></svg>`,
	))
	iconPersonKey = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round">` +
			`<circle cx="6.2" cy="4.8" r="2.4"/>` +
			`<path d="M2 13.4c.5-2.3 2.1-3.6 4.2-3.6 1.2 0 2.3.4 3.1 1.2"/>` +
			`<circle cx="11.8" cy="10.2" r="1.7"/>` +
			`<path d="M11.8 11.9v2.8M11.8 13.5h1.5"/></svg>`,
	))
	iconRefresh = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round">` +
			`<path d="M13.2 8a5.2 5.2 0 1 1-1.4-3.6"/>` +
			`<path d="M13.4 2.4v2.9h-2.9"/></svg>`,
	))
	iconGear = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round">` +
			`<circle cx="8" cy="8" r="2.2"/>` +
			`<path d="M8 1.8v1.4M8 12.8v1.4M1.8 8h1.4M12.8 8h1.4M3.6 3.6l1 1M11.4 11.4l1 1M12.4 3.6l-1 1M4.6 11.4l-1 1"/>` +
			`<circle cx="8" cy="8" r="4.8"/></svg>`,
	))
	iconNetwork = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round">` +
			`<circle cx="8" cy="8" r="6"/>` +
			`<ellipse cx="8" cy="8" rx="2.7" ry="6"/>` +
			`<path d="M2.3 6h11.4M2.3 10h11.4"/></svg>`,
	))
	iconSwap = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round">` +
			`<path d="M2.5 5.3h10.8M10.7 2.8l2.6 2.5-2.6 2.5"/>` +
			`<path d="M13.5 10.7H2.7M5.3 8.2l-2.6 2.5 2.6 2.5"/></svg>`,
	))
	iconGlobe = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round">` +
			`<circle cx="8" cy="8" r="6"/>` +
			`<path d="M2.2 8h11.6"/>` +
			`<path d="M8 2c1.8 1.7 2.7 3.7 2.7 6S9.8 12.3 8 14C6.2 12.3 5.3 10.3 5.3 8S6.2 3.7 8 2z"/></svg>`,
	))
	iconCopy = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round">` +
			`<rect x="5.5" y="5.5" width="8" height="8" rx="1.6"/>` +
			`<path d="M10.5 3.6V3.2A1.7 1.7 0 0 0 8.8 1.5H4.2A1.7 1.7 0 0 0 2.5 3.2v4.6a1.7 1.7 0 0 0 1.7 1.7h.4"/></svg>`,
	))
	iconFolder = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round">` +
			`<path d="M2 4.2A1.5 1.5 0 0 1 3.5 2.7h2.7l1.5 1.6h4.8A1.5 1.5 0 0 1 14 5.8v6.2a1.5 1.5 0 0 1-1.5 1.5h-9A1.5 1.5 0 0 1 2 12V4.2z"/></svg>`,
	))
	iconExternalLink = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round">` +
			`<path d="M9.5 2.5h4v4"/>` +
			`<path d="M13.5 2.5L7.5 8.5"/>` +
			`<path d="M12.5 9.2v2.8a1.5 1.5 0 0 1-1.5 1.5H4A1.5 1.5 0 0 1 2.5 12V5A1.5 1.5 0 0 1 4 3.5h2.8"/></svg>`,
	))
	iconPower = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round">` +
			`<path d="M8 2.2v5.2"/>` +
			`<path d="M4.6 4.1a5.2 5.2 0 1 0 6.8 0"/></svg>`,
	))
	iconArrowRight = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round">` +
			`<path d="M3 8h10M9.2 4.2L13 8l-3.8 3.8"/></svg>`,
	))
	iconArrowLeft = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round">` +
			`<path d="M13 8H3M6.8 4.2L3 8l3.8 3.8"/></svg>`,
	))
	iconHelp = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round">` +
			`<circle cx="8" cy="8" r="6"/>` +
			`<path d="M6.2 6.2a1.9 1.9 0 0 1 3.6.7c0 1.2-1.8 1.5-1.8 2.6"/>` +
			`<circle cx="8" cy="11.6" r="0.6" fill="currentColor" stroke="none"/></svg>`,
	))
	iconGrip = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="currentColor">` +
			`<circle cx="5.5" cy="4" r="1.2"/><circle cx="10.5" cy="4" r="1.2"/>` +
			`<circle cx="5.5" cy="8" r="1.2"/><circle cx="10.5" cy="8" r="1.2"/>` +
			`<circle cx="5.5" cy="12" r="1.2"/><circle cx="10.5" cy="12" r="1.2"/></svg>`,
	))
	iconChevronDown = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round">` +
			`<path d="M4.2 6.2L8 10l3.8-3.8"/></svg>`,
	))
	iconChevronRight = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round">` +
			`<path d="M6.2 4.2L10 8l-3.8 3.8"/></svg>`,
	))
	iconArrowUp = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round">` +
			`<path d="M8 13V3M4.2 6.8L8 3l3.8 3.8"/></svg>`,
	))
	iconArrowDown = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round">` +
			`<path d="M8 3v10M4.2 9.2L8 13l3.8-3.8"/></svg>`,
	))
	iconClose = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round">` +
			`<path d="M4.2 4.2l7.6 7.6M11.8 4.2l-7.6 7.6"/></svg>`,
	))
)

// uiIconButton renders an icon-only button with an accessible label, hover
// tooltip, and pointing-hand cursor.
func uiIconButton(icon *ui.SVG, label, tooltip func() string, btnStyle s.Attr, iconSize float32, disabled func() bool, onClick func()) ui.Element {
	el := ui.Button("").
		Label(label).
		Style(btnStyle, styleClickable).
		OnClick(onClick)
	if tooltip != nil {
		el.Tooltip(tooltip)
	}
	if disabled != nil {
		el.Disabled(disabled)
	}
	el.Children(func() {
		ui.Icon(icon).Style(s.FontSize(iconSize))
	})
	return el
}

// uiLabeledIconButton renders a button with a leading monochrome SVG icon and
// single-line label text. icon may be *ui.SVG or func() *ui.SVG.
func uiLabeledIconButton(icon any, label func() string, tooltip func() string, primary bool, disabled func() bool, onClick func(), styles ...s.Attr) ui.Element {
	var el ui.Element
	if primary {
		el = ui.PrimaryButton("")
	} else {
		el = ui.Button("")
	}
	el.Label(label)
	allStyles := make([]s.Attr, 0, len(styles)+1)
	allStyles = append(allStyles, styles...)
	allStyles = append(allStyles, styleClickable)
	el.Style(allStyles...)
	if tooltip != nil {
		el.Tooltip(tooltip)
	}
	if disabled != nil {
		el.Disabled(disabled)
	}
	el.OnClick(onClick)
	el.Children(func() {
		switch v := icon.(type) {
		case *ui.SVG:
			ui.Icon(v).Style(s.FontSize(13))
		case func() *ui.SVG:
			ui.Icon(v).Style(s.FontSize(13))
		}
		ui.Text(label).Style(s.NoWrap(true), s.MaxLines(1))
	})
	return el
}

// uiHelpIconButton renders a subtle "?" icon button whose hover tooltip shows
// the section's explanation (matching legacy HoverHelpButton).
func uiHelpIconButton(label, tooltip func() string) ui.Element {
	return ui.Button("").
		Label(label).
		Tooltip(tooltip).
		Style(styleHelpIconBtn, styleClickable).
		Children(func() {
			ui.Icon(iconHelp).Style(s.FontSize(13))
		})
}
