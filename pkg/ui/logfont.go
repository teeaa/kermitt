package ui

import (
	"embed"
	"encoding/binary"
	"image"
	"image/color"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"

	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// bundledFonts come with the app. The default is a copy of the toolkit's own font, which it doesn't share.
//
//go:embed fonts
var bundledFonts embed.FS

// logFont is a monospace font for the logs and the shell. A window reads it once, as it opens.
type logFont struct {
	id, name string
	files    []string // the first one that is bundled or installed is used
}

var logFonts = []logFont{
	{"default", "Default Mono", []string{"IoskeleyMonoTerm-Regular.ttf"}},
	{"jetbrains-mono", "JetBrains Mono", []string{"JetBrainsMono-Regular.ttf"}},
	{"fira-code", "Fira Code", []string{"FiraCode-Regular.ttf", "FiraCode-Regular.otf", "FiraCodeNerdFontMono-Regular.ttf", "FiraCodeNerdFont-Regular.ttf"}},
	{"sf-mono", "SF Mono", []string{"SF-Mono-Regular.otf", "SFNSMono.ttf"}},
	{"menlo", "Menlo", []string{"Menlo.ttc"}},
	{"courier-new", "Courier New", []string{"Courier New.ttf", "cour.ttf"}},
}

const (
	logFontKey     = "kermitt_log_font_family"
	logFontSizeKey = "kermitt_log_font_size"
	logFontMin     = 11
	logFontMax     = 16
	logFontDefault = 12
)

func (p *prefs) logFont() logFont {
	for _, f := range logFonts {
		if f.id == p.get(logFontKey) {
			return f
		}
	}
	return logFonts[0]
}

func (p *prefs) logFontSize() float64 {
	return p.number(logFontSizeKey, logFontMin, logFontMax, logFontDefault)
}

func fontDirs() []string {
	home, _ := os.UserHomeDir()
	switch runtime.GOOS {
	case "darwin":
		return []string{filepath.Join(home, "Library/Fonts"), "/Library/Fonts", "/System/Library/Fonts", "/System/Library/Fonts/Supplemental"}
	case "windows":
		return []string{filepath.Join(home, `AppData\Local\Microsoft\Windows\Fonts`), filepath.Join(os.Getenv("SystemRoot"), "Fonts")}
	}
	return []string{filepath.Join(home, ".local/share/fonts"), "/usr/local/share/fonts", "/usr/share/fonts"}
}

// file finds the font on this computer, or returns "".
func (f logFont) file() string {
	for _, name := range f.files {
		for _, dir := range fontDirs() {
			// Linux distributions sort fonts into folders by kind and name
			for _, pattern := range []string{"", "*", "*/*"} {
				if found, _ := filepath.Glob(filepath.Join(dir, pattern, name)); len(found) > 0 {
					return found[0]
				}
			}
		}
	}
	return ""
}

func (f logFont) bundled() []byte {
	for _, name := range f.files {
		if data, err := bundledFonts.ReadFile("fonts/" + name); err == nil {
			return data
		}
	}
	return nil
}

// installedFonts are the choices of a font for the logs. It searches the disk, so not on the UI thread.
func installedFonts() []fluidui.SelectOption {
	var fonts []fluidui.SelectOption
	for _, f := range logFonts {
		if f.bundled() != nil || f.file() != "" {
			fonts = append(fonts, f.option())
		}
	}
	return fonts
}

func (f logFont) option() fluidui.SelectOption {
	return fluidui.SelectOption{Value: f.id, Label: f.name}
}

func (f logFont) data() []byte {
	if data := f.bundled(); data != nil {
		return data
	}
	data, err := os.ReadFile(f.file())
	if err != nil {
		return nil
	}
	return firstFace(data)
}

// logFontData is the chosen font's file, or nil for the default, which the toolkit has.
func (p *prefs) logFontData() []byte {
	if f := p.logFont(); f.id != logFonts[0].id {
		return f.data()
	}
	return nil
}

// sampler draws text in this font, whichever font the window opened with, and gives what makes an element of
// it. size is in points, and scale is how many pixels a point has. Only making the element is fast enough for
// the UI thread.
func (f logFont) sampler(size, scale float64) func(s string, ink color.NRGBA) func() fluidui.Element {
	parsed, err := opentype.Parse(f.data())
	var face font.Face
	if err == nil {
		face, err = opentype.NewFace(parsed, &opentype.FaceOptions{Size: size * scale, DPI: 72})
	}
	if err != nil {
		slog.Warn("[UI] Could not show the font", "font", f.name, "error", err)
	}
	return func(s string, ink color.NRGBA) func() fluidui.Element {
		plain := func() fluidui.Element { return text(s, size, ink).WithFontFamily(fluidui.MonospaceFont) }
		if face == nil {
			return plain
		}
		m := face.Metrics()
		img := image.NewRGBA(image.Rect(0, 0, font.MeasureString(face, s).Ceil(), int(size*scale*1.65)))
		top := (fixed.I(img.Rect.Max.Y) - m.Ascent - m.Descent) / 2
		(&font.Drawer{Dst: img, Src: image.NewUniform(ink), Face: face, Dot: fixed.Point26_6{Y: fixed.I((top + m.Ascent).Round())}}).DrawString(s)
		bitmap, err := fluidui.NewBitmap(img)
		if err != nil {
			return plain
		}
		return func() fluidui.Element {
			return fluidui.NewImage(fluidui.ImageProps{Image: bitmap}).AccessibleName(s).NoShrink().
				Width(fluidui.Px(float64(img.Rect.Dx()) / scale)).Height(fluidui.Px(float64(img.Rect.Dy()) / scale))
		}
	}
}

// firstFace turns a font collection into a font, as the toolkit reads only those: the first face's
// table directory goes in front of the file, with its offsets moved by its length.
func firstFace(data []byte) []byte {
	if len(data) < 16 || string(data[:4]) != "ttcf" {
		return data
	}
	start := int(binary.BigEndian.Uint32(data[12:]))
	if start+12 > len(data) {
		return nil
	}
	size := 12 + 16*int(binary.BigEndian.Uint16(data[start+4:]))
	if start+size > len(data) {
		return nil
	}
	font := append(append(make([]byte, 0, size+len(data)), data[start:start+size]...), data...)
	for at := 12 + 8; at < size; at += 16 {
		binary.BigEndian.PutUint32(font[at:], binary.BigEndian.Uint32(font[at:])+uint32(size))
	}
	return font
}
