package ui

import (
	"image/color"

	"github.com/wailsapp/wails/v3/pkg/fluidui"
)

// palette is the colours of a theme. Text and accent colours keep at least 4.5:1 on app, surface and
// hover, and control 3:1, so check them when you change one.
type palette struct {
	dark                    bool
	app, surface            color.NRGBA
	hover, active           color.NRGBA
	line, strong, control   color.NRGBA // borders: of areas, of buttons, of fields
	text, muted, dim        color.NRGBA
	accent, fill, onFill    color.NRGBA
	terminal                color.NRGBA
	rose, violet, blue      color.NRGBA
	emerald, amber, sky     color.NRGBA
	roseBg, amberBg, blueBg color.NRGBA
	emeraldBg, skyBg        color.NRGBA
	roseLine, amberLine     color.NRGBA
}

type themePreset struct{ id, name string }

var themePresets = []themePreset{
	{"kermitt", "Kermitt"}, {"catppuccin", "Catppuccin Mocha"}, {"tokyo-night", "Tokyo Night"}, {"nord", "Nord"}, {"dracula", "Dracula"},
}

const (
	themeModeKey     = "kermitt_theme_mode"
	themePresetKey   = "kermitt_theme_preset"
	themeContrastKey = "kermitt_theme_contrast"
	maxContrast      = 40 // percent of black or white blended in; more would make all colours look the same
)

func (p *prefs) themeMode() string { return p.choice(themeModeKey, "dark", "light", "system") }

func (p *prefs) themePreset() string {
	switch saved := p.get(themePresetKey); saved {
	case "tokyonight":
		return "tokyo-night"
	default:
		for _, t := range themePresets {
			if t.id == saved {
				return saved
			}
		}
		return "kermitt"
	}
}

func (p *prefs) contrast() float64 { return p.number(themeContrastKey, 0, maxContrast, 0) }

// palette is the one the user chose. systemDark is what the desktop has.
func (p *prefs) palette(systemDark bool) palette {
	mode := p.themeMode()
	if mode == "light" || mode == "system" && !systemDark {
		return presetPalette("light").withContrast(p.contrast())
	}
	return presetPalette(p.themePreset()).withContrast(p.contrast())
}

// ink makes a colour chosen for a dark background readable on this one.
func (p palette) ink(c color.NRGBA) color.NRGBA {
	if p.dark {
		return c
	}
	return mix(c, rgb(0x000000), .55)
}

func rgb(v uint32) color.NRGBA { return fluidui.RGB(v) }

