package app

import (
	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// Material / elevation roles (Geist Materials + Fluent 2 elevation, expressed
// with this app's Apple-base tokens). Floating surfaces pick a role instead
// of choosing radius/border/shadow ad hoc. Tooltips are tightest; modals get
// the largest sheet radius and the deepest, softest lift.
type mgMaterialRole uint8

const (
	mgMatTooltip mgMaterialRole = iota
	mgMatToast
	mgMatPopover
	mgMatModal
)

// Radius scale for floating materials (cards keep the theme radius).
const (
	radiusToast   = 12
	radiusPopover = 14
)

// mgMaterialRadius is the single role → corner table. It is intentionally
// ordered tooltip < toast < popover < modal: the larger the surface, the
// softer its corner.
func mgMaterialRadius(role mgMaterialRole) float32 {
	switch role {
	case mgMatTooltip:
		return radiusMd // 10
	case mgMatToast:
		return radiusToast // 12
	case mgMatPopover:
		return radiusPopover // 14
	case mgMatModal:
		return radiusXl // 16
	}
	return radiusMd
}

// mgMaterialShadow is the role → elevation table. Light mode uses soft,
// tucked ambient + contact shadows; dark mode raises via deeper black.
func mgMaterialShadow(el ui.Element, p *theme.Palette, role mgMaterialRole) ui.Element {
	switch role {
	case mgMatTooltip:
		if p.Dark {
			return el.FloatShadow(0, 2, 6, -1, ui.RGBA(0, 0, 0, 0.25)).
				FloatShadow(0, 1, 2, 0, ui.RGBA(0, 0, 0, 0.18))
		}
		return el.FloatShadow(0, 2, 6, -1, ui.RGBA(20, 22, 30, 0.12)).
			FloatShadow(0, 1, 2, 0, ui.RGBA(20, 22, 30, 0.06))
	case mgMatToast:
		if p.Dark {
			return el.FloatShadow(0, 8, 24, -6, ui.RGBA(0, 0, 0, 0.42)).
				FloatShadow(0, 2, 6, -1, ui.RGBA(0, 0, 0, 0.22))
		}
		return el.FloatShadow(0, 8, 24, -6, ui.RGBA(20, 22, 30, 0.14)).
			FloatShadow(0, 2, 6, -1, ui.RGBA(20, 22, 30, 0.07))
	case mgMatPopover:
		if p.Dark {
			return el.FloatShadow(0, 4, 12, -3, ui.RGBA(0, 0, 0, 0.28)).
				FloatShadow(0, 1, 3, 0, ui.RGBA(0, 0, 0, 0.16))
		}
		return el.FloatShadow(0, 4, 12, -3, ui.RGBA(20, 22, 30, 0.12)).
			FloatShadow(0, 1, 3, 0, ui.RGBA(20, 22, 30, 0.06))
	case mgMatModal:
		if p.Dark {
			return el.FloatShadow(0, 28, 60, -16, ui.RGBA(0, 0, 0, 0.55)).
				FloatShadow(0, 8, 20, -8, ui.RGBA(0, 0, 0, 0.34))
		}
		return el.FloatShadow(0, 28, 60, -16, ui.RGBA(20, 22, 30, 0.20)).
			FloatShadow(0, 8, 20, -8, ui.RGBA(20, 22, 30, 0.10))
	}
	return el
}

// mgMaterialPanel styles a floating panel for its role: radius, 1px border,
// popover fill and role shadow. Callers add only geometry (width/height/
// padding/clip); the material itself comes from here.
func mgMaterialPanel(el ui.Element, p *theme.Palette, role mgMaterialRole) ui.Element {
	return mgMaterialShadow(el.Radius(mgMaterialRadius(role)).Border(1, p.Border).Background(p.Popover), p, role)
}
