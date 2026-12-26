package ui

import (
	"cmp"
	"fmt"
	"log/slog"
	"maps"
	"strconv"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
	"github.com/wailsapp/wails/v3/pkg/fluidui/window"
)

const (
	textSmall  = 11.0
	textBody   = 13.0
	textTitle  = 16.0
	controlH   = 32.0
	smallH     = 26.0
	zoomKey    = "kermitt:zoom-level"
	zoomMin    = 0.8
	zoomMax    = 1.3
	menuID     = "menu"
	copiedTime = 1500 * time.Millisecond // how long a toast says that something was copied
	dialogsID  = "dialogs"

	bodySuffix   = ":body"
	anchorSuffix = ":anchor"
)

// win is one window. Everything in it belongs to the UI thread; other goroutines use post.
type win struct {
	*App
	ui         *fluidui.UI
	view       *window.View
	pal        palette
	systemDark bool
	renderer   *fluidui.Renderer // known after the first frame
	cuts       map[cutKey]string // see ellipsis

	regions map[string]func() fluidui.Element
	dirty   map[string]bool
	events  []func(name string, data any)
	closers []func()
	toaster *fluidui.Toaster
	icon    *fluidui.Bitmap

	menuOptions []fluidui.SelectOption
	menuActions map[string]func()
	dialogs     map[string]*openDialog
	suggested   string // the row that the arrow keys chose in the open suggestions
}

// content builds a window. build returns what it shows and may add regions, event handlers and closers.
func (a *App) content(build func(w *win) fluidui.Element) application.Content {
	return window.Retained(func() (*window.View, error) {
		w := newWin(a)
		if err := w.mount(build(w)); err != nil {
			return nil, err
		}
		return w.view, nil
	})
}

func newWin(a *App) *win {
	w := &win{
		App: a, ui: fluidui.NewUI(), systemDark: true,
		regions: map[string]func() fluidui.Element{}, dirty: map[string]bool{}, dialogs: map[string]*openDialog{},
		cuts: map[cutKey]string{},
	}
	w.pal = a.prefs.palette(w.systemDark)
	w.view = &window.View{UI: w.ui, Theme: w.pal.theme(), Update: func() bool { return false }}
	w.view.NextUpdate = noPolling
	w.view.MonoFontData = a.prefs.logFontData()
	w.view.OnSystemPreferences = func(p fluidui.SystemPreferences) {
		if w.systemDark != p.Dark {
			w.systemDark = p.Dark
			w.restyle()
		}
	}
	w.closers = append(w.closers,
		a.prefs.watch(func(key string) { w.post(func() { w.preferenceChanged(key) }) }),
		a.listen(func(name string, data any) {
			w.post(func() {
				for _, on := range w.events {
					on(name, data)
				}
			})
		}))
	w.view.Close = func() {
		for _, c := range w.closers {
			c()
		}
	}
	return w
}

func (w *win) mount(root fluidui.Element) error {
	menu := fluidui.NewContextMenu(fluidui.ContextMenuProps{OnAction: w.runMenu}).ID(menuID).Width(fluidui.Px(1)).Height(fluidui.Px(1))
	menu.Widget.OptionsAt = func(float64, float64) []fluidui.SelectOption { return w.menuOptions }
	err := w.ui.AddTree(fluidui.FlexColumn(
		root,
		fluidui.FlexColumn(menu).Absolute(fluidui.Px(0), fluidui.Length{}, fluidui.Length{}, fluidui.Px(0)),
		fluidui.NewCustomElement(&zoomer{w}, fluidui.CustomElementOptions{}).Absolute(fluidui.Px(0), fluidui.Length{}, fluidui.Length{}, fluidui.Px(0)),
		fluidui.FlexColumn().ID(dialogsID),
		fluidui.NewToaster(fluidui.ToasterOptions{}).Into(&w.toaster),
	).ID("root").Fill().Background(fluidui.Solid(fluidui.ColorBackground)))
	if err != nil {
		return fmt.Errorf("build window: %w", err)
	}
	return w.ui.SetTextScale(w.prefs.zoom())
}

// post runs fn on the UI thread.
func (w *win) post(fn func()) { w.ui.Post(fn) }

// async runs work on a goroutine of its own and gives the result to done on the UI thread.
func async[T any](w *win, work func() (T, error), done func(T, error)) {
	go func() {
		v, err := work()
		w.post(func() { done(v, err) })
	}()
}

func (w *win) preferenceChanged(key string) {
	switch key {
	case themeModeKey, themePresetKey, themeContrastKey:
		w.restyle()
	case zoomKey:
		w.applyZoom()
	}
}

func (w *win) restyle() {
	w.pal = w.prefs.palette(w.systemDark)
	w.view.ShowTheme(w.pal.theme())
	for id := range w.regions {
		w.redraw(id)
	}
}