func presetPalette(id string) palette {
	c := func(app, surface, hover, active, line, strong, control, text, muted, dim, accent, fill, onFill, terminal uint32) palette {
		return palette{
			dark: true, app: rgb(app), surface: rgb(surface), hover: rgb(hover), active: rgb(active),
			line: rgb(line), strong: rgb(strong), control: rgb(control), text: rgb(text), muted: rgb(muted), dim: rgb(dim),
			accent: rgb(accent), fill: rgb(fill), onFill: rgb(onFill), terminal: rgb(terminal),
			rose: rgb(0xff637e), violet: rgb(0xa684ff), blue: rgb(0x51a2ff), emerald: rgb(0x00d492), amber: rgb(0xffb900), sky: rgb(0x00bcff),
			roseBg: rgb(0x4d0218), amberBg: rgb(0x461901), blueBg: rgb(0x162456), emeraldBg: rgb(0x002c22), skyBg: rgb(0x052f4a),
			roseLine: rgb(0x8b0836), amberLine: rgb(0x7b3306),
		}
	}
	switch id {
	case "light":
		p := c(0xeff4f1, 0xffffff, 0xe4ece8, 0xd3e0da, 0xd9e3de, 0xb4c5bd, 0x738a80, 0x12211c, 0x3f544b, 0x52675e, 0x0b6473, 0x0b6473, 0xffffff, 0xfafcfb)
		p.dark = false
		p.rose, p.violet, p.blue = rgb(0xb4163f), rgb(0x6d28d9), rgb(0x1d4ed8)
		p.emerald, p.amber, p.sky = rgb(0x046c4e), rgb(0x8a4b08), rgb(0x0369a1)
		p.roseBg, p.amberBg, p.blueBg = rgb(0xfdecef), rgb(0xfdf3dc), rgb(0xeaf1fe)
		p.emeraldBg, p.skyBg = rgb(0xe6f6ee), rgb(0xe6f4fc)
		p.roseLine, p.amberLine = rgb(0xf2b3c0), rgb(0xecc98a)
		return p
	case "catppuccin":
		p := c(0x11111b, 0x181825, 0x313244, 0x45475a, 0x313244, 0x585b70, 0x8488a3, 0xcdd6f4, 0xbac2de, 0xa6adc8, 0xcba6f7, 0xcba6f7, 0x11111b, 0x11111b)
		p.rose, p.violet = rgb(0xff8a9d), rgb(0xb69cff)
		return p
	case "tokyo-night":
		return c(0x16161e, 0x1a1b26, 0x24283b, 0x2f354f, 0x292e42, 0x414868, 0x737aa2, 0xc0caf5, 0xa9b1d6, 0x9099c0, 0x7dcfff, 0x7aa2f7, 0x16161e, 0x13141c)
	case "nord":
		p := c(0x242933, 0x2e3440, 0x3b4252, 0x434c5e, 0x3b4252, 0x4c566a, 0x8f9bb0, 0xeceff4, 0xd8dee9, 0xb4bccb, 0x88c0d0, 0x88c0d0, 0x242933, 0x1e222a)
		p.rose, p.violet, p.blue = rgb(0xf5a0aa), rgb(0xc5b3ff), rgb(0x8fc1ff)
		return p
	case "dracula":
		p := c(0x1e1f29, 0x282a36, 0x383a59, 0x44475a, 0x383a4c, 0x565a78, 0x8b91b8, 0xf8f8f2, 0xcfd2e6, 0xaab0d0, 0xff92d0, 0xbd93f9, 0x1e1f29, 0x191a21)
		p.rose, p.violet, p.blue = rgb(0xff8a9d), rgb(0xbfa3ff), rgb(0x7fb8ff)
		return p
	}
	return c(0x0e1715, 0x14201d, 0x1e2f2a, 0x284039, 0x22342f, 0x35504a, 0x708d83, 0xe8f1ec, 0xb0c4ba, 0x8fa69b, 0x62c9d8, 0x17707f, 0xffffff, 0x0a1110)
}

// mix blends share of over into base.
func mix(base, over color.NRGBA, share float64) color.NRGBA {
	blend := func(a, b uint8) uint8 { return uint8(float64(a)*(1-share) + float64(b)*share + .5) }
	return color.NRGBA{R: blend(base.R, over.R), G: blend(base.G, over.G), B: blend(base.B, over.B), A: 255}
}

func fade(c color.NRGBA, alpha float64) color.NRGBA {
	c.A = uint8(float64(c.A) * alpha)
	return c
}

// withContrast moves text and borders towards white or black, and backgrounds the other way. Hovered and
// selected rows keep their colour, or they would fade into the background.
func (p palette) withContrast(percent float64) palette {
	front, back := rgb(0xffffff), rgb(0x000000)
	if !p.dark {
		front, back = back, front
	}
	for _, c := range []*color.NRGBA{&p.strong, &p.control, &p.text, &p.muted, &p.dim} {
		*c = mix(*c, front, percent/100)
	}
	for _, c := range []*color.NRGBA{&p.app, &p.surface} {
		*c = mix(*c, back, percent/100)
	}
	return p
}

// tint is a faint accent on the surface, for selected rows and chips.
func (p palette) tint() color.NRGBA { return mix(p.surface, p.accent, .14) }

func (p palette) theme() fluidui.Theme {
	t := fluidui.NeutralLight()
	if p.dark {
		t = fluidui.NeutralDark()
	}
	t.Dark, t.Radius = p.dark, 8
	t.Background, t.Foreground = p.app, p.text
	t.Card, t.CardForeground = p.surface, p.text
	t.Popover, t.PopoverForeground = p.surface, p.text
	t.Primary, t.PrimaryForeground = p.fill, p.onFill
	t.Secondary, t.SecondaryForeground = p.hover, p.text
	t.Muted, t.MutedForeground = p.hover, p.muted
	t.Accent, t.AccentForeground = p.hover, p.text
	t.Destructive, t.DestructiveForeground = p.rose, p.app // the colour of menu items as well as buttons
	t.Border, t.Input, t.Ring = p.strong, p.control, p.accent
	t.Sidebar, t.SidebarForeground = p.surface, p.muted
	t.SidebarPrimary, t.SidebarPrimaryForeground = p.fill, p.onFill
	t.SidebarAccent, t.SidebarAccentForeground = p.hover, p.text
	t.SidebarBorder, t.SidebarRing = p.line, p.accent
	return t
}
