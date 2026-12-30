package ui

import (
	"fmt"
	"image/color"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/teeaa/wails-shared/menus"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
)

const densityKey = "kermitt_table_density"

func (p *prefs) compact() bool { return p.choice(densityKey, "comfortable", "compact") == "compact" }

const (
	menuColumnWidth = 44.0
	doubleClick     = 400 * time.Millisecond
)

// cellLook is how a cell looks, where it is not plain text.
type cellLook struct {
	tone  statusTone // draws the text as a status
	ink   color.NRGBA
	bold  bool
	mono  bool
	after string // more text after it, in the usual colour
	hint  string
}

// font is what the text of a cell is drawn in. A name is the text of the column that can't be hidden.
func (l cellLook) font(name bool) (family fluidui.FontFamily, weight int) {
	family, weight = fluidui.SansFont, 400
	if l.mono || name {
		family = fluidui.MonospaceFont
	}
	if l.bold {
		weight = 500
	}
	return family, weight
}

// rowButton is a button in a cell.
type rowButton struct {
	icon     lucide.Icon
	name     string
	do       func()
	disabled bool
	danger   bool
}

// table shows rows of T and draws only those in view. A double click or Enter opens a row, and a right
// click or the button at its end opens its menu.
type table[T any] struct {
	w       *win
	label   string
	cols    *tableColumns[T]
	key     func(T) string
	name    func(T) string
	look    func(column string, item T) cellLook
	buttons func(column string, item T) []rowButton
	open    func(T)
	inspect func(T) // the I key; nil does what open does
	menu    func(T) []menuItem
	// openOnClick opens a row on a single click, and lets several be selected.
	openOnClick bool
	selected    map[string]bool
	onSelect    func()
	sorted      func() // told when the user changed the order

	items      []T
	focus      int
	anchor     string // the key of the row where a Shift click selects from
	bounds     fluidui.Rect
	x, y       scroller
	hover      part
	pressed    part
	mods       fluidui.Modifiers // of the press, as the release comes without any
	pressedAt  time.Time
	doubled    bool
	resizing   int
	resizeFrom float64
	hint       hint
	cursor     fluidui.Cursor
	focused    bool
}

// part is something in the table that the pointer can be on.
type part struct {
	kind   partKind
	row    int
	column int
	button int
}

type partKind int

const (
	partNone partKind = iota
	partHeader
	partDivider
	partRow
	partName
	partCopy
	partButton
	partMenu
	partBarX
	partBarY
)

func (t *table[T]) id() string { return "table" }

func (t *table[T]) element() fluidui.Element {
	t.focus, t.anchor, t.resizing = -1, "", -1
	if t.selected == nil {
		t.selected = map[string]bool{}
	}
	e := fluidui.NewCustomElement(t, fluidui.CustomElementOptions{Focusable: true, Accessibility: &fluidui.AccessibilityOptions{
		Role: fluidui.AccessibilityTable, Label: &t.label, Children: t,
	}}).ID(t.id()).Fill()
	e.Widget.CursorOverride = &t.cursor
	return menus.Context(e, t.menuAt).Fill()
}

// setItems replaces the rows and keeps the focus on the row that had it.
func (t *table[T]) setItems(items []T) {
	focused := ""
	if t.focus >= 0 && t.focus < len(t.items) {
		focused = t.key(t.items[t.focus])
	}
	t.items = items
	t.focus = slices.IndexFunc(items, func(it T) bool { return focused != "" && t.key(it) == focused })
	t.w.view.Invalidate()
}

func (t *table[T]) zoom() float64 { return t.w.ui.TextScale() }

func (t *table[T]) sizes() (header, row, pad, size float64) {
	z := t.zoom()
	if t.w.prefs.compact() {
		return 28 * z, 29 * z, 10 * z, 12
	}
	return 32 * z, 41 * z, 16 * z, textBody
}

func (t *table[T]) Measure(c fluidui.ElementConstraints) fluidui.ElementSize {
	return fluidui.ElementSize{Width: 200, Height: 120}
}

func (t *table[T]) Layout(size fluidui.ElementSize) {
	header, row, _, _ := t.sizes()
	width := menuColumnWidth
	for _, c := range t.cols.visible() {
		width += t.cols.width(c)
	}
	t.x.Resize(width*t.zoom(), size.Width)
	t.y.Resize(float64(len(t.items))*row, size.Height-header)
}

