package ui

import (
	"image/color"
	"math"
	"time"

	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
)

// Helpers for what this package draws itself: tables and logs.

type statusTone int

const (
	toneNone statusTone = iota
	toneOK
	toneIdle
	toneBusy
	toneWarn
	toneBad
)

// look is a tone's icon, the colours of the icon and its text, and a background for what needs attention.
func (p palette) look(tone statusTone) (glyph lucide.Icon, mark, ink, background color.NRGBA) {
	switch tone {
	case toneOK: // what works stays quiet, so that what does not stands out
		return lucide.Check, p.emerald, p.muted, color.NRGBA{}
	case toneBusy:
		return lucide.CircleDashed, p.sky, p.sky, color.NRGBA{}
	case toneWarn:
		return lucide.TriangleAlert, p.amber, p.amber, p.amberBg
	case toneBad:
		return lucide.X, p.rose, p.rose, p.roseBg
	}
	return lucide.Pause, p.muted, p.muted, color.NRGBA{}
}

// badge is a status as an icon and a word, never as a colour alone.
func (p palette) badge(tone statusTone, label string) fluidui.Element {
	glyph, mark, ink, background := p.look(tone)
	e := row(icon(glyph, 14, mark), clipped(label, textBody, ink)).Gap(6).Height(fluidui.Px(20)).MinWidth(fluidui.Px(0))
	if background.A > 0 {
		e = e.Padding(0, 8).Background(fluidui.Solid(background)).Radius(10)
	}
	return e
}

// paintBadge draws the same into b.
func (w *win) paintBadge(r *fluidui.Renderer, b fluidui.Rect, tone statusTone, label string, size float64) {
	z := r.TextScale()
	glyph, mark, ink, background := w.pal.look(tone)
	h, mid := 20*z, b.Y+b.H/2
	if background.A > 0 {
		width, _ := r.Measure(label, size, 500)
		pill := fluidui.Rect{X: b.X, Y: mid - h/2, W: math.Min(b.W, width+w.pal.badgeExtra(tone)*z), H: h}
		r.Fill(pill, h/2, background)
		b.X, b.W = b.X+8*z, pill.W-16*z
	}
	_ = r.DrawIcon(fluidui.Rect{X: b.X, Y: mid - 7*z, W: 14 * z, H: 14 * z}, glyph, fluidui.IconOptions{Color: mark, StrokeWidth: 2.5})
	b.X, b.W = b.X+20*z, b.W-20*z
	r.Text(b, w.ellipsis(r, fluidui.SansFont, label, size, 500, b.W), size, 500, ink, false)
}

// badgeExtra is the width that paintBadge needs beside the text.
func (p palette) badgeExtra(tone statusTone) float64 {
	if _, _, _, background := p.look(tone); background.A > 0 {
		return 36
	}
	return 20
}

// ellipsis shortens text to a width.
func ellipsis(r *fluidui.Renderer, s string, size float64, weight int, width float64) string {
	if w, _ := r.Measure(s, size, weight); w <= width+.5 {
		return s
	}
	runes := []rune(s)
	low, high := 0, len(runes)
	for low < high {
		mid := (low + high + 1) / 2
		if w, _ := r.Measure(string(runes[:mid])+"…", size, weight); w <= width {
			low = mid
		} else {
			high = mid - 1
		}
	}
	return string(runes[:low]) + "…"
}

const maxCuts = 4096

// cutKey is a text to shorten, and all that its width depends on.
type cutKey struct {
	text                          string
	family                        fluidui.FontFamily
	weight                        int
	size, width, textScale, scale float64
}

// ellipsis does the same for text that is drawn on every frame, and remembers the results. family is the
// font that r draws with now.
func (w *win) ellipsis(r *fluidui.Renderer, family fluidui.FontFamily, s string, size float64, weight int, width float64) string {
	key := cutKey{s, family, weight, size, width, r.TextScale(), r.Scale()}
	short, ok := w.cuts[key]
	if !ok {
		if len(w.cuts) >= maxCuts {
			clear(w.cuts)
		}
		short = ellipsis(r, s, size, weight, width)
		w.cuts[key] = short
	}
	return short
}