// scale is how many pixels of the screen a point has.
func (w *win) scale() float64 {
	if w.renderer == nil {
		return 1
	}
	return w.renderer.Scale()
}

func (p *prefs) zoom() float64 { return p.number(zoomKey, zoomMin, zoomMax, 1) }

// zoomBy changes the zoom by a number of steps; 0 sets it back to 100%.
func (p *prefs) zoomBy(steps float64) {
	level := 1.0
	if steps != 0 {
		percent := float64(int(p.zoom()*100 + steps*5 + .5))
		level = min(zoomMax, max(zoomMin, percent/100))
	}
	p.setNumber(zoomKey, level)
}

func (w *win) applyZoom() {
	if err := w.ui.SetTextScale(w.prefs.zoom()); err != nil {
		slog.Warn("[UI] Could not zoom", "error", err)
	}
	if w.renderer != nil {
		_ = w.renderer.SetTextScale(w.prefs.zoom())
	}
	w.view.Invalidate()
}

// zoomer gives the renderer the zoom: a View has no other way to reach it.
type zoomer struct{ w *win }

func (z *zoomer) Measure(fluidui.ElementConstraints) fluidui.ElementSize {
	return fluidui.ElementSize{Width: 1, Height: 1}
}
func (z *zoomer) Layout(fluidui.ElementSize) {}
func (z *zoomer) Paint(r *fluidui.Renderer, _ fluidui.CustomPaintContext) {
	if z.w.renderer != r {
		z.w.renderer = r
		if r.TextScale() != z.w.prefs.zoom() {
			z.w.post(z.w.applyZoom)
		}
	}
}

// region is a part of the window that redraw builds anew.
func (w *win) region(id string, build func() fluidui.Element) fluidui.Element {
	w.regions[id] = build
	return fluidui.FlexColumn(build().ID(id + bodySuffix)).ID(id)
}

// redraw rebuilds a region soon, and once however often it is asked for.
func (w *win) redraw(ids ...string) {
	if len(w.dirty) == 0 {
		w.post(w.redrawDirty)
	}
	for _, id := range ids {
		w.dirty[id] = true
	}
}

// isIn is whether an element is inside one of these regions.
func (w *win) isIn(id string, regions map[string]bool) bool {
	for v, ok := w.ui.Lookup(id); ok; v, ok = w.ui.Lookup(v.Parent) {
		if regions[v.Parent] {
			return true
		}
	}
	return false
}

func (w *win) redrawDirty() {
	dirty := w.dirty
	w.dirty = map[string]bool{}
	for id := range dirty {
		if _, ok := w.ui.Lookup(id); !ok || w.isIn(id, dirty) { // the region around it builds it too
			continue
		}
		focused := w.ui.Focused()
		anchor, caret, typing := w.ui.Selection(focused)
		body := w.regions[id]().ID(id + bodySuffix)
		if err := w.ui.RemoveTree(id + bodySuffix); err != nil {
			slog.Error("[UI] Could not redraw", "region", id, "error", err)
			continue
		}
		if err := w.ui.AddChildTree(id, body); err != nil {
			slog.Error("[UI] Could not redraw", "region", id, "error", err)
		}
		if focused != "" && w.ui.Focused() != focused {
			w.ui.RestoreFocus(focused)
			if typing {
				_ = w.ui.SetSelection(focused, anchor, caret)
			}
		}
	}
	// What is off screen is forgotten, along with the data it shows, such as the values of a Secret
	maps.DeleteFunc(w.regions, func(id string, _ func() fluidui.Element) bool {
		_, ok := w.ui.Lookup(id)
		return !ok
	})
	w.view.Invalidate()
}

// scroll is a scroll area that keeps its position when its region is redrawn.
func (w *win) scroll(id string, children ...fluidui.Element) fluidui.Element {
	area := fluidui.NewScrollArea(fluidui.ScrollAreaProps{}, children...).ID(id)
	if at, err := w.ui.ScrollState(id); err == nil {
		area = area.Offset(at.Offset)
	}
	return stack(area.Grow(1).MinHeight(fluidui.Px(0)).Fluid()) // a region gives its own ID to what it gets
}

func (w *win) toast(message string) { w.toastFor(message, 5*time.Second) }

func (w *win) toastFor(message string, duration time.Duration) {
	if _, err := w.toaster.Add(fluidui.ToastOptions{Title: message, Duration: duration}); err != nil {
		slog.Warn("[UI] Could not show a message", "message", message, "error", err)
	}
	w.view.Invalidate()
}