// ---- Drawing ----

func (t *table[T]) Paint(r *fluidui.Renderer, c fluidui.CustomPaintContext) {
	t.bounds, t.focused = c.Bounds, c.State.Focused
	p, z, b := t.w.pal, t.zoom(), c.Bounds
	header, rowH, pad, size := t.sizes()
	visible := t.cols.visible()
	body := fluidui.Rect{X: b.X, Y: b.Y + header, W: b.W, H: b.H - header}
	menuX := b.X + b.W - menuColumnWidth*z
	if end := b.X + t.x.Content - t.x.Offset - menuColumnWidth*z; end < menuX {
		menuX = end
	}

	r.Clip(body, 0, func() {
		first := int(t.y.Offset / rowH)
		for i := first; i < len(t.items) && float64(i)*rowH < t.y.Offset+body.H; i++ {
			line := fluidui.Rect{X: b.X, Y: body.Y + float64(i)*rowH - t.y.Offset, W: b.W, H: rowH}
			t.paintRow(r, i, line, menuX, visible, pad, size)
		}
	})

	r.Fill(fluidui.Rect{X: b.X, Y: b.Y, W: b.W, H: header}, 0, p.surface)
	r.Fill(fluidui.Rect{X: b.X, Y: b.Y + header - 1, W: b.W, H: 1}, 0, p.line)
	r.Clip(fluidui.Rect{X: b.X, Y: b.Y, W: menuX - b.X, H: header}, 0, func() {
		x := b.X - t.x.Offset
		for i, col := range visible {
			w := t.cols.width(col) * z
			t.paintHeading(r, i, col, fluidui.Rect{X: x, Y: b.Y, W: w, H: header}, pad)
			x += w
		}
	})
	t.y.paint(r, body, false, p.strong)
	t.x.paint(r, b, true, p.strong)
	t.hint.paint(r, b, p)
}

func (t *table[T]) paintHeading(r *fluidui.Renderer, i int, col column[T], b fluidui.Rect, pad float64) {
	p, z := t.w.pal, t.zoom()
	ink := p.muted
	sorted := t.cols.sortKey == col.key
	if sorted || t.resizing == i || t.hover == (part{kind: partHeader, column: i}) && !col.unsortable {
		ink = p.text
	}
	inner := fluidui.Rect{X: b.X + pad, Y: b.Y, W: b.W - 2*pad, H: b.H}
	arrow := 0.
	if sorted {
		arrow = 18 * z
	}
	label := t.w.ellipsis(r, fluidui.SansFont, col.label, textSmall, 500, inner.W-arrow)
	w, _ := r.Measure(label, textSmall, 500)
	x := inner.X + aligned(col.align, inner.W-w-arrow)
	r.Text(fluidui.Rect{X: x, Y: b.Y, W: w + 2, H: b.H}, label, textSmall, 500, ink, false)
	if sorted {
		glyph := lucide.ChevronUp
		if t.cols.desc {
			glyph = lucide.ChevronDown
		}
		_ = r.DrawIcon(fluidui.Rect{X: x + w + 4*z, Y: b.Y + (b.H-14*z)/2, W: 14 * z, H: 14 * z}, glyph, fluidui.IconOptions{Color: p.accent})
	}
	divider := fluidui.Rect{X: b.X + b.W - 1, Y: b.Y + (b.H-14*z)/2, W: 1, H: 14 * z}
	divInk := p.strong
	if t.resizing == i || t.hover == (part{kind: partDivider, column: i}) {
		divider, divInk = fluidui.Rect{X: b.X + b.W - 2, Y: b.Y, W: 2, H: b.H}, p.accent
	}
	r.Fill(divider, 0, divInk)
}

func aligned(a fluidui.TextAlign, free float64) float64 {
	switch a {
	case fluidui.TextAlignCenter:
		return math.Max(0, free/2)
	case fluidui.TextAlignEnd:
		return math.Max(0, free)
	}
	return 0
}

