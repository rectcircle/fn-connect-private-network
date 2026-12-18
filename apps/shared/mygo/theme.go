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

	// Option A · Native Craft tokens (docs/ui-style-proposals/option-a-native.html).
	colorNativeBG         = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#1E1E20"))
	colorNativeSubBG      = s.LightDark(s.Hex("#F6F7F9"), s.Hex("#262629"))
	colorNativeBtnBG      = s.LightDark(s.Hex("#F1F3F6"), s.Hex("#2E2E32"))
	colorNativeBtnBorder  = s.LightDark(s.RGBA(0, 0, 0, 0.08), s.RGBA(255, 255, 255, 0.10))
	colorNativeText       = s.LightDark(s.Hex("#1D1D1F"), s.Hex("#F5F5F7"))
	colorNativeMuted      = s.LightDark(s.Hex("#6E6E73"), s.Hex("#98989D"))
	colorNativeSubtle     = s.LightDark(s.Hex("#86868B"), s.Hex("#7C7C82"))
	colorNativeDivider    = s.LightDark(s.RGBA(0, 0, 0, 0.08), s.RGBA(255, 255, 255, 0.09))
	colorNativeSuccess    = s.LightDark(s.Hex("#24B43D"), s.Hex("#30D158"))
	colorNativeSuccessBg  = s.LightDark(s.RGBA(36, 180, 61, 0.16), s.RGBA(48, 209, 88, 0.22))
	colorNativeWarning    = s.LightDark(s.Hex("#D97706"), s.Hex("#FF9F0A"))
	colorNativeWarningBg  = s.LightDark(s.RGBA(217, 119, 6, 0.16), s.RGBA(255, 159, 10, 0.22))
	colorNativeDanger     = s.LightDark(s.Hex("#DC2626"), s.Hex("#FF453A"))
	colorNativeDangerBg   = s.LightDark(s.RGBA(220, 38, 38, 0.14), s.RGBA(255, 69, 58, 0.20))
	colorNativeAccent     = s.LightDark(s.Hex("#007AFF"), s.Hex("#0A84FF"))
	colorNativeAccentSoft = s.LightDark(s.RGBA(0, 122, 255, 0.12), s.RGBA(10, 132, 255, 0.18))
	colorNativeAccentRing = s.LightDark(s.RGBA(0, 122, 255, 0.45), s.RGBA(10, 132, 255, 0.55))
	colorNativeMutedBg    = s.LightDark(s.RGBA(110, 110, 115, 0.14), s.RGBA(152, 152, 157, 0.18))
	colorNativeMonoBG     = s.LightDark(s.Hex("#F7F8FA"), s.Hex("#161618"))
	colorNativeMonoBorder = s.LightDark(s.Hex("#E2E5EB"), s.RGBA(255, 255, 255, 0.10))
	colorNativeMonoText   = s.LightDark(s.Hex("#1F2329"), s.Hex("#D1D5DB"))

	// Option A · Main Window layout & typography styles (zero redundant card nesting).
	styleNativeShell = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Background(colorNativeBG),
	)
	styleNativeBody = s.Of(
		s.Width(s.Fill),
		s.Grow(1),
		s.Padding(20, 24, 14, 24),
		s.Gap(14),
	)
	styleNativeBrandName = s.Of(
		s.FontSize(21),
		s.FontWeight(s.Bold),
		s.TextColor(colorNativeText),
	)
	styleNativeBrandVer = s.Of(
		s.FontSize(13),
		s.TextColor(colorNativeSubtle),
	)
	styleNativeIdentity = s.Of(
		s.FontSize(15),
		s.FontWeight(s.Semibold),
		s.TextColor(colorNativeText),
	)
	styleNativeStatusTitle = s.Of(
		s.FontSize(24),
		s.FontWeight(s.Bold),
	)
	styleNativeKVRow = s.Of(
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Gap(spaceSM),
	)
	styleNativeKVKey = s.Of(
		s.Width(104),
		s.FontSize(12),
		s.TextColor(colorNativeMuted),
	)
	styleNativeKVVal = s.Of(
		s.FontSize(13),
		s.TextColor(colorNativeText),
	)
	styleNativeKVValMono = s.Of(
		s.FontSize(12),
		s.TextColor(colorNativeText),
	)
	styleNativeActionBtn = s.Of(
		s.Height(30),
		s.Padding(0, 12),
		s.Radius(radiusButton),
		s.FontSize(12),
		s.FontWeight(s.Medium),
		s.Background(colorNativeBtnBG),
		s.TextColor(colorNativeText),
		s.BorderWidth(1),
		s.BorderColor(colorNativeBtnBorder),
	)
	styleNativeAccentOutlineBtn = s.Of(
		s.Height(30),
		s.Padding(0, 12),
		s.Radius(radiusButton),
		s.FontSize(12),
		s.FontWeight(s.Semibold),
		s.Background(colorNativeAccentSoft),
		s.TextColor(colorNativeAccent),
		s.BorderWidth(1),
		s.BorderColor(colorNativeAccentRing),
	)
	styleNativeInlineBtn = s.Of(
		s.Height(22),
		s.Padding(0, 8),
		s.Radius(5),
		s.FontSize(11),
		s.Background(colorNativeBtnBG),
		s.TextColor(colorNativeMuted),
		s.BorderWidth(1),
		s.BorderColor(colorNativeBtnBorder),
	)
	styleNativeDiagLabel = s.Of(
		s.FontSize(12),
		s.FontWeight(s.Medium),
		s.TextColor(colorNativeMuted),
	)
	styleNativeDiagBox = s.Of(
		s.Width(s.Fill),
		s.Padding(10, 12),
		s.Radius(radiusButton),
		s.Background(colorNativeMonoBG),
		s.BorderWidth(1),
		s.BorderColor(colorNativeMonoBorder),
	)
	styleNativeDiagText = s.Of(
		s.FontSize(11),
		s.TextColor(colorNativeMonoText),
	)
	styleNativeFooter = s.Of(
		s.Width(s.Fill),
		s.Padding(12, 24, 14, 24),
		s.Wrap(true),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.GapX(spaceSM),
		s.GapY(6),
		s.Background(colorNativeBG),
		s.BorderWidth(1, 0, 0, 0),
		s.BorderColor(colorNativeDivider),
	)
	styleNativeFooterBtn = s.Of(
		s.Height(28),
		s.Padding(0, 9),
		s.Radius(radiusButton),
		s.FontSize(12),
		s.FontWeight(s.Medium),
		s.Background(colorNativeBtnBG),
		s.TextColor(colorNativeText),
		s.BorderWidth(1),
		s.BorderColor(colorNativeBtnBorder),
	)
)

func nativeToneColor(t semanticTone) s.Color {
	switch t {
	case toneSuccess:
		return colorNativeSuccess
	case toneWarning:
		return colorNativeWarning
	case toneDanger:
		return colorNativeDanger
	case toneAccent:
		return colorNativeAccent
	default:
		return colorNativeMuted
	}
}

func nativeToneSoftBg(t semanticTone) s.Color {
	switch t {
	case toneSuccess:
		return colorNativeSuccessBg
	case toneWarning:
		return colorNativeWarningBg
	case toneDanger:
		return colorNativeDangerBg
	case toneAccent:
		return colorNativeAccentSoft
	default:
		return colorNativeMutedBg
	}
}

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
