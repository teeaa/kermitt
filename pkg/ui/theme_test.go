package ui

import (
	"fmt"
	"image/color"
	"math"
	"testing"
)

func contrastRatio(a, b color.NRGBA) float64 {
	luminance := func(c color.NRGBA) float64 {
		channel := func(v uint8) float64 {
			s := float64(v) / 255
			if s <= .03928 {
				return s / 12.92
			}
			return math.Pow((s+.055)/1.055, 2.4)
		}
		return .2126*channel(c.R) + .7152*channel(c.G) + .0722*channel(c.B)
	}
	la, lb := luminance(a), luminance(b)
	return (max(la, lb) + .05) / (min(la, lb) + .05)
}

func TestTextIsReadableInEveryTheme(t *testing.T) {
	for _, id := range []string{"light", "kermitt", "catppuccin", "tokyo-night", "nord", "dracula"} {
		for _, contrast := range []float64{0, maxContrast} {
			p := presetPalette(id).withContrast(contrast)
			for name, ink := range map[string]color.NRGBA{"text": p.text, "muted": p.muted, "dim": p.dim, "accent": p.accent, "rose": p.rose} {
				for where, background := range map[string]color.NRGBA{"app": p.app, "surface": p.surface, "terminal": p.terminal} {
					if r := contrastRatio(ink, background); r < 4.5 {
						t.Errorf("%s at contrast %v: %s on %s is %.2f:1", id, contrast, name, where, r)
					}
				}
			}
			if r := contrastRatio(p.onFill, p.fill); r < 4.5 {
				t.Errorf("%s: button text is %.2f:1", id, r)
			}
		}
	}
}

func TestLogsAreReadableInLightMode(t *testing.T) {
	p := presetPalette("light")
	inks := map[string]color.NRGBA{}
	for name, c := range highlightInks {
		inks["highlight "+name] = p.ink(rgb(c))
	}
	for _, c := range streamColors {
		inks[fmt.Sprintf("pod %x", c)] = p.ink(rgb(c))
	}
	theme := terminalTheme(p)
	for i, c := range theme.ANSI {
		inks[fmt.Sprintf("terminal %d", i)] = c
	}
	for name, ink := range inks {
		if r := contrastRatio(ink, p.terminal); r < 4.5 {
			t.Errorf("%s is %.2f:1", name, r)
		}
	}
}

func TestPaletteFollowsPreferences(t *testing.T) {
	p := testPrefs(t)
	if !p.palette(false).dark {
		t.Error("the default is dark, whatever the desktop has")
	}
	p.set(themeModeKey, "system")
	if p.palette(false).dark || !p.palette(true).dark {
		t.Error("system mode does not follow the desktop")
	}
	p.set(themeModeKey, "light")
	if p.palette(true).dark {
		t.Error("light mode needs a light window")
	}
	p.set(themePresetKey, "tokyonight") // as older versions saved it
	if p.themePreset() != "tokyo-night" {
		t.Errorf("preset = %q", p.themePreset())
	}
}