func (t *table[T]) paintRow(r *fluidui.Renderer, i int, b fluidui.Rect, menuX float64, visible []column[T], pad, size float64) {
	p, z, item := t.w.pal, t.zoom(), t.items[i]
	hovered := t.hover.row == i && t.hover.kind >= partRow && t.hover.kind <= partMenu
	background := p.app
	if t.selected[t.key(item)] {
		background = p.tint()
	} else if hovered || t.focus == i {
		background = p.surface
	}
	r.Fill(b, 0, background)
	r.Fill(fluidui.Rect{X: b.X, Y: b.Y + b.H - 1, W: b.W, H: 1}, 0, p.line)

	x := b.X - t.x.Offset
	for ci, col := range visible {
		w := t.cols.width(col) * z
		if x+w > b.X && x < b.X+b.W {
			cell := fluidui.Rect{X: x + pad, Y: b.Y, W: w - 2*pad, H: b.H}
			r.Clip(fluidui.Rect{X: x, Y: b.Y, W: w, H: b.H}, 0, func() { t.paintCell(r, i, ci, col, item, cell, size, hovered) })
		}
		x += w
	}

	// Stays in view when the table is wider than the window
	r.Fill(fluidui.Rect{X: menuX, Y: b.Y, W: menuColumnWidth * z, H: b.H - 1}, 0, background)
	t.paintButton(r, t.menuButton(b, menuX), rowButton{icon: lucide.Ellipsis}, t.hover == part{kind: partMenu, row: i})
	if t.focused && t.focus == i {
		r.Border(b.Inset(1), 4, 2, p.accent)
	}
}

func (t *table[T]) menuButton(line fluidui.Rect, menuX float64) fluidui.Rect {
	s := smallH * t.zoom()
	return fluidui.Rect{X: menuX + (menuColumnWidth*t.zoom()-s)/2, Y: line.Y + (line.H-s)/2, W: s, H: s}
}

// buttonAt is where the nth button of a cell is.
func (t *table[T]) buttonAt(cell fluidui.Rect, n int) fluidui.Rect {
	s := smallH * t.zoom()
	return fluidui.Rect{X: cell.X - 6*t.zoom() + float64(n)*(s+2), Y: cell.Y + (cell.H-s)/2, W: s, H: s}
}

func (t *table[T]) paintButton(r *fluidui.Renderer, b fluidui.Rect, btn rowButton, hovered bool) {
	p, z := t.w.pal, t.zoom()
	ink := p.muted
	if hovered && !btn.disabled {
		r.Fill(b, 6, p.hover)
		ink = p.text
		if btn.danger {
			ink = p.rose
		}
	}
	if btn.disabled {
		ink = fade(ink, .5)
	}
	s := 16 * z
	_ = r.DrawIcon(fluidui.Rect{X: b.X + (b.W-s)/2, Y: b.Y + (b.H-s)/2, W: s, H: s}, btn.icon, fluidui.IconOptions{Color: ink})
}

func (t *table[T]) cellLook(col column[T], item T) cellLook {
	var look cellLook
	if t.look != nil {
		look = t.look(col.key, item)
	}
	if look.ink == (color.NRGBA{}) {
		look.ink = t.w.pal.muted
	}
	return look
}

func (t *table[T]) paintCell(r *fluidui.Renderer, i, ci int, col column[T], item T, b fluidui.Rect, size float64, hovered bool) {
	if t.buttons != nil {
		if all := t.buttons(col.key, item); all != nil {
			for n, btn := range all {
				t.paintButton(r, t.buttonAt(b, n), btn, t.hover == part{partButton, i, ci, n})
			}
			return
		}
	}
	look, label := t.cellLook(col, item), col.text(item)
	if label == "" {
		label = "–"
	}
	if look.tone != toneNone {
		t.w.paintBadge(r, b, look.tone, label, size)
		return
	}
	family, weight := look.font(col.required)
	width := b.W
	if col.required {
		look.ink = t.w.pal.text
		if hovered || t.focus == i {
			width -= t.copyWidth()
		}
	}
	r.WithFontFamily(family, func() {
		label = t.w.ellipsis(r, family, label, size, weight, width)
		w, _ := r.Measure(label, size, weight)
		at := fluidui.Rect{X: b.X + aligned(col.align, b.W-w), Y: b.Y, W: w + 2, H: b.H}
		r.Text(at, label, size, weight, look.ink, false)
		if look.after != "" {
			at.X, at.W = at.X+w, b.W-w
			r.Text(at, t.w.ellipsis(r, family, look.after, size, 400, at.W), size, 400, t.w.pal.muted, false)
		}
		if col.required {
			if t.hover == (part{kind: partName, row: i, column: ci}) && !t.openOnClick {
				r.Fill(fluidui.Rect{X: b.X, Y: b.Y + b.H/2 + size*t.zoom()*.6, W: w, H: 1}, 0, look.ink)
			}
			if hovered || t.focus == i {
				s := 20 * t.zoom()
				copyAt := fluidui.Rect{X: b.X + w + 4, Y: b.Y + (b.H-s)/2, W: s, H: s}
				t.paintButton(r, copyAt, rowButton{icon: lucide.Copy}, t.hover == part{kind: partCopy, row: i, column: ci})
			}
		}
	})
}

