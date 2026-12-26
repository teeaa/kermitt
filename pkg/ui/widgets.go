package ui

import (
	"image/color"
	"log/slog"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
)

// noIcon is for a button with only text.
var noIcon lucide.Icon

func noPolling() time.Duration { return -1 }

var digitXRe = regexp.MustCompile(`\dx\d`)

// fontFor is the monospaced font for a text like api-2x9k: the interface font draws an x between digits as
// a multiplication sign, which would show another pod's name.
func fontFor(s string) fluidui.FontFamily {
	if digitXRe.MatchString(s) {
		return fluidui.MonospaceFont
	}
	return fluidui.SansFont
}

func text(s string, size float64, ink color.NRGBA) fluidui.Element {
	return fluidui.Text(s).FontSize(size).Color(ink).WithFontFamily(fontFor(s))
}

// clipped is text on one line that ends in an ellipsis where it does not fit. Its tooltip is all of it.
func clipped(s string, size float64, ink color.NRGBA) fluidui.Element {
	return text(s, size, ink).Truncate().MinWidth(fluidui.Px(0)).WithTooltip(s)
}

func icon(glyph lucide.Icon, size float64, ink color.Color) fluidui.Element {
	return fluidui.NewIcon(glyph, fluidui.IconOptions{Color: ink}).Width(fluidui.Px(size)).Height(fluidui.Px(size)).NoShrink()
}

func button(label string, variant fluidui.Variant, glyph lucide.Icon, do func()) fluidui.Element {
	return fluidui.NewButton(label, fluidui.ButtonProps{Variant: variant, Icons: fluidui.IconSlots{Leading: glyph}, OnClick: do}).
		Height(fluidui.Px(controlH)).NoShrink()
}

// iconButton shows only an icon. name is its tooltip and what a screen reader says.
func iconButton(name string, glyph lucide.Icon, size float64, do func()) fluidui.Element {
	e := fluidui.NewButton(name, fluidui.ButtonProps{Variant: fluidui.Ghost, IconOnly: true, Icons: fluidui.IconSlots{Leading: glyph}, OnClick: do}).
		Width(fluidui.Px(size)).Height(fluidui.Px(size)).NoShrink()
	if size < controlH {
		// The library's icon keeps 8 pixels to each edge, which leaves nothing of it here
		body := e.Widget.PaintControl
		e.Widget.PaintControl = func(r *fluidui.Renderer, w *fluidui.Widget, s fluidui.ControlState) bool {
			icons := w.Icons
			w.Icons = fluidui.IconSlots{}
			body(r, w, s)
			w.Icons = icons
			r.WithOpacity(s.DisabledOpacity(.45), func() {
				_ = r.DrawIcon(w.Bounds.Inset(max(3, (w.Bounds.W-16)/2)), icons.Leading, fluidui.IconOptions{Color: r.Theme.Foreground})
			})
			return true
		}
	}
	return e
}

func spacer() fluidui.Element { return fluidui.FlexRow().Grow(1) }

func row(children ...fluidui.Element) fluidui.Element {
	return fluidui.FlexRow(children...).Align(fluidui.AlignCenter)
}

func stack(children ...fluidui.Element) fluidui.Element { return fluidui.FlexColumn(children...) }

// line is a border along one side of an area.
func line(ink color.NRGBA, vertical bool) fluidui.Element {
	e := fluidui.FlexRow().Background(fluidui.Solid(ink)).NoShrink()
	if vertical {
		return e.Width(fluidui.Px(1)).AlignSelf(fluidui.AlignStretch)
	}
	return e.Height(fluidui.Px(1)).Fluid()
}

// choice is a button of segmented.
type choice struct {
	value, label string
	count        *int
	alert        bool // the number stands out when it is above zero
}

// segmented is a row of choices with one of them on.
func (w *win) segmented(name string, options []choice, value string, do func(string)) fluidui.Element {
	var buttons []fluidui.Element
	for _, o := range options {
		ink := w.pal.muted
		b := fluidui.FlexRow().Align(fluidui.AlignCenter).Gap(6).Padding(0, 10).Height(fluidui.Px(smallH)).Radius(6)
		if o.value == value {
			ink = w.pal.text
			b = b.Background(fluidui.Solid(w.pal.active))
		}
		b.Children = append(b.Children, text(o.label, textBody, ink))
		said := o.label
		if o.count != nil {
			n := text(strconv.Itoa(*o.count), textBody, w.pal.dim)
			if o.alert && *o.count > 0 {
				n = text(strconv.Itoa(*o.count), textBody, w.pal.rose).Weight(600)
			}
			b.Children = append(b.Children, n)
			said += " " + strconv.Itoa(*o.count)
		}
		buttons = append(buttons, w.pressable(b, said, o.value == value, func() { do(o.value) }))
	}
	return fluidui.FlexRow(buttons...).Gap(2).Padding(2).Radius(8).Border(1, fluidui.Solid(w.pal.strong)).
		Background(fluidui.Solid(w.pal.surface)).AccessibleName(name).NoShrink()
}