// scroller is one axis of a scrolling area that draws its own bar.
type scroller struct {
	offset, content, view float64
	grab                  float64 // where on the thumb it was taken
	dragging              bool
}

const barWidth = 11

func (s *scroller) limit() float64 { return math.Max(0, s.content-s.view) }

func (s *scroller) set(content, view float64) {
	s.content, s.view = content, view
	s.to(s.offset)
}

func (s *scroller) to(offset float64) { s.offset = math.Max(0, math.Min(s.limit(), offset)) }

// reveal scrolls as little as possible to show a part of the content.
func (s *scroller) reveal(from, to float64) {
	if from < s.offset {
		s.to(from)
	} else if to > s.offset+s.view {
		s.to(to - s.view)
	}
}

// thumb is where the bar's handle starts and how long it is, on a track as long as the view.
func (s *scroller) thumb() (start, length float64) {
	if s.limit() == 0 {
		return 0, 0
	}
	length = math.Max(24, s.view*s.view/s.content)
	return (s.view - length) * s.offset / s.limit(), length
}

// press starts dragging the bar from a point on its track. Beside the handle, the handle jumps there.
func (s *scroller) press(at float64) {
	start, length := s.thumb()
	s.dragging = true
	s.grab = at - start
	if at < start || at > start+length {
		s.grab = length / 2
		s.drag(at)
	}
}

func (s *scroller) drag(at float64) {
	if _, length := s.thumb(); s.view > length {
		s.to((at - s.grab) / (s.view - length) * s.limit())
	}
}

// paint draws the bar along the right edge of view, or its bottom edge.
func (s *scroller) paint(r *fluidui.Renderer, view fluidui.Rect, horizontal bool, ink color.NRGBA) {
	start, length := s.thumb()
	if length == 0 {
		return
	}
	b := fluidui.Rect{X: view.X + view.W - barWidth + 2, Y: view.Y + start, W: barWidth - 4, H: length}
	if horizontal {
		b = fluidui.Rect{X: view.X + start, Y: view.Y + view.H - barWidth + 2, W: length, H: barWidth - 4}
	}
	r.Fill(b, (barWidth-4)/2., ink)
}

// hint is a tooltip for a part of something that this package draws itself.
type hint struct {
	text  string
	at    fluidui.Rect
	shown bool
	timer *time.Timer
}

const hintDelay = 600 * time.Millisecond

// over says what the pointer is on; no text hides the hint.
func (h *hint) over(w *win, text string, at fluidui.Rect) {
	if h.text == text && h.at == at {
		return
	}
	if h.timer != nil {
		h.timer.Stop()
	}
	h.text, h.at, h.shown = text, at, false
	if text == "" {
		return
	}
	h.timer = time.AfterFunc(hintDelay, func() {
		w.post(func() {
			if h.text == text && h.at == at {
				h.shown = true
				w.view.Invalidate()
			}
		})
	})
}

// paint draws it last, inside area.
func (h *hint) paint(r *fluidui.Renderer, area fluidui.Rect, p palette) {
	if !h.shown {
		return
	}
	z := r.TextScale()
	w, _ := r.Measure(h.text, 12, 400)
	b := fluidui.Rect{X: h.at.X, Y: h.at.Y + h.at.H + 4*z, W: math.Min(w+16*z, area.W-8), H: 24 * z}
	b.X = math.Max(area.X+4, math.Min(b.X, area.X+area.W-b.W-4))
	if b.Y+b.H > area.Y+area.H {
		b.Y = h.at.Y - b.H - 4*z
	}
	r.Fill(b, 6, p.active)
	r.Border(b, 6, 1, p.control)
	inner := fluidui.Rect{X: b.X + 8*z, Y: b.Y, W: b.W - 16*z, H: b.H}
	r.Text(inner, ellipsis(r, h.text, 12, 400, inner.W), 12, 400, p.text, false)
}