func (t *table[T]) copyWidth() float64 { return 26 * t.zoom() }

// ---- Pointer ----

// at finds what is under a point, in the table's own coordinates, and where that is.
func (t *table[T]) at(x, y float64) (part, fluidui.Rect) {
	z := t.zoom()
	header, rowH, pad, size := t.sizes()
	w, h := t.bounds.W, t.bounds.H
	if x < 0 || y < 0 || x > w || y > h {
		return part{}, fluidui.Rect{}
	}
	if t.x.Limit() > 0 && y > h-barWidth {
		return part{kind: partBarX}, fluidui.Rect{}
	}
	if t.y.Limit() > 0 && x > w-barWidth && y > header {
		return part{kind: partBarY}, fluidui.Rect{}
	}
	visible := t.cols.visible()
	left := -t.x.Offset
	if y < header {
		for i, col := range visible {
			right := left + t.cols.width(col)*z
			if math.Abs(x-right) <= 6 {
				return part{kind: partDivider, column: i}, fluidui.Rect{X: right - 6, W: 12, H: header}
			}
			if x >= left && x < right {
				return part{kind: partHeader, column: i}, fluidui.Rect{X: left, W: right - left, H: header}
			}
			left = right
		}
		return part{}, fluidui.Rect{}
	}
	i := int((y - header + t.y.Offset) / rowH)
	if i < 0 || i >= len(t.items) {
		return part{}, fluidui.Rect{}
	}
	line := fluidui.Rect{Y: header + float64(i)*rowH - t.y.Offset, W: w, H: rowH}
	menuX := math.Min(w, t.x.Content-t.x.Offset) - menuColumnWidth*z
	if x >= menuX {
		if b := t.menuButton(line, menuX); b.Contains(x, y) {
			return part{kind: partMenu, row: i}, b
		}
		return part{kind: partRow, row: i, column: -1}, line
	}
	for ci, col := range visible {
		right := left + t.cols.width(col)*z
		if x < left || x >= right {
			left = right
			continue
		}
		cell := fluidui.Rect{X: left + pad, Y: line.Y, W: right - left - 2*pad, H: rowH}
		if t.buttons != nil {
			for n := range t.buttons(col.key, t.items[i]) {
				if b := t.buttonAt(cell, n); b.Contains(x, y) {
					return part{partButton, i, ci, n}, b
				}
			}
		}
		if col.required && t.w.renderer != nil {
			end := cell.X + t.nameWidth(col, t.items[i], size, cell.W-t.copyWidth())
			if x >= cell.X && x < end {
				return part{kind: partName, row: i, column: ci}, cell
			}
			if x >= end+4 && x < end+4+20*z {
				return part{kind: partCopy, row: i, column: ci}, fluidui.Rect{X: end + 4, Y: cell.Y + 10, W: 20 * z, H: rowH - 20}
			}
		}
		return part{kind: partRow, row: i, column: ci}, cell
	}
	return part{kind: partRow, row: i, column: -1}, line
}

func (t *table[T]) nameWidth(col column[T], item T, size, limit float64) (w float64) {
	t.w.renderer.WithFontFamily(fluidui.MonospaceFont, func() { w, _ = t.w.renderer.Measure(col.text(item), size, 400) })
	return math.Min(w, limit)
}