// copy puts text on the clipboard. said is the toast; empty for none.
func (w *win) copy(text, said string) {
	async(w, func() (struct{}, error) { return struct{}{}, w.Bridge.CopyToClipboard(text) }, func(_ struct{}, err error) {
		if err != nil {
			w.toast("Could not copy: " + errorText(err))
		} else if said != "" {
			w.toastFor(said, copiedTime)
		}
	})
}

// ---- Dialogs ----

// openDialog is a dialog or a popover on screen.
type openDialog struct {
	id     string
	parent string // what it is in
	field  string // of the suggestions: whose they are
	closed func()
	back   func() bool // see dialog
}

type dialog struct {
	id, title, description string
	parent                 string      // the dialog that it opens over, if any
	width, height          float64     // no height: as high as its content
	footer                 string      // the ID of the child that stays below the content
	focus                  string      // what gets the focus; the first control by default
	bare                   bool        // the content shows the title and closes the dialog itself
	stayOpen               bool        // a click beside it does not close it, as that would lose what was typed
	closed                 func()      // runs when it goes away, however that happens
	back                   func() bool // goes back a step instead of closing, if it returns true
}

func (w *win) open(d dialog, children ...fluidui.Element) {
	props := fluidui.DialogProps{
		Title: d.title, Description: d.description, OnOpenChange: w.closing(d.id),
		Options: fluidui.DialogOptions{FooterID: d.footer, StayOpen: d.stayOpen},
	}
	if d.bare {
		props.Title, props.HideClose = "", true
	}
	for i, c := range children {
		if c.Widget.FontFamily == "" {
			children[i] = c.WithFontFamily(fluidui.SansFont) // the dialog's own font is for its title
		}
	}
	e := fluidui.NewDialog(props, children...).WithFontFamily(fontFor(d.title + " " + d.description)).Width(fluidui.Px(d.width)).MaxWidth(fluidui.Percent(94))
	if d.bare {
		e = e.AccessibleName(d.title)
	}
	if d.height > 0 {
		e = e.Height(fluidui.Px(d.height)).MaxHeight(fluidui.Percent(90))
	}
	w.show(cmp.Or(d.parent, dialogsID), d.id, e, d.focus, d.closed)
	if o := w.dialogs[d.id]; o != nil {
		o.back = d.back
	}
}

// openPopover shows a panel under a control, or closes it if it is open.
func (w *win) openPopover(id, anchor string, width float64, focus string, children ...fluidui.Element) {
	if w.isOpen(id) {
		w.close(id)
		return
	}
	at, ok := w.ui.Bounds(anchor)
	if !ok {
		return
	}
	parent := w.dialogOf(anchor) // a dialog blocks what is outside it
	if in, ok := w.ui.Bounds(parent); ok {
		at.X, at.Y = at.X-in.X, at.Y-in.Y
	}
	// A popover closes when its anchor goes away, even if only for a redraw, so it gets one of its own
	place := fluidui.FlexColumn().Absolute(fluidui.Px(at.Y), fluidui.Length{}, fluidui.Length{}, fluidui.Px(at.X)).
		Width(fluidui.Px(at.W)).Height(fluidui.Px(at.H)).ID(id + anchorSuffix)
	if err := w.ui.AddChildTree(parent, place); err != nil {
		slog.Error("[UI] Could not place a popover", "popover", id, "error", err)
		return
	}
	e := fluidui.NewPopover(fluidui.PopoverProps{
		OnOpenChange: w.closing(id),
		Options:      fluidui.PopoverOptions{AnchorID: id + anchorSuffix, Align: fluidui.PopoverStart, CollisionPadding: 8},
	}, stack(children...).Fluid().ID(id+bodySuffix)).Width(fluidui.Px(width))
	w.show(parent, id, e, focus, nil)
}

// dialogOf returns the dialog or popover that a control is in, or else the layer that holds them all.
func (w *win) dialogOf(id string) string {
	for v, ok := w.ui.Lookup(id); ok; v, ok = w.ui.Lookup(v.Parent) {
		if w.isOpen(v.Parent) {
			return v.Parent
		}
	}
	return dialogsID
}

func (w *win) show(parent, id string, e fluidui.Element, focus string, closed func()) {
	w.close(id)
	if err := w.ui.AddChildTree(parent, e.ID(id)); err != nil {
		slog.Error("[UI] Could not build a dialog", "dialog", id, "error", err)
		return
	}
	w.dialogs[id] = &openDialog{id: id, parent: parent, closed: closed}
	if err := w.ui.OpenOverlay(id); err != nil {
		// Such as for a shortcut while another dialog is open, which blocks what is outside it
		slog.Warn("[UI] Could not open a dialog", "dialog", id, "error", err)
		w.close(id)
		return
	}
	if focus != "" {
		_ = w.ui.Focus(focus)
	}
	w.view.Invalidate()
}