// setField changes the text of a field, also while the user is in it.
func (w *win) setField(id string, value *fluidui.Property[string], to string) {
	value.Set(to)
	if w.ui.Focused() == id { // a focused field keeps its own text
		w.ui.Blur()
		_ = w.ui.Focus(id)
	}
}

const (
	suggestionsID = "suggestions"
	suggestionH   = 28
)

// historyInput is a text field that offers what was entered in it before, under key.
func (w *win) historyInput(id, key, placeholder string, value *fluidui.Property[string], changed func(string)) fluidui.Element {
	matches := func() []string {
		q := strings.ToLower(strings.TrimSpace(value.Get()))
		var found []string
		for _, h := range w.prefs.history(key) {
			if len(found) < 8 && h != value.Get() && strings.Contains(strings.ToLower(h), q) {
				found = append(found, h)
			}
		}
		return found
	}
	pick := func(h string) {
		w.hideSuggestions()
		w.setField(id, value, h)
		w.prefs.remember(key, h)
		changed(h)
	}
	var offer func()
	offer = func() {
		found, chosen := matches(), w.suggested
		w.hideSuggestions()
		if len(found) == 0 {
			return
		}
		if slices.Contains(found, chosen) { // it may have been forgotten
			w.suggested = chosen
		}
		rows := []fluidui.Element{text("Used before", textSmall, w.pal.muted).Height(fluidui.Px(suggestionH)).Padding(4, 8).NoShrink()}
		for _, h := range found {
			r := row(clipped(h, textBody, w.pal.text).Grow(1), iconButton("Forget "+h, lucide.X, smallH, func() {
				w.prefs.forget(key, h)
				offer()
			}).WithTabStop(never)).Gap(6).Height(fluidui.Px(suggestionH)).Padding(0, 0, 0, 8).Radius(6).NoShrink()
			if h == w.suggested {
				r = r.Background(fluidui.Solid(w.pal.hover))
			}
			r = w.pressable(r, h, h == w.suggested, func() { pick(h) })
			r.Children[0] = r.Children[0].WithTabStop(never) // the arrow keys choose
			rows = append(rows, r)
		}
		w.showSuggestions(id, rows)
	}
	field := fluidui.NewInput(fluidui.InputProps{Placeholder: placeholder, OnChange: func(s string) {
		value.Set(s)
		w.suggested = ""
		changed(s)
		w.post(offer)
	}}).ID(id).BindValue(value).Height(fluidui.Px(controlH)).AccessibleName(placeholder)
	events := field.Widget.OnEvent
	field.Widget.OnEvent = func(e fluidui.Event) {
		events(e)
		if e.Type != fluidui.Blur {
			return
		}
		w.post(func() {
			switch focused := w.ui.Focused(); {
			case focused == id: // back after a redraw
			case focused != "" && w.dialogOf(focused) == suggestionsID:
				_ = w.ui.Focus(id) // pressing a suggestion does not leave the field
			default:
				w.prefs.remember(key, value.Get())
				w.hideSuggestions()
			}
		})
	}
	field.Widget.OnKey = func(k fluidui.Key, mods fluidui.Modifiers) bool {
		found := matches()
		at := slices.Index(found, w.suggested)
		switch k {
		case fluidui.KeyDown, fluidui.KeyUp:
			if len(found) == 0 {
				return false
			}
			if k == fluidui.KeyDown {
				at = (at + 1) % len(found)
			} else {
				at = (max(at, 0) + len(found) - 1) % len(found)
			}
			w.suggested = found[at]
			w.post(offer)
		case fluidui.KeyEnter:
			if at >= 0 {
				w.post(func() { pick(found[at]) })
				return true
			}
			w.prefs.remember(key, value.Get())
			w.post(w.hideSuggestions)
		case fluidui.KeyEscape:
			if w.isOpen(suggestionsID) {
				w.post(w.hideSuggestions)
				return true
			}
			if w.dialogOf(id) != dialogsID {
				return false // closes the dialog
			}
			w.post(w.ui.Blur)
		default:
			return false
		}
		return true
	}
	return field
}

// clearable puts a button in a search field that empties it, while there is something in it.
func (w *win) clearable(field fluidui.Element, value *fluidui.Property[string], changed func(string)) fluidui.Element {
	id := field.Widget.ID
	filled := fluidui.Computed(value, func(s string) bool { return s != "" })
	return fluidui.NewInputGroup(field, fluidui.NewInputGroupAddon(fluidui.InputGroupAddonOptions{Align: fluidui.InputGroupInlineEnd},
		iconButton("Clear search", lucide.X, 20, func() {
			_ = w.ui.Focus(id) // first, as only a field that is left takes the new text at once
			w.setField(id, value, "")
			changed("")
		}).ID(id+"-clear"),
	).BindVisible(filled))
}