// hintFor is what the pointer on a part should explain.
func (t *table[T]) hintFor(p part) string {
	visible := t.cols.visible()
	switch p.kind {
	case partDivider:
		return "Drag to resize. Double-click to fit the content."
	case partMenu:
		return "More actions"
	case partCopy:
		return "Copy name"
	case partButton:
		return t.buttons(visible[p.column].key, t.items[p.row])[p.button].name
	case partRow, partName:
		if p.column < 0 {
			return ""
		}
		col, item := visible[p.column], t.items[p.row]
		look := t.cellLook(col, item)
		if look.hint != "" {
			return look.hint
		}
		if t.w.renderer != nil { // the text in full if paintCell cuts it
			_, _, pad, size := t.sizes()
			label, room := col.text(item), t.cols.width(col)*t.zoom()-2*pad
			family, weight := look.font(col.required)
			if look.tone != toneNone {
				family, weight = fluidui.SansFont, 500
				room -= t.w.pal.badgeExtra(look.tone) * t.zoom()
			} else if col.required {
				room -= t.copyWidth()
			}
			var w float64
			t.w.renderer.WithFontFamily(family, func() { w, _ = t.w.renderer.Measure(label, size, weight) })
			if w > room+.5 { // as ellipsis does
				return label
			}
		}
	}
	return ""
}

func (t *table[T]) HandleEvent(ctx fluidui.CustomElementContext, e fluidui.CustomElementEvent) bool {
	x, y := e.Pointer.X, e.Pointer.Y
	header, _, _, _ := t.sizes()
	switch e.Kind {
	case fluidui.CustomWheel:
		before := [2]float64{t.x.Offset, t.y.Offset}
		t.x.ScrollTo(t.x.Offset + e.DeltaX)
		t.y.ScrollTo(t.y.Offset + e.DeltaY)
		t.hint.over(t.w, "", fluidui.Rect{})
		return before != [2]float64{t.x.Offset, t.y.Offset}
	case fluidui.CustomPointerLeave:
		t.hover = part{}
		t.hint.over(t.w, "", fluidui.Rect{})
	case fluidui.CustomKeyDown:
		return t.keyDown(e.Key, e.Modifiers)
	case fluidui.CustomPointer:
		switch e.Pointer.Phase {
		case fluidui.PointerPress:
			t.mods = e.Modifiers
			t.press(x, y, header)
		case fluidui.PointerMove:
			t.move(x, y, header)
		case fluidui.PointerRelease:
			t.release(x, y)
		case fluidui.PointerCancel:
			t.endDrag()
		}
	}
	return false
}

func (t *table[T]) press(x, y, header float64) {
	p, _ := t.at(x, y)
	now := time.Now()
	t.doubled = p == t.pressed && now.Sub(t.pressedAt) < doubleClick
	t.pressed, t.pressedAt = p, now
	t.hint.over(t.w, "", fluidui.Rect{})
	switch p.kind {
	case partBarX:
		t.x.Press(x)
	case partBarY:
		t.y.Press(y - header)
	case partDivider:
		t.resizing, t.resizeFrom = p.column, x-t.cols.width(t.cols.visible()[p.column])*t.zoom()
	}
}

func (t *table[T]) move(x, y, header float64) {
	switch {
	case t.x.Dragging:
		t.x.Drag(x)
	case t.y.Dragging:
		t.y.Drag(y - header)
	case t.resizing >= 0:
		t.cols.resize(t.cols.visible()[t.resizing], (x-t.resizeFrom)/t.zoom())
	default:
		p, at := t.at(x, y)
		t.hover = p
		t.cursor = fluidui.CursorDefault
		switch p.kind {
		case partHeader:
			if !t.cols.visible()[p.column].unsortable {
				t.cursor = fluidui.CursorPointer
			}
		case partDivider:
			t.cursor = fluidui.CursorEWResize
		case partName, partCopy, partButton, partMenu:
			t.cursor = fluidui.CursorPointer
		case partRow:
			if t.openOnClick {
				t.cursor = fluidui.CursorPointer
			}
		}
		at.X, at.Y = at.X+t.bounds.X, at.Y+t.bounds.Y
		t.hint.over(t.w, t.hintFor(p), at)
	}
}

func (t *table[T]) endDrag() (wasDragging bool) {
	wasDragging = t.x.Dragging || t.y.Dragging || t.resizing >= 0
	if t.resizing >= 0 {
		t.cols.save()
	}
	t.x.Dragging, t.y.Dragging, t.resizing = false, false, -1
	return wasDragging
}