// closing removes a dialog after it closed by itself, unless it was opened again since.
func (w *win) closing(id string) func(bool) {
	return func(open bool) {
		d := w.dialogs[id]
		if open || d == nil {
			return
		}
		// Escape reaches a dialog before the field in it, so what is open inside closes here
		if s := w.dialogs[suggestionsID]; s != nil && s.parent == id {
			w.close(suggestionsID)
			_ = w.ui.OpenOverlay(id)
			_ = w.ui.Focus(s.field)
		} else if d.back != nil && d.back() {
			_ = w.ui.OpenOverlay(id)
		} else {
			w.post(func() {
				if w.dialogs[id] == d {
					w.close(id)
				}
			})
		}
	}
}

func (w *win) isOpen(id string) bool { return w.dialogs[id] != nil }

// stillOpen returns a check whether the dialog that is open now still is, and not a later one with the same ID.
func (w *win) stillOpen(id string) func() bool {
	d := w.dialogs[id]
	return func() bool { return d != nil && w.dialogs[id] == d }
}

func (w *win) close(id string) {
	d := w.dialogs[id]
	if d == nil {
		return
	}
	for _, inside := range w.dialogs {
		if inside.parent == id {
			w.close(inside.id)
		}
	}
	delete(w.dialogs, id)
	if id == suggestionsID {
		w.suggested = "" // or Enter would still pick it
	}
	_ = w.ui.CloseOverlay(id)              // gives the focus back
	_ = w.ui.RemoveTree(id + anchorSuffix) // only popovers have one
	if err := w.ui.RemoveTree(id); err != nil {
		slog.Error("[UI] Could not close a dialog", "dialog", id, "error", err)
	}
	if d.closed != nil {
		d.closed()
	}
	w.redraw() // forgets its regions
	w.view.Invalidate()
}

func (w *win) closeAll() {
	for id := range w.dialogs {
		w.close(id)
	}
}

// ---- Menus ----

type menuItem struct {
	icon     lucide.Icon
	label    string
	do       func()
	danger   bool
	disabled bool
	checkbox bool
	checked  bool
	children []menuItem
}

// Items without an action: a line, and a heading.
var menuLine = menuItem{}

func menuHeading(text string) menuItem { return menuItem{label: text} }

// setMenu makes items the menu that opens next.
func (w *win) setMenu(items []menuItem) []fluidui.SelectOption {
	w.menuActions = map[string]func(){}
	w.menuOptions = w.convertMenu(items)
	return w.menuOptions
}

func (w *win) convertMenu(items []menuItem) []fluidui.SelectOption {
	options := make([]fluidui.SelectOption, 0, len(items))
	for i, it := range items {
		o := fluidui.SelectOption{Label: it.label, Disabled: it.disabled, Value: strconv.Itoa(len(w.menuActions)) + "-" + strconv.Itoa(i)}
		o.Icons.Leading = it.icon
		switch {
		case it.label == "":
			o.Kind = fluidui.MenuSeparator
		case len(it.children) > 0:
			w.menuActions[o.Value] = nil
			o.Children = w.convertMenu(it.children)
		case it.do == nil:
			o.Kind = fluidui.MenuLabel
		default:
			w.menuActions[o.Value] = it.do
		}
		if it.checkbox {
			o.Kind, o.Checked = fluidui.MenuCheckbox, it.checked
		}
		if it.danger {
			o.Variant = fluidui.Destructive
		}
		options = append(options, o)
	}
	return options
}

func (w *win) runMenu(value string) {
	if do := w.menuActions[value]; do != nil {
		// After the menu has closed, so that a dialog can give the focus back to what had it before
		w.post(do)
	}
}

func (w *win) openMenu(items []menuItem, x, y float64) {
	w.setMenu(items)
	if err := w.ui.OpenContextMenu(menuID, x, y); err != nil {
		slog.Error("[UI] Could not open a menu", "error", err)
	}
	w.view.Invalidate()
}

// openMenuUnder opens a menu below a control.
func (w *win) openMenuUnder(id string, items []menuItem) {
	b, _ := w.ui.Bounds(id)
	w.openMenu(items, b.X, b.Y+b.H+4)
}

// withMenu gives an element a menu for its right mouse button and the menu key. items gets the point.
func (w *win) withMenu(e fluidui.Element, items func(x, y float64) []menuItem) fluidui.Element {
	// A custom element right inside a context menu gets no size
	menu := fluidui.NewContextMenu(fluidui.ContextMenuProps{OnAction: w.runMenu}, fluidui.FlexColumn(e).Fill())
	menu.Widget.OptionsAt = func(x, y float64) []fluidui.SelectOption { return w.setMenu(items(x, y)) }
	return menu
}
