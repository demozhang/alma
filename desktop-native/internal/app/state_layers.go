package app

import (
	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// Interaction state layers (Material 3 mechanism, adapted to the Apple base):
// hover / pressed / focus / disabled are tokens, not per-component colours.
// Only one layer is shown at a time; pressed wins while the pointer is down,
// so a held button never stacks its hover wash and press wash.
const (
	stateHoverAlphaLight   float32 = 0.06
	stateHoverAlphaDark    float32 = 0.09
	statePressedAlphaLight float32 = 0.12
	statePressedAlphaDark  float32 = 0.16
	stateFocusAlpha        float32 = 0.18 // information only: mygo draws the 2px ring with theme.Focus
	stateDisabledOpacity   float32 = 0.50
)

type mgInteractionState uint8

const (
	mgStateRest mgInteractionState = iota
	mgStateHover
	mgStatePressed
	mgStateFocus
	mgStateDisabled
)

// stateAlpha is the one opacity table for neutral state layers.
func stateAlpha(p *theme.Palette, st mgInteractionState) float32 {
	switch st {
	case mgStateHover:
		if p != nil && p.Dark {
			return stateHoverAlphaDark
		}
		return stateHoverAlphaLight
	case mgStatePressed:
		if p != nil && p.Dark {
			return statePressedAlphaDark
		}
		return statePressedAlphaLight
	case mgStateFocus:
		return stateFocusAlpha
	case mgStateDisabled:
		return stateDisabledOpacity
	}
	return 0
}

// stateLayer returns the translucent on-surface wash for a state. It is used
// by row hover/press washes and by callers that need a single overlay.
func stateLayer(p *theme.Palette, st mgInteractionState) ui.Color {
	switch st {
	case mgStateFocus:
		return p.Ring.Alpha(stateAlpha(p, st))
	case mgStateDisabled:
		return p.MutedForeground.Alpha(0.38)
	}
	return p.Foreground.Alpha(stateAlpha(p, st))
}

// mgBtnSurface picks a button fill with at most one state layer: pressed
// replaces hover rather than multiplying it. Filled buttons lift with white
// (on-primary/on-destructive); neutral buttons tint toward foreground.
func mgBtnSurface(p *theme.Palette, v btnVariant, hovered, pressed bool) (bg, fg ui.Color) {
	if !pressed {
		return btnColors(p, v, hovered)
	}
	switch v {
	case btnPrimary, btnDestructive:
		bg, fg = btnColors(p, v, false)
		bg = bg.Mix(ui.Hex("#ffffff"), stateAlpha(p, mgStatePressed))
	case btnOutline, btnOutlineSm:
		bg, fg = btnColors(p, v, false)
		bg = bg.Mix(p.Foreground, stateAlpha(p, mgStatePressed))
	case btnGhost:
		bg, fg = btnColors(p, v, true)
		bg = bg.Mix(p.Foreground, stateAlpha(p, mgStatePressed))
	case btnDanger:
		bg, fg = p.Destructive.Alpha(0.18), p.Destructive
	default:
		bg, fg = btnColors(p, v, false)
	}
	return bg, fg
}

// rowPressed is a list row's press wash, matching rowHover's state table.
func rowPressed(p *theme.Palette) ui.Color {
	return stateLayer(p, mgStatePressed)
}

// rowHoverState is rowHover expressed through the shared state table.
func rowHoverState(p *theme.Palette) ui.Color {
	return stateLayer(p, mgStateHover)
}