func (t *table[T]) release(x, y float64) {
	visible := t.cols.visible()
	if t.resizing >= 0 && t.doubled {
		t.cols.autoFit(visible[t.resizing], t.items)
	}
	p, at := t.at(x, y)
	if t.endDrag() || p != t.pressed {
		return
	}
	if p.kind >= partRow && p.kind <= partMenu {
		if p.row >= len(t.items) {
			return
		}
		t.focus = p.row
	}
	switch p.kind {
	case partHeader:
		t.cols.sortBy(visible[p.column])
		if t.sorted != nil {
			t.sorted()
		}
	case partMenu:
		t.w.openMenu(t.menuFor(p.row), t.bounds.X+at.X, t.bounds.Y+at.Y+at.H+4)
	case partCopy:
		name := t.name(t.items[p.row])
		t.w.copy(name, `Copied "`+name+`"`)
	case partButton:
		if btn := t.buttons(visible[p.column].key, t.items[p.row])[p.button]; !btn.disabled {
			btn.do()
		}
	case partRow, partName:
		t.clickRow(p, t.mods)
	}
}

func (t *table[T]) clickRow(p part, mods fluidui.Modifiers) {
	item := t.items[p.row]
	anchor := slices.IndexFunc(t.items, func(it T) bool { return t.key(it) == t.anchor })
	switch {
	case !t.openOnClick:
		if p.kind == partName || t.doubled {
			t.open(item)
		}
	case mods.Meta || mods.Control:
		t.toggleSelected(p.row)
	case mods.Shift && anchor >= 0:
		clear(t.selected)
		for i := min(anchor, p.row); i <= max(anchor, p.row); i++ {
			t.selected[t.key(t.items[i])] = true
		}
		t.changedSelection()
	default:
		t.anchor = t.key(item)
		t.selectOnly(item)
		t.open(item)
	}
}

func (t *table[T]) selectOnly(item T) {
	clear(t.selected)
	t.selected[t.key(item)] = true
	t.changedSelection()
}

func (t *table[T]) toggleSelected(i int) {
	key := t.key(t.items[i])
	if t.selected[key] {
		delete(t.selected, key)
	} else {
		t.selected[key] = true
	}
	t.anchor = key
	t.changedSelection()
}

func (t *table[T]) changedSelection() {
	if t.onSelect != nil {
		t.onSelect()
	}
}

// selection is the selected rows that are shown, in their order.
func (t *table[T]) selection() []T {
	return slices.DeleteFunc(slices.Clone(t.items), func(it T) bool { return !t.selected[t.key(it)] })
}

// ---- Menu ----

func (t *table[T]) menuFor(i int) []menuItem {
	item := t.items[i]
	// A menu on one of several selected rows is for all of them
	if t.openOnClick && (len(t.selected) < 2 || !t.selected[t.key(item)]) {
		t.anchor = t.key(item)
		t.selectOnly(item)
	}
	t.focus = i
	return t.menu(item)
}

func (t *table[T]) menuAt(x, y float64) []menuItem {
	if t.focus >= 0 && y == t.bounds.Y+t.bounds.H { // the menu key, which opens below the table
		return t.menuFor(t.focus)
	}
	p, _ := t.at(x-t.bounds.X, y-t.bounds.Y)
	if p.kind >= partRow && p.kind <= partMenu {
		return t.menuFor(p.row)
	}
	return t.columnMenu()
}

func (t *table[T]) columnMenu() []menuItem {
	items := []menuItem{menuHeading("Columns")}
	for _, col := range t.cols.all {
		items = append(items, menuItem{Label: col.label, Kind: fluidui.MenuCheckbox, Checked: t.cols.isVisible(col), Disabled: col.required, Do: func() {
			t.endDrag() // the column being resized may be the one that goes
			t.cols.toggle(col.key)
			t.w.view.Invalidate()
		}})
	}
	return append(items, menuLine, menuItem{Label: "Reset columns", Do: func() {
		t.endDrag()
		t.cols.reset()
		t.w.view.Invalidate()
	}})
}

// ---- Keyboard ----

func (t *table[T]) moveTo(i int) {
	if len(t.items) == 0 {
		return
	}
	t.focus = max(0, min(len(t.items)-1, i))
	_, rowH, _, _ := t.sizes()
	t.y.Reveal(float64(t.focus)*rowH, float64(t.focus+1)*rowH)
	if err := t.w.ui.Focus(t.id()); err == nil {
		t.w.ui.Announce(t.rowText(t.focus))
	}
	t.w.view.Invalidate()
}

