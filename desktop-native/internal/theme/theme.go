// Package theme carries Alma's design tokens (src/index.css :root and
// .dark) into MyGo themes, so the native app looks like the Electron one.
package theme

import "github.com/egoist/mygo/ui"

// Palette is the set of Alma tokens the views use beyond ui.Theme's.
type Palette struct {
	Dark bool

	tip *ui.TooltipLook

	Background, Foreground      ui.Color
	Card, CardForeground        ui.Color
	Popover, PopoverForeground  ui.Color
	Primary, PrimaryForeground  ui.Color
	Secondary, SecondaryFg      ui.Color
	Muted, MutedForeground      ui.Color
	Accent, AccentForeground    ui.Color
	Destructive                 ui.Color
	Border, Input, Ring         ui.Color
	Sidebar, SidebarForeground  ui.Color
	SidebarAccent, SidebarAccFg ui.Color
	SidebarBorder               ui.Color
	ChatUserBg, ChatUserFg      ui.Color
	Scrollbar                   ui.Color
	Sel                         ui.Color // a picked list row's wash (menus, pickers); zero: derived from Primary

	// Measured from the Electron renderer (scripts/reference.mjs).
	CardEdge      ui.Color // the floating sidebar's and rail's 1px edge
	CardShadow    ui.Color // a floating pill's shadow (the sidebar card: sbCardShadow)
	RowFg         ui.Color // an unselected sidebar row's title
	CodeBlockBg   ui.Color
	CodeBlockEdge ui.Color
	ComposerBg    ui.Color // the home composer's muted wash

	// InlineCodeBg and InlineCodeFg are a theme's own fill and ink for
	// inline code in chat (base30 inline_code_bg / inline_code_fg); zero:
	// derived from Foreground (fb1_markdown.go fb1InlineCode).
	InlineCodeBg, InlineCodeFg ui.Color

	Radius   float32
	FontSize float32
}

// Light is the Apple-style light look: the cool grey of macOS/iOS system
// backgrounds, pure white cards, near-black ink, hairline separators and a
// larger continuous-style corner radius. Interactive focus uses system blue.
func Light() *Palette {
	return &Palette{
		Background: ui.Hex("#f5f5f7"), Foreground: ui.Hex("#1d1d1f"),
		Card: ui.Hex("#ffffff"), CardForeground: ui.Hex("#1d1d1f"),
		Popover: ui.Hex("#ffffff"), PopoverForeground: ui.Hex("#1d1d1f"),
		Primary: ui.Hex("#2461b8"), PrimaryForeground: ui.Hex("#ffffff"),
		Secondary: ui.Hex("#f2f2f7"), SecondaryFg: ui.Hex("#3a3a3c"),
		Muted: ui.Hex("#f2f2f7"), MutedForeground: ui.Hex("#6e6e73"),
		Accent: ui.Hex("#e8e8ed"), AccentForeground: ui.Hex("#1d1d1f"),
		Destructive: ui.Hex("#d64545"),
		Border:      ui.Hex("#e5e5ea"), Input: ui.Hex("#d2d2d7"), Ring: ui.Hex("#007aff"),
		Sidebar: ui.Hex("#f5f5f7"), SidebarForeground: ui.Hex("#3a3a3c"),
		SidebarAccent: ui.Hex("#ffffff"), SidebarAccFg: ui.Hex("#1d1d1f"),
		SidebarBorder: ui.Hex("#e5e5ea"),
		ChatUserBg:    ui.Hex("#f2f2f7"), ChatUserFg: ui.Hex("#1d1d1f"),
		Scrollbar: ui.Hex("#c7c7cc"),
		Sel:       ui.Hex("#e8e8ed"),
		CardEdge:  ui.Hex("#e5e5ea"), CardShadow: ui.RGBA(0, 0, 0, 0.12),
		RowFg:       ui.Hex("#3a3a3c"),
		CodeBlockBg: ui.Hex("#f5f5f7"), CodeBlockEdge: ui.Hex("#e5e5ea"),
		ComposerBg: ui.Hex("#ffffff"),
		Radius:     14, FontSize: 13,
	}
}

// Dark is the Apple-style dark look: black grouped background, graphite
// cards, bright system labels and the same larger corner radius.
func Dark() *Palette {
	return &Palette{
		Dark:       true,
		Background: ui.Hex("#000000"), Foreground: ui.Hex("#f5f5f7"),
		Card: ui.Hex("#1c1c1e"), CardForeground: ui.Hex("#f5f5f7"),
		Popover: ui.Hex("#2c2c2e"), PopoverForeground: ui.Hex("#f5f5f7"),
		Primary: ui.Hex("#3274bc"), PrimaryForeground: ui.Hex("#ffffff"),
		Secondary: ui.Hex("#2c2c2e"), SecondaryFg: ui.Hex("#ebebf5"),
		Muted: ui.Hex("#2c2c2e"), MutedForeground: ui.Hex("#98989d"),
		Accent: ui.Hex("#3a3a3c"), AccentForeground: ui.Hex("#f5f5f7"),
		Destructive: ui.Hex("#ff6961"),
		Border:      ui.Hex("#38383a"), Input: ui.Hex("#38383a"), Ring: ui.Hex("#0a84ff"),
		Sidebar: ui.Hex("#000000"), SidebarForeground: ui.Hex("#ebebf5"),
		SidebarAccent: ui.Hex("#1c1c1e"), SidebarAccFg: ui.Hex("#f5f5f7"),
		SidebarBorder: ui.Hex("#38383a"),
		ChatUserBg:    ui.Hex("#1c1c1e"), ChatUserFg: ui.Hex("#f5f5f7"),
		Scrollbar: ui.Hex("#48484a"),
		Sel:       ui.Hex("#2c2c2e"),
		CardEdge:  ui.Hex("#38383a"), CardShadow: ui.RGBA(0, 0, 0, 0.6),
		RowFg:       ui.Hex("#ebebf5"),
		CodeBlockBg: ui.Hex("#1c1c1e"), CodeBlockEdge: ui.Hex("#2c2c2e"),
		ComposerBg: ui.Hex("#1c1c1e"),
		Radius:     14, FontSize: 13,
	}
}