func (w *win) hideSuggestions() {
	w.suggested = ""
	w.close(suggestionsID)
}

// showSuggestions shows rows at a field. Not in a popover, as those close when the focus is outside them.
func (w *win) showSuggestions(field string, rows []fluidui.Element) {
	at, ok := w.ui.Bounds(field)
	if !ok {
		return
	}
	height := float64(len(rows)*suggestionH + 10)
	y := at.Y + at.H + 4
	if y+height > w.ui.Viewport.H {
		y = at.Y - height - 4
	}
	parent := w.dialogOf(field)
	layer := parent
	if _, popover := w.ui.Bounds(parent + bodySuffix); popover { // which stacks its own children
		layer += bodySuffix
	}
	in, _ := w.ui.Bounds(layer)
	list := stack(rows...).Absolute(fluidui.Px(y-in.Y), fluidui.Length{}, fluidui.Length{}, fluidui.Px(at.X-in.X)).
		Width(fluidui.Px(max(at.W, 260))).Height(fluidui.Px(height)).Padding(4).Radius(8).
		Background(fluidui.Solid(w.pal.surface)).Border(1, fluidui.Solid(w.pal.strong)).ID(suggestionsID + bodySuffix)
	// A dialog places only the children of its children. No height, as it would grow the dialog
	over := fluidui.FlexColumn(list).Absolute(fluidui.Px(0), fluidui.Length{}, fluidui.Length{}, fluidui.Px(0)).
		Height(fluidui.Px(0)).ID(suggestionsID)
	if err := w.ui.AddChildTree(layer, over); err != nil {
		slog.Error("[UI] Could not show the suggestions", "field", field, "error", err)
		return
	}
	w.dialogs[suggestionsID] = &openDialog{id: suggestionsID, parent: parent, field: field}
	w.view.Invalidate()
}

// never is the WithTabStop of what the Tab key skips, as other keys do the same.
func never() bool { return false }

// pressable makes a container one button, which is its first child. Controls inside it still work on their own.
func (w *win) pressable(e fluidui.Element, name string, on bool, do func()) fluidui.Element {
	area := &pressArea{w: w, on: on, do: do, cursor: fluidui.CursorPointer}
	if e.Widget != nil {
		area.radius = e.Widget.ImageRadius
	}
	under := fluidui.NewCustomElement(area, fluidui.CustomElementOptions{
		Focusable: true, Accessibility: &fluidui.AccessibilityOptions{Role: fluidui.AccessibilityButton, Label: &name},
	}).Absolute(fluidui.Px(0), fluidui.Px(0), fluidui.Px(0), fluidui.Px(0))
	under.Widget.CursorOverride = &area.cursor
	e.Children = append([]fluidui.Element{under}, e.Children...)
	return e
}

type pressArea struct {
	w      *win
	on     bool
	do     func()
	radius float64
	cursor fluidui.Cursor
}

func (a *pressArea) Measure(fluidui.ElementConstraints) fluidui.ElementSize {
	return fluidui.ElementSize{}
}
func (a *pressArea) Layout(fluidui.ElementSize) {}

func (a *pressArea) Paint(r *fluidui.Renderer, c fluidui.CustomPaintContext) {
	if c.State.Hovered && !a.on {
		r.Fill(c.Bounds, a.radius, fade(a.w.pal.active, .5))
	}
	if c.State.Focused {
		r.Border(c.Bounds, a.radius, 2, a.w.pal.accent)
	}
}

func (a *pressArea) HandleEvent(_ fluidui.CustomElementContext, e fluidui.CustomElementEvent) bool {
	pressed := e.Kind == fluidui.CustomKeyDown && e.Modifiers == (fluidui.Modifiers{}) && (e.Key == fluidui.KeyEnter || e.Key == fluidui.KeySpace)
	if p := e.Pointer; e.Kind == fluidui.CustomPointer && p.Phase == fluidui.PointerRelease {
		pressed = p.Bounds.Contains(p.X, p.Y)
	}
	if pressed {
		a.w.post(a.do) // not now: it may remove this element
	}
	return pressed
}

func (a *pressArea) Accessibility() fluidui.CustomAccessibility {
	state := fluidui.CustomAccessibility{Actions: fluidui.AccessibilityActivate, Pressed: fluidui.AccessibilityFalse}
	if a.on {
		state.Pressed = fluidui.AccessibilityTrue
	}
	return state
}

func (a *pressArea) PerformAccessibilityAction(fluidui.CustomElementContext, fluidui.AccessibilityAction) bool {
	a.w.post(a.do)
	return true
}
