package theme

import "github.com/egoist/mygo/ui"

// Semantic carries the AA-verified semantic colours (C-02, 2027-01-02).
//
// Single source for status/link tokens: pages read these fields (或经 app 包
// 的 cosSemantic) instead of scattering hex literals. Every foreground/background
// pair below is checked by TestCosSemanticContrastAA (>= 4.5:1, light/dark/soft-dark).
type Semantic struct {
	// Status text on the page/card background.
	Danger, DangerBg   ui.Color
	Success, SuccessBg ui.Color
	Warning, WarningBg ui.Color
	Info, InfoBg       ui.Color
	// Orange is the single "needs you / pending / unread" colour.
	OrangeInk, OrangeBg ui.Color
	// Neutral is for unknown/disabled/placeholder states.
	NeutralInk, NeutralBg ui.Color

	// Pill tones: readable text plus its tinted fill (cosOrcaTone).
	PillRed, PillRedBg         ui.Color
	PillAmber, PillAmberBg     ui.Color
	PillGreen, PillGreenBg     ui.Color
	PillBlue, PillBlueBg       ui.Color
	PillNeutral, PillNeutralBg ui.Color

	// Link is the brand primary used AS TEXT/ICON (dark #5aa2ff; light #2461b8).
	// PrimaryBg/OnPrimary are the solid button pair (white text on Primary).
	Link      ui.Color
	PrimaryBg ui.Color
	OnPrimary ui.Color
}

// Semantic returns the palette's AA semantic colours. Dark and SoftDark share
// the dark set (bright ink on graphite); Light is the light set.
func (p *Palette) Semantic() Semantic {
	dark := p != nil && p.Dark
	var primary, onPrimary ui.Color
	var primaryFg ui.Color
	var destructive ui.Color
	if p != nil {
		primary, onPrimary = p.Primary, p.PrimaryForeground
		primaryFg = p.MutedForeground
		destructive = p.Destructive
	} else {
		p = Light()
		primary, onPrimary = p.Primary, p.PrimaryForeground
		primaryFg = p.MutedForeground
		destructive = p.Destructive
	}
	if dark {
		return Semantic{
			Danger: destructive, DangerBg: ui.Hex("#4a2420"),
			Success: ui.Hex("#9ec7a8"), SuccessBg: ui.Hex("#1f3b2b"),
			Warning: ui.Hex("#f4cf7a"), WarningBg: ui.Hex("#443819"),
			Info: ui.Hex("#a8c3f7"), InfoBg: ui.Hex("#24344f"),
			OrangeInk: ui.Hex("#fb923c"), OrangeBg: ui.Hex("#3b2a1a"),
			NeutralInk: primaryFg, NeutralBg: p.Muted.Alpha(0.65),

			PillRed: ui.Hex("#ffb4a8"), PillRedBg: ui.Hex("#4a2420"),
			PillAmber: ui.Hex("#f4cf7a"), PillAmberBg: ui.Hex("#443819"),
			PillGreen: ui.Hex("#8fd9ae"), PillGreenBg: ui.Hex("#1f3b2b"),
			PillBlue: ui.Hex("#a8c3f7"), PillBlueBg: ui.Hex("#24344f"),
			PillNeutral: primaryFg, PillNeutralBg: p.Muted.Alpha(0.65),

			Link: ui.Hex("#5aa2ff"), PrimaryBg: primary, OnPrimary: onPrimary,
		}
	}
	return Semantic{
		Danger: destructive, DangerBg: ui.Hex("#fde8e6"),
		Success: ui.Hex("#2f7a48"), SuccessBg: ui.Hex("#e7f6ed"),
		Warning: ui.Hex("#805500"), WarningBg: ui.Hex("#fff4d6"),
		Info: ui.Hex("#355ba5"), InfoBg: ui.Hex("#eef3ff"),
		OrangeInk: ui.Hex("#9a4a06"), OrangeBg: ui.Hex("#fdf0e1"),
		NeutralInk: ui.Hex("#5f5f66"), NeutralBg: ui.Hex("#f2f1ed"),

		PillRed: ui.Hex("#b42318"), PillRedBg: ui.Hex("#fde8e6"),
		PillAmber: ui.Hex("#805500"), PillAmberBg: ui.Hex("#fff4d6"),
		PillGreen: ui.Hex("#1c7c4a"), PillGreenBg: ui.Hex("#e7f6ed"),
		PillBlue: ui.Hex("#355ba5"), PillBlueBg: ui.Hex("#eef3ff"),
		PillNeutral: ui.Hex("#5f5f66"), PillNeutralBg: ui.Hex("#f2f1ed"),

		Link: ui.Hex("#2461b8"), PrimaryBg: primary, OnPrimary: onPrimary,
	}
}