// SoftDark is Dark lifted a step for long reading: Apple's elevated
// graphite layers with softened labels.
func SoftDark() *Palette {
	return &Palette{
		Dark:       true,
		Background: ui.Hex("#1c1c1e"), Foreground: ui.Hex("#f2f2f7"),
		Card: ui.Hex("#2c2c2e"), CardForeground: ui.Hex("#f2f2f7"),
		Popover: ui.Hex("#3a3a3c"), PopoverForeground: ui.Hex("#f2f2f7"),
		Primary: ui.Hex("#3274bc"), PrimaryForeground: ui.Hex("#ffffff"),
		Secondary: ui.Hex("#3a3a3c"), SecondaryFg: ui.Hex("#ebebf5"),
		Muted: ui.Hex("#2c2c2e"), MutedForeground: ui.Hex("#aeaeb2"),
		Accent: ui.Hex("#48484a"), AccentForeground: ui.Hex("#f2f2f7"),
		Destructive: ui.Hex("#ff6961"),
		Border:      ui.Hex("#48484a"), Input: ui.Hex("#48484a"), Ring: ui.Hex("#0a84ff"),
		Sidebar: ui.Hex("#1c1c1e"), SidebarForeground: ui.Hex("#d1d1d6"),
		SidebarAccent: ui.Hex("#2c2c2e"), SidebarAccFg: ui.Hex("#f2f2f7"),
		SidebarBorder: ui.Hex("#3a3a3c"),
		ChatUserBg:    ui.Hex("#2c2c2e"), ChatUserFg: ui.Hex("#f2f2f7"),
		Scrollbar: ui.Hex("#636366"),
		Sel:       ui.Hex("#3a3a3c"),
		CardEdge:  ui.Hex("#3a3a3c"), CardShadow: ui.RGBA(0, 0, 0, 0.55),
		RowFg:       ui.Hex("#d1d1d6"),
		CodeBlockBg: ui.Hex("#2c2c2e"), CodeBlockEdge: ui.Hex("#3a3a3c"),
		ComposerBg: ui.Hex("#2c2c2e"),
		Radius:     14, FontSize: 13,
	}
}

// For returns the palette for an appearance.
func For(dark bool) *Palette {
	if dark {
		return Dark()
	}
	return Light()
}

// UI builds the MyGo theme from a palette. Menu/dropdown hovers use Muted,
// never Accent (CLAUDE.md: the dark accent is a bright green).
func (p *Palette) UI() *ui.Theme {
	var t *ui.Theme
	if p.Dark {
		t = ui.DarkTheme()
	} else {
		t = ui.LightTheme()
	}
	t.Background = p.Background
	t.Surface = p.Card
	t.SurfaceHover = p.Muted
	t.SurfacePressed = p.Secondary
	t.Border = p.Border
	t.Text = p.Foreground
	t.TextMuted = p.MutedForeground
	t.Accent = p.Primary
	t.AccentHover = p.Primary.Mix(p.Foreground, 0.08)
	t.AccentPressed = p.Primary.Mix(p.Foreground, 0.16)
	t.AccentText = p.PrimaryForeground
	t.Danger = p.Destructive
	t.Selection = r3Selection(p)
	t.SelectionText = s1SelectionText(p)
	t.Focus = p.Ring
	t.Scrollbar = p.Scrollbar
	// --scrollbar-size is 8px, but its thumb has a 2px transparent border
	// (background-clip: padding-box): what shows is 4px wide.
	t.ScrollbarWidth = 4
	t.Radius = 10
	t.Spacing = 4
	t.FontSize = p.FontSize
	t.Tooltip = p.tipLook()
	return t
}

// Tooltip draws Element.Tooltip's tip in the app's look, set by package
// app; until then the same box without its motion. mygo's own is the
// inverse box, light in a dark theme, unlike every TooltipContent origin
// draws.
var Tooltip func(c *ui.Context, p *Palette, anchor ui.Element, text string)

// tipLook is the palette's Element.Tooltip look, made once so the themes
// UI builds from one palette stay equal.
func (p *Palette) tipLook() *ui.TooltipLook {
	if p.tip == nil {
		p.tip = &ui.TooltipLook{Show: func(c *ui.Context, anchor ui.Element, text string) {
			if Tooltip != nil { // read late: package vars build themes before init runs
				Tooltip(c, p, anchor, text)
				return
			}
			ui.TooltipBase(c, anchor, func(tip ui.Element) {
				tip.Margin(0, 0, 6, 0).MaxWidth(320).Padding(4.875, 9.75).Radius(10).
					Background(p.Popover).Border(1, p.Border).Shadow(0, 4, 6, -1, ui.RGBA(0, 0, 0, 0.1))
				tip.Children(func() { ui.Text(c, text).FontSize(p.FontSize * 0.75).TextColor(p.PopoverForeground) })
			})
		}}
	}
	return p.tip
}