// keyDown handles a key wherever the focus is, unless that is a text field or a dialog.
func (t *table[T]) keyDown(key fluidui.Key, mods fluidui.Modifiers) bool {
	if mods.Meta || mods.Control || mods.Alt {
		return false
	}
	_, rowH, _, _ := t.sizes()
	page := max(1, int(t.y.View/rowH)-1)
	current := func(do func(T)) bool {
		if t.focus < 0 || t.focus >= len(t.items) {
			return false
		}
		do(t.items[t.focus])
		return true
	}
	switch key {
	case fluidui.KeyDown, "j":
		t.moveTo(t.focus + 1)
	case fluidui.KeyUp, "k":
		t.moveTo(t.focus - 1)
	case fluidui.KeyPageDown:
		t.moveTo(t.focus + page)
	case fluidui.KeyPageUp:
		t.moveTo(t.focus - page)
	case fluidui.KeyHome:
		t.moveTo(0)
	case fluidui.KeyEnd:
		t.moveTo(len(t.items) - 1)
	case fluidui.KeyEscape:
		t.focus = -1
	case fluidui.KeyEnter, "l":
		return current(func(item T) {
			if t.openOnClick {
				t.selectOnly(item)
			}
			t.open(item)
		})
	case "i":
		if t.inspect != nil {
			return current(t.inspect)
		}
		return current(t.open)
	case fluidui.KeySpace:
		if !t.openOnClick || t.focus < 0 {
			return false
		}
		t.toggleSelected(t.focus)
	default:
		return false
	}
	return true
}

// ---- Screen readers ----

func (t *table[T]) rowText(i int) string {
	var parts []string
	for _, col := range t.cols.visible() {
		if col.unsortable {
			continue
		}
		label := col.text(t.items[i])
		if label != "" {
			parts = append(parts, col.label+" "+label)
		}
	}
	return strings.Join(parts, ", ")
}

func (t *table[T]) AccessibilityChildren() []fluidui.AccessibilityChild {
	header, rowH, _, _ := t.sizes()
	var all []fluidui.AccessibilityChild
	x := t.bounds.X - t.x.Offset
	for i, col := range t.cols.visible() {
		w := t.cols.width(col) * t.zoom()
		all = append(all, fluidui.AccessibilityChild{Key: "head:" + col.key, Node: fluidui.AccessibilityNode{
			Role: fluidui.AccessibilityColumnHeader, Name: col.label, ColumnIndex: i + 1, Actions: fluidui.AccessibilityActivate, Disabled: col.unsortable,
			Bounds: fluidui.Rect{X: x, Y: t.bounds.Y, W: w, H: header},
		}})
		x += w
	}
	for i := int(t.y.Offset / rowH); i < len(t.items) && float64(i)*rowH < t.y.Offset+t.y.View; i++ {
		selected := fluidui.AccessibilityFalse
		if t.selected[t.key(t.items[i])] {
			selected = fluidui.AccessibilityTrue
		}
		all = append(all, fluidui.AccessibilityChild{Key: fmt.Sprintf("row:%d", i), Node: fluidui.AccessibilityNode{
			Role: fluidui.AccessibilityRow, Name: t.rowText(i), RowIndex: i + 1, RowCount: len(t.items), Selected: selected, Focused: t.focused && t.focus == i,
			Actions: fluidui.AccessibilityActivate | fluidui.AccessibilityFocus | fluidui.AccessibilityScrollIntoView,
			Bounds:  fluidui.Rect{X: t.bounds.X, Y: t.bounds.Y + header + float64(i)*rowH - t.y.Offset, W: t.bounds.W, H: rowH},
		}})
	}
	return all
}

func (t *table[T]) PerformAccessibilityChildRequest(key string, request fluidui.AccessibilityRequest) bool {
	kind, which, _ := strings.Cut(key, ":")
	if kind == "head" {
		for _, col := range t.cols.visible() {
			if col.key == which {
				t.cols.sortBy(col)
				if t.sorted != nil {
					t.sorted()
				}
				return true
			}
		}
		return false
	}
	i, err := strconv.Atoi(which)
	if err != nil || i < 0 || i >= len(t.items) {
		return false
	}
	t.moveTo(i)
	if request.Action == fluidui.AccessibilityActivate {
		t.open(t.items[i])
	}
	return true
}
