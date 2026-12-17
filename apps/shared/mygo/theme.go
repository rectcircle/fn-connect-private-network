package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

// 4px base spacing grid (docs/mygo-phase1-ui-design.md §5.3).
const (
	spaceXS  = 4
	spaceSM  = 8
	spaceMD  = 12
	spaceLG  = 16
	spaceXL  = 20
	spaceXXL = 24
)

// Corner radius ladder (§5.3).
const (
	radiusInput  = 6
	radiusButton = 7
	radiusBanner = 8
	radiusCard   = 10
	radiusPill   = 999
)

type semanticTone uint8

const (
	toneMuted semanticTone = iota
	toneSuccess
	toneWarning
	toneDanger
	toneAccent
)

// Three-channel status representation: color + glyph + text (§4 accessibility).
func statusSemanticTone(st model.ClientStatus, reachable bool) semanticTone {
	if !reachable {
		return toneDanger
	}
	if st.LocalNetworkWaiting {
		return toneWarning
	}
	switch st.State {
	case model.ClientLocal, model.ClientDirect, model.ClientRelay:
		return toneSuccess
	case model.ClientProbing, model.ClientAuthorizing, model.ClientReconnecting:
		return toneWarning
	case model.ClientError, model.ClientAuthRequired, model.ClientServerUnavailable:
		return toneDanger
	default:
		return toneMuted
	}
}

func toneColor(t semanticTone) s.Color {
	switch t {
	case toneSuccess:
		return s.Palette.Success
	case toneWarning:
		return s.Palette.Warning
	case toneDanger:
		return s.Palette.Danger
	case toneAccent:
		return s.Palette.Accent
	default:
		return s.Palette.TextMuted
	}
}

func toneGlyph(t semanticTone) string {
	switch t {
	case toneSuccess:
		return "●"
	case toneWarning:
		return "◐"
	case toneDanger:
		return "▲"
	case toneAccent:
		return "◆"
	default:
		return "○"
	}
}

// 6-step typography scale (§5.2) & layout rules (§3).
var (
	styleWindowShell = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Background(s.Palette.Background),
	)
	styleHeaderBar = s.Of(
		s.Width(s.Fill),
		s.Padding(spaceMD, spaceXL),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Background(s.Palette.Surface),
		s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(s.Palette.Border),
	)
	styleMainScroll = s.Of(
		s.Width(s.Fill),
		s.Grow(1),
		s.Padding(spaceLG, spaceXL),
		s.Gap(spaceMD),
	)
	styleFooterBar = s.Of(
		s.Width(s.Fill),
		s.Padding(spaceSM, spaceXL),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(spaceSM),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1, 0, 0, 0),
		s.BorderColor(s.Palette.Border),
	)
	styleCard = s.Of(
		s.Width(s.Fill),
		s.Padding(spaceLG),
		s.Gap(10),
		s.Radius(radiusCard),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
	)
	styleSidebar = s.Of(
		s.Width(196),
		s.Height(s.Fill),
		s.Padding(spaceLG, spaceMD),
		s.Gap(spaceXS),
		s.Background(s.Palette.Surface),
		s.BorderWidth(0, 1, 0, 0),
		s.BorderColor(s.Palette.Border),
	)
	styleSettingsContent = s.Of(
		s.Width(s.Fill),
		s.Padding(spaceXL, spaceXXL),
		s.Gap(spaceMD),
	)

	// Typography scale.
	styleDisplay   = s.Of(s.FontSize(20), s.FontWeight(s.Bold), s.TextColor(s.Palette.Text))
	stylePageTitle = s.Of(s.FontSize(16), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))
	styleSection   = s.Of(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))
	styleBody      = s.Of(s.FontSize(13), s.TextColor(s.Palette.Text))
	styleCaption   = s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	styleMono      = s.Of(s.FontSize(11), s.TextColor(s.Palette.Text))
	styleMonoMuted = s.Of(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	styleDangerTxt = s.Of(s.FontSize(12), s.TextColor(s.Palette.Danger))

	// Rows & form controls.
	styleKVRow    = s.Of(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(spaceSM))
	styleFieldCol = s.Of(s.Width(s.Fill), s.Gap(spaceXS))
	styleInput    = s.Of(s.Width(s.Fill), s.Radius(radiusInput))
	styleMonoBox  = s.Of(
		s.Width(s.Fill),
		s.Padding(spaceSM),
		s.Radius(radiusInput),
		s.Background(s.Palette.Background),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
	)

	// Buttons (i18n overflow-safe min widths, §7).
	stylePrimaryBtn   = s.Of(s.MinWidth(112), s.Radius(radiusButton), s.FontSize(13), s.FontWeight(s.Medium))
	styleSecondaryBtn = s.Of(s.MinWidth(72), s.Radius(radiusButton), s.FontSize(13))
	styleCompactBtn   = s.Of(s.Radius(radiusButton), s.FontSize(12))
)

func styleBannerFor(t semanticTone) s.Attr {
	return s.Of(
		s.Width(s.Fill),
		s.Padding(10, spaceMD),
		s.Radius(radiusBanner),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1),
		s.BorderColor(toneColor(t)),
	)
}
