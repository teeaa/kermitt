package ui

import (
	"cmp"
	"image/color"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/teeaa/wails-shared/menus"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
)

const (
	logTextID     = "log-text"
	logPad        = 10.0
	jsonCells     = 3 // the button that formats JSON
	nearBottom    = 40.0
	jumpMarkTime  = 2800 * time.Millisecond
	minTextCells  = 20
	jsonLineLimit = 5000
)

var highlightInks = map[string]uint32{
	"cyan": 0x22d3ee, "amber": 0xfbbf24, "violet": 0xa78bfa, "emerald": 0x34d399,
	"rose": 0xfb7185, "orange": 0xfb923c, "pink": 0xf472b6, "sky": 0x38bdf8,
}

// textMark colours a part of a line. A mark without an ink keeps the one below it.
type textMark struct {
	start, end int
	ink, back  color.NRGBA
}

// logRow is a line as it is laid out.
type logRow struct {
	*logLine
	text  string // what is shown: the line, or its JSON over several lines
	open  bool   // whether that is the JSON
	first int    // the number of lines above it, after wrapping
	lines int
}

// logPos is a place in the text of a row.
type logPos struct{ row, at int }

func (p logPos) before(o logPos) bool { return p.row < o.row || p.row == o.row && p.at < o.at }

type logMatch struct{ row, start, end int }

// logText shows log lines. It draws only those in view, and its text can be selected and copied.
type logText struct {
	w          *win
	id         string
	prefixes   bool
	timestamps bool
	wrapped    bool
	highlights []compiledHighlight
	following  bool   // stays at the newest line
	followed   func() // told when scrolling changed following

	rows     []logRow
	total    int // lines after wrapping
	widest   int // columns of the widest row; 0 if they wrap
	laid     int // how many columns the rows are laid out for; 0 is not at all
	open     map[*logLine]bool
	marks    map[*logLine][]textMark
	inked    palette // what the marks are coloured for
	x, y     scroller
	bounds   fluidui.Rect
	cell     float64
	font     float64    // size, which is the preference as of the last frame
	measured [3]float64 // the size and scales that cell is for
	from, to logPos     // the selection; to is where the pointer or cursor is

	inks, backs []int // of paintPart, which reuses them

	query   string
	matches []logMatch
	match   int

	jumped    *logLine
	jumpTimer *time.Timer
	dragging  bool
	doubled   bool
	pressedAt time.Time
	pressed   logPos
	hover     int // the row whose JSON button the pointer is on
	hint      hint
	cursor    fluidui.Cursor
}

func newLogText(w *win) *logText {
	return &logText{w: w, id: logTextID, font: w.prefs.logFontSize(), following: true, open: map[*logLine]bool{}, marks: map[*logLine][]textMark{}, hover: -1, cursor: fluidui.CursorText}
}

func (t *logText) element() fluidui.Element {
	name := "Logs"
	e := fluidui.NewCustomElement(t, fluidui.CustomElementOptions{Focusable: true, Accessibility: &fluidui.AccessibilityOptions{
		Role: fluidui.AccessibilityList, Label: &name, Children: t,
	}}).ID(t.id).Fill()
	e.Widget.CursorOverride = &t.cursor
	e.Widget.EditCommands = func() fluidui.EditCommand {
		var can fluidui.EditCommand
		if len(t.rows) > 0 {
			can |= fluidui.EditSelectAll
		}
		if t.from != t.to {
			can |= fluidui.EditCopy
		}
		return can
	}
	return menus.Context(e, t.menu).Fill()
}

// ---- Layout ----

func (t *logText) size() float64   { return t.font }
func (t *logText) zoom() float64   { return t.w.ui.TextScale() }
func (t *logText) lineH() float64  { return math.Ceil(t.size() * t.zoom() * 1.65) }
func (t *logText) pad() float64    { return logPad * t.zoom() }
func (t *logText) width() float64  { return t.bounds.W - 2*t.pad() }
func (t *logText) columns() int    { return max(minTextCells, int(t.width()/t.cell)) }
func (t *logText) hasLayout() bool { return t.cell > 0 && t.bounds.W > 0 }

// lead is how many columns come before a row's text, and how many of those the pod's name gets.
func (t *logText) lead(l *logLine) (all, prefix int) {
	if l.banner {
		return 0, 0
	}
	if t.timestamps && l.timestamp != "" {
		all += len(l.timestamp) + 1
	}
	if l.hasJSON {
		all += jsonCells
	}
	if t.prefixes {
		prefix = l.prefixLen() + 1
		if t.wrapped {
			prefix = max(0, min(prefix, t.columns()-all-minTextCells))
		}
	}
	return all + prefix, prefix
}

// setLines replaces the lines and keeps the text on screen, the selection and the match where they were.
func (t *logText) setLines(lines []*logLine) {
	at := make(map[*logLine]int, len(lines))
	for i, l := range lines {
		at[l] = i
	}
	moved := func(p logPos) (logPos, bool) {
		if p.row >= len(t.rows) {
			return logPos{}, false
		}
		i, ok := at[t.rows[p.row].logLine]
		return logPos{i, p.at}, ok
	}
	// The first line on screen that is still there, and how far below the top edge it is
	anchor, below := -1, 0.0
	for i := t.rowAt(t.y.Offset); i < len(t.rows) && !t.following; i++ {
		if n, ok := at[t.rows[i].logLine]; ok {
			anchor, below = n, float64(t.rows[i].first)*t.lineH()-t.y.Offset
			break
		}
	}
	from, ok1 := moved(t.from)
	to, ok2 := moved(t.to)
	if t.from, t.to = from, to; !ok1 || !ok2 {
		t.from, t.to = logPos{}, logPos{}
	}
	var match *logLine
	start := 0
	if t.match < len(t.matches) {
		match, start = t.rows[t.matches[t.match].row].logLine, t.matches[t.match].start
	}

	t.rows = make([]logRow, len(lines))
	for i, l := range lines {
		t.rows[i] = logRow{logLine: l, text: l.text}
		if t.open[l] {
			t.rows[i].text, t.rows[i].open = jsonText(l), true
		}
	}
	for l := range t.marks {
		if _, ok := at[l]; !ok {
			delete(t.marks, l)
		}
	}
	for l := range t.open {
		if _, ok := at[l]; !ok {
			delete(t.open, l)
		}
	}
	t.layoutAll()
	if anchor >= 0 {
		t.y.ScrollTo(float64(t.rows[anchor].first)*t.lineH() - below)
	}
	t.findMatches()
	if i := slices.IndexFunc(t.matches, func(m logMatch) bool { return t.rows[m.row].logLine == match && m.start == start }); i >= 0 {
		t.match = i
	}
	t.w.view.Invalidate()
}

// appendLines adds lines at the end and then drops the first gone rows. Lines come many times a second, so
// unlike setLines it does not lay out or search the rows that were there.
func (t *logText) appendLines(fresh []*logLine, gone int) {
	from := len(t.rows)
	for _, l := range fresh {
		t.rows = append(t.rows, logRow{logLine: l, text: l.text})
	}
	if t.laidOut() {
		t.layoutRows(from)
	} else {
		t.layout()
	}
	t.findIn(from)
	if gone > 0 {
		t.drop(gone)
	}
	if t.hasLayout() {
		t.fit()
	}
	t.w.view.Invalidate()
}

// drop removes the first gone rows and keeps the rest where it is on screen.
func (t *logText) drop(gone int) {
	above, narrower := t.total, false
	if gone < len(t.rows) {
		above = t.rows[gone].first
	}
	for i := range gone {
		r := &t.rows[i]
		narrower = narrower || t.widthOf(r) == t.widest
		delete(t.marks, r.logLine)
		delete(t.open, r.logLine)
	}
	clear(t.rows[:gone]) // so that the lines are freed
	t.rows = t.rows[gone:]
	for i := range t.rows {
		t.rows[i].first -= above
	}
	t.total -= above
	t.y.Offset = max(0, t.y.Offset-float64(above)*t.lineH())
	if narrower {
		was := t.widest
		t.widest = 0
		for i := 0; i < len(t.rows) && t.widest < was; i++ {
			t.widest = max(t.widest, t.widthOf(&t.rows[i]))
		}
	}

	t.from.row, t.to.row = t.from.row-gone, t.to.row-gone
	if t.from.row < 0 || t.to.row < 0 {
		t.from, t.to = logPos{}, logPos{}
	}
	lost := sort.Search(len(t.matches), func(i int) bool { return t.matches[i].row >= gone })
	t.matches = slices.Delete(t.matches, 0, lost)
	for i := range t.matches {
		t.matches[i].row -= gone
	}
	t.match = max(0, t.match-lost)
}

func (t *logText) laidOut() bool { return t.hasLayout() && t.laid == t.columns() }

func (t *logText) layoutAll() {
	t.laid = 0
	if !t.hasLayout() {
		return
	}
	t.laid, t.total, t.widest = t.columns(), 0, 0
	t.layoutRows(0)
	t.fit()
}

func (t *logText) layout() {
	t.layoutAll()
	if t.jumped != nil && !t.following && t.hasLayout() { // it was jumped to before there was a layout, or has moved
		if i := slices.IndexFunc(t.rows, func(r logRow) bool { return r.logLine == t.jumped }); i >= 0 {
			t.showRow(i)
		}
	}
}

// layoutRows places the rows from one on under those above it.
func (t *logText) layoutRows(from int) {
	for i := from; i < len(t.rows); i++ {
		r := &t.rows[i]
		avail := 0
		if t.wrapped || r.banner {
			lead, _ := t.lead(r.logLine)
			avail = max(minTextCells, t.laid-lead)
		}
		if r.open {
			r.lines = len(wrap(r.text, avail))
		} else {
			r.lines = r.linesAt(avail)
		}
		r.first = t.total
		t.total += r.lines
		t.widest = max(t.widest, t.widthOf(r))
	}
}

// widthOf is how many columns a row takes, or 0 if it wraps.
func (t *logText) widthOf(r *logRow) int {
	if t.wrapped || r.banner {
		return 0
	}
	lead, _ := t.lead(r.logLine)
	if !r.open {
		return lead + r.cells
	}
	widest := 0
	for part := range strings.SplitSeq(r.text, "\n") {
		widest = max(widest, lead+cellsIn(part))
	}
	return widest
}

// fit tells the scrollbars how large the text and the view are.
func (t *logText) fit() {
	t.x.Resize(float64(t.widest+1)*t.cell+2*t.pad(), t.bounds.W)
	t.y.Resize(float64(t.total)*t.lineH()+2*t.pad(), t.bounds.H)
	if t.following {
		t.y.ScrollTo(t.y.Limit())
	}
}

// relayout is for after a change of what a line looks like.
func (t *logText) relayout() {
	lines := make([]*logLine, len(t.rows))
	for i, r := range t.rows {
		lines[i] = r.logLine
	}
	t.setLines(lines)
}

func (t *logText) Measure(fluidui.ElementConstraints) fluidui.ElementSize {
	return fluidui.ElementSize{Width: 200, Height: 60}
}

func (t *logText) Layout(size fluidui.ElementSize) {
	t.bounds.W, t.bounds.H = size.Width, size.Height
	if t.cell == 0 {
		t.cell = t.size() * t.zoom() * .6 // until the font can be measured
	}
	if t.laidOut() {
		t.fit()
	} else {
		t.layout()
	}
}

// rowAt is the row at a distance from the top of the text.
func (t *logText) rowAt(y float64) int {
	n := int((y - t.pad()) / t.lineH())
	return max(0, sort.Search(len(t.rows), func(i int) bool { return t.rows[i].first > n })-1)
}

// jsonText is a line with the JSON in it over several lines.
func jsonText(l *logLine) string {
	if !l.hasJSON {
		return l.text
	}
	var parts []string
	for _, p := range []string{strings.TrimRight(l.payload.prefix, " "), l.payload.indented(), strings.TrimLeft(l.payload.suffix, " ")} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, "\n")
}

// ---- Search ----

func (t *logText) search(query string) {
	t.query, t.match = lowerSameLength(strings.TrimSpace(query)), 0
	clear(t.marks)
	t.findMatches()
	// Starts at what is on screen
	if i := slices.IndexFunc(t.matches, func(m logMatch) bool { return m.row >= t.rowAt(t.y.Offset) }); i >= 0 {
		t.match = i
	}
	if len(t.matches) > 0 {
		t.showMatch()
	}
	t.w.view.Invalidate()
}

func (t *logText) findMatches() {
	t.matches = t.matches[:0]
	t.findIn(0)
	t.match = max(0, min(t.match, len(t.matches)-1))
}

// findIn adds the matches in the rows from one on.
func (t *logText) findIn(from int) {
	if t.query == "" {
		return
	}
	for i := from; i < len(t.rows); i++ {
		r := &t.rows[i]
		lower := r.lower
		if r.open {
			lower = lowerSameLength(r.text)
		}
		for at := 0; ; {
			n := strings.Index(lower[at:], t.query)
			if n < 0 {
				break
			}
			t.matches = append(t.matches, logMatch{i, at + n, at + n + len(t.query)})
			at += n + len(t.query)
		}
	}
}

func (t *logText) moveMatch(step int) {
	if n := len(t.matches); n > 0 {
		t.match = (t.match + step + n) % n
		t.showMatch()
	}
}

func (t *logText) showMatch() {
	m := t.matches[t.match]
	t.show(logPos{m.row, m.start}, logPos{m.row, m.end})
}

// show scrolls a part of a row into the middle of the view, unless it is in view already.
func (t *logText) show(from, to logPos) {
	if !t.hasLayout() {
		return
	}
	top, left := t.place(from)
	_, right := t.place(to)
	before := t.y.Offset
	if top < t.y.Offset || top+t.lineH() > t.y.Offset+t.y.View {
		t.y.ScrollTo(top - t.y.View/2)
	}
	t.x.Reveal(left-4*t.cell, right+4*t.cell)
	t.scrolled(before)
	t.w.view.Invalidate()
}

// showRow jumps to a row and marks it for a moment.
func (t *logText) showRow(row int) {
	t.following = false
	t.jumped = t.rows[row].logLine
	if !t.hasLayout() {
		return // layout comes back to it
	}
	top, _ := t.place(logPos{row: row})
	t.y.ScrollTo(top - t.y.View/2)
	if t.jumpTimer != nil {
		t.jumpTimer.Stop()
	}
	was := t.jumped
	t.jumpTimer = time.AfterFunc(jumpMarkTime, func() {
		t.w.post(func() {
			if t.jumped == was {
				t.jumped = nil
				t.w.view.Invalidate()
			}
		})
	})
	t.w.view.Invalidate()
}

// ---- Places in the text ----

// parts are the lines that a row is drawn as.
func (t *logText) parts(r logRow) []run {
	lead, _ := t.lead(r.logLine)
	if t.wrapped || r.banner {
		return wrap(r.text, max(minTextCells, t.columns()-lead))
	}
	return wrap(r.text, 0)
}

// place is where a position is in the whole text, which scrolls under the view.
func (t *logText) place(p logPos) (top, left float64) {
	if p.row >= len(t.rows) {
		return 0, 0
	}
	r := t.rows[p.row]
	lead, _ := t.lead(r.logLine)
	for i, part := range t.parts(r) {
		if p.at <= part.end {
			return t.pad() + float64(r.first+i)*t.lineH(), t.pad() + float64(lead+cellsIn(r.text[part.start:max(part.start, p.at)]))*t.cell
		}
	}
	return t.pad() + float64(r.first)*t.lineH(), t.pad()
}

// posAt is the position nearest to a point of the view, and whether text is there.
func (t *logText) posAt(x, y float64) (logPos, bool) {
	if len(t.rows) == 0 {
		return logPos{}, false
	}
	y += t.y.Offset
	row := t.rowAt(y)
	r := t.rows[row]
	if y >= t.pad()+float64(t.total)*t.lineH() {
		return logPos{len(t.rows) - 1, len(t.rows[len(t.rows)-1].text)}, false
	}
	parts := t.parts(r)
	part := parts[max(0, min(len(parts)-1, int((y-t.pad())/t.lineH())-r.first))]
	lead, _ := t.lead(r.logLine)
	col := (x+t.x.Offset-t.pad())/t.cell - float64(lead)
	if col < 0 {
		return logPos{row, part.start}, false
	}
	return logPos{row, part.start + offsetAt(r.text[part.start:part.end], int(col+.5))}, true
}

// jsonButton is where a row's button is in the view.
func (t *logText) jsonButton(row int) fluidui.Rect {
	r := t.rows[row]
	lead, _ := t.lead(r.logLine)
	return fluidui.Rect{
		X: t.pad() + float64(lead-jsonCells)*t.cell - t.x.Offset, Y: t.pad() + float64(r.first)*t.lineH() - t.y.Offset + 1,
		W: float64(jsonCells)*t.cell - 4, H: t.lineH() - 2,
	}
}

func (t *logText) selection() (from, to logPos) {
	if t.to.before(t.from) {
		return t.to, t.from
	}
	return t.from, t.to
}

func (t *logText) selected() string {
	from, to := t.selection()
	if from == to {
		return ""
	}
	var parts []string
	for i := from.row; i <= to.row && i < len(t.rows); i++ {
		s := t.rows[i].text
		start, end := 0, len(s)
		if i == from.row {
			start = min(from.at, end)
		}
		if i == to.row {
			end = min(to.at, end)
		}
		parts = append(parts, s[start:max(start, end)])
	}
	return strings.Join(parts, "\n")
}

func (t *logText) selectAll() {
	if n := len(t.rows); n > 0 {
		t.from, t.to = logPos{}, logPos{n - 1, len(t.rows[n-1].text)}
		t.w.view.Invalidate()
	}
}

func (t *logText) copySelection() {
	if s := t.selected(); s != "" {
		t.w.copy(s, "")
	}
}

func (t *logText) toggleJSON(row int) {
	l := t.rows[row].logLine
	if t.open[l] {
		delete(t.open, l)
	} else {
		t.open[l] = true
	}
	delete(t.marks, l)
	t.from, t.to = logPos{}, logPos{}
	t.relayout()
}

func (t *logText) menu(x, y float64) []menuItem {
	items := []menuItem{
		{Icon: lucide.Copy, Label: "Copy", Disabled: t.from == t.to, Do: t.copySelection},
		{Label: "Select all", Disabled: len(t.rows) == 0, Do: t.selectAll},
	}
	p, _ := t.posAt(x-t.bounds.X, y-t.bounds.Y)
	if p.row >= len(t.rows) {
		return items
	}
	l := t.rows[p.row].logLine
	items = append(items, menuItem{Icon: lucide.TextAlignStart, Label: "Copy line", Do: func() { t.w.copy(l.text, "Copied line to clipboard") }})
	if l.hasJSON {
		label := "Show formatted JSON"
		if t.open[l] {
			label = "Hide formatted JSON"
		}
		items = append(items, menuLine,
			menuItem{Icon: lucide.Braces, Label: label, Do: func() {
				if i := slices.IndexFunc(t.rows, func(r logRow) bool { return r.logLine == l }); i >= 0 {
					t.toggleJSON(i)
				}
			}},
			menuItem{Icon: lucide.Copy, Label: "Copy JSON", Do: func() {
				t.w.copy(l.payload.indented(), "Copied JSON to clipboard")
			}})
	}
	return items
}

// ---- Drawing ----

func (t *logText) levelInk(l *logLine, p palette) color.NRGBA {
	switch {
	case l.banner || l.level == levelWarn:
		return p.amber
	case l.level == levelError:
		return p.rose
	case l.level == levelInfo:
		return p.text
	case l.level == levelDebug:
		return p.dim
	}
	return p.muted
}

func jsonInk(kind jsonTokenKind, p palette) color.NRGBA {
	switch kind {
	case jsonKey:
		return p.sky
	case jsonString:
		return p.emerald
	case jsonNumber:
		return p.amber
	case jsonBoolean, jsonNull:
		return p.violet
	}
	return p.dim
}

// marksOf are the colours in a row: JSON first, then the user's highlights over it.
func (t *logText) marksOf(r logRow, p palette) []textMark {
	if marks, ok := t.marks[r.logLine]; ok {
		return marks
	}
	marks := []textMark{}
	if r.hasJSON && !r.banner {
		if payload, ok := extractJSONPayload(r.text); ok {
			at := len(payload.prefix)
			for _, token := range tokenizeJSON(payload.json, jsonLineLimit) {
				if token.kind != jsonSpace {
					marks = append(marks, textMark{start: at, end: at + len(token.text), ink: jsonInk(token.kind, p)})
				}
				at += len(token.text)
			}
		}
	}
	for _, h := range t.highlights {
		c := rgb(highlightInks[h.color])
		ink := p.ink(c)
		if p.dark {
			ink = mix(c, rgb(0xffffff), .55)
		}
		for _, m := range h.ranges(r.text) {
			marks = append(marks, textMark{m[0], m[1], ink, fade(c, .28)})
		}
	}
	t.marks[r.logLine] = marks
	return marks
}

func (t *logText) Paint(r *fluidui.Renderer, c fluidui.CustomPaintContext) {
	t.bounds = c.Bounds
	p, b := t.w.pal, c.Bounds
	if p != t.inked {
		t.inked = p
		clear(t.marks)
	}
	if now := [3]float64{t.w.prefs.logFontSize(), r.TextScale(), r.Scale()}; now != t.measured {
		t.font = now[0]
		r.WithFontFamily(fluidui.MonospaceFont, func() {
			if w, _ := r.Measure(strings.Repeat("0", 50), t.size(), 400); w > 0 {
				t.cell, t.measured = w/50, now
			}
		})
		t.layout()
	}
	r.Fill(b, 0, p.terminal)
	r.Clip(b, 0, func() {
		r.WithFontFamily(fluidui.MonospaceFont, func() {
			for i := t.rowAt(t.y.Offset); i < len(t.rows); i++ {
				top := b.Y + t.pad() + float64(t.rows[i].first)*t.lineH() - t.y.Offset
				if top > b.Y+b.H {
					break
				}
				t.paintRow(r, i, top, p)
			}
		})
	})
	if c.State.Focused {
		r.Border(b.Inset(1), 0, 1, p.accent)
	}
	t.y.paint(r, b, false, p.control)
	t.x.paint(r, b, true, p.control)
	t.hint.paint(r, b, p)
}

func (t *logText) paintRow(r *fluidui.Renderer, i int, top float64, p palette) {
	row, b, lineH, size := t.rows[i], t.bounds, t.lineH(), t.size()
	area := fluidui.Rect{X: b.X, Y: top, W: b.W, H: float64(row.lines) * lineH}
	edge := color.NRGBA{}
	switch {
	case row.logLine == t.jumped:
		r.Fill(area, 0, fade(p.accent, .25))
		edge = p.accent
	case row.banner:
		r.Fill(area, 0, p.amberBg)
		edge = p.amber
	case row.level == levelError:
		r.Fill(area, 0, fade(p.roseBg, .35))
		edge = p.rose
	case row.level == levelWarn:
		r.Fill(area, 0, fade(p.amberBg, .35))
		edge = p.amber
	}
	if edge.A > 0 {
		r.Fill(fluidui.Rect{X: b.X, Y: top, W: 2, H: area.H}, 0, edge)
	}

	x := b.X + t.pad() - t.x.Offset
	lead, prefix := t.lead(row.logLine)
	put := func(s string, cells int, weight int, ink color.NRGBA) {
		r.Text(fluidui.Rect{X: x, Y: top, W: float64(cells)*t.cell + 4, H: lineH}, s, size, weight, ink, false)
		x += float64(cells) * t.cell
	}
	if prefix > 1 {
		name := row.prefix()
		if len(name) > prefix-1 {
			name = name[:max(0, prefix-2)] + "…"
		}
		put(name, prefix, 600, p.ink(rgb(cmp.Or(row.color, 0x94a3b8))))
	}
	if t.timestamps && row.timestamp != "" && !row.banner {
		put(row.timestamp, len(row.timestamp)+1, 400, p.dim)
	}
	if row.hasJSON && !row.banner {
		button := t.jsonButton(i)
		button.X, button.Y = button.X+b.X, button.Y+b.Y
		ink := p.muted
		if row.open || t.hover == i {
			ink = p.accent
		}
		r.Border(button, 4, 1, fade(ink, .5))
		s := 11 * t.zoom()
		_ = r.DrawIcon(fluidui.Rect{X: button.X + (button.W-s)/2, Y: button.Y + (button.H-s)/2, W: s, H: s}, lucide.Braces, fluidui.IconOptions{Color: ink})
	}

	marks := t.marksOf(row, p)
	if first := sort.Search(len(t.matches), func(n int) bool { return t.matches[n].row >= i }); first < len(t.matches) && t.matches[first].row == i {
		marks = slices.Clone(marks)
		for n := first; n < len(t.matches) && t.matches[n].row == i; n++ {
			back := fade(rgb(0xfacc15), .35)
			ink := p.text
			if n == t.match {
				back, ink = rgb(0xfacc15), rgb(0x111111)
			}
			marks = append(marks, textMark{t.matches[n].start, t.matches[n].end, ink, back})
		}
	}
	left := b.X + t.pad() + float64(lead)*t.cell - t.x.Offset
	for n, part := range t.parts(row) {
		y := top + float64(n)*lineH
		if y+lineH < b.Y || y > b.Y+b.H {
			continue
		}
		t.paintPart(r, i, part, left, y, marks, t.levelInk(row.logLine, p), p)
	}
}

// paintPart draws the part of a line that is in view.
func (t *logText) paintPart(r *fluidui.Renderer, i int, part run, left, y float64, marks []textMark, ink color.NRGBA, p palette) {
	text, b, lineH := t.rows[i].text[part.start:part.end], t.bounds, t.lineH()
	firstCol, lastCol := max(0, int((b.X-left)/t.cell)), int((b.X+b.W-left)/t.cell)+1
	if lastCol <= 0 {
		return
	}
	from, to := offsetAt(text, firstCol), offsetAt(text, lastCol)
	base := cellsIn(text[:from])
	at := func(col int) float64 { return left + float64(base+col)*t.cell }
	shown := text[from:to]
	offset := part.start + from

	// Which mark each byte in view has, the last one on top
	t.inks = append(t.inks[:0], make([]int, len(shown))...)
	t.backs = append(t.backs[:0], make([]int, len(shown))...)
	inks, backs := t.inks, t.backs
	for n, m := range marks {
		for k := max(0, m.start-offset); k < min(len(shown), m.end-offset); k++ {
			if m.ink.A > 0 {
				inks[k] = n + 1
			}
			if m.back.A > 0 {
				backs[k] = n + 1
			}
		}
	}
	fill := func(col, cells int, c color.NRGBA) {
		r.Fill(fluidui.Rect{X: at(col), Y: y + 1, W: float64(cells) * t.cell, H: lineH - 2}, 2, c)
	}
	for k, col := 0, 0; k < len(shown); {
		end := k + 1
		for end < len(shown) && backs[end] == backs[k] {
			end++
		}
		cells := cellsIn(shown[k:end])
		if backs[k] > 0 {
			fill(col, cells, marks[backs[k]-1].back)
		}
		k, col = end, col+cells
	}
	chosen := fade(p.blue, .45)
	if !p.dark {
		chosen = fade(p.blue, .2)
	}
	if start, end := t.selection(); start != end && i >= start.row && i <= end.row {
		a, z := 0, len(shown)
		if i == start.row {
			a = max(0, min(len(shown), start.at-offset))
		}
		if i == end.row {
			z = max(0, min(len(shown), end.at-offset))
		}
		if z > a {
			fill(cellsIn(shown[:a]), cellsIn(shown[a:z]), chosen)
		} else if len(text) == 0 && i < end.row {
			r.Fill(fluidui.Rect{X: at(0), Y: y + 1, W: t.cell, H: lineH - 2}, 2, chosen)
		}
	}
	eachRun(shown, func(run run, cells int) bool {
		s := shown[run.start:run.end]
		if s[0] < ' ' {
			return true
		}
		var spans []fluidui.TextSpan
		for k := run.start; k < run.end; {
			end := k + 1
			for end < run.end && inks[end] == inks[k] {
				end++
			}
			if inks[k] > 0 {
				spans = append(spans, fluidui.TextSpan{Start: k - run.start, End: end - run.start, Color: marks[inks[k]-1].ink})
			}
			k = end
		}
		r.TextSpans(fluidui.Rect{X: at(run.col), Y: y, W: float64(cells)*t.cell + 4, H: lineH}, s, t.size(), 400, ink, spans)
		return true
	})
}

// ---- Input ----

// scrolled starts or stops following the newest line after the user scrolled from an offset. Any move up
// stops it: the view jumps to the end while following, so a slow wheel would never get away from there.
func (t *logText) scrolled(from float64) {
	follow := t.following
	if t.y.Offset < from {
		follow = false
	} else if t.y.Offset > from {
		follow = t.y.Limit()-t.y.Offset <= nearBottom
	}
	if follow != t.following {
		t.following = follow
		if t.followed != nil {
			t.followed()
		}
	}
}

func (t *logText) HandleEvent(_ fluidui.CustomElementContext, e fluidui.CustomElementEvent) bool {
	x, y := e.Pointer.X, e.Pointer.Y
	switch e.Kind {
	case fluidui.CustomWheel:
		if e.Modifiers.Shift && e.DeltaX == 0 {
			e.DeltaX, e.DeltaY = e.DeltaY, 0
		}
		before := [2]float64{t.x.Offset, t.y.Offset}
		t.x.ScrollTo(t.x.Offset + e.DeltaX)
		t.y.ScrollTo(t.y.Offset + e.DeltaY)
		t.scrolled(before[1])
		return before != [2]float64{t.x.Offset, t.y.Offset}
	case fluidui.CustomPointerLeave:
		t.hover = -1
		t.hint.over(t.w, "", fluidui.Rect{})
	case fluidui.CustomKeyDown:
		return t.keyDown(e.Key, e.Modifiers)
	case fluidui.CustomPointer:
		switch e.Pointer.Phase {
		case fluidui.PointerPress:
			t.press(x, y, e.Modifiers.Shift)
		case fluidui.PointerMove:
			t.move(x, y)
		case fluidui.PointerRelease, fluidui.PointerCancel:
			t.dragging, t.x.Dragging, t.y.Dragging = false, false, false
		}
	}
	return false
}

func (t *logText) buttonAt(x, y float64) int {
	if p, _ := t.posAt(x, y); p.row < len(t.rows) && t.rows[p.row].hasJSON && !t.rows[p.row].banner && t.jsonButton(p.row).Contains(x, y) {
		return p.row
	}
	return -1
}

func (t *logText) press(x, y float64, extend bool) {
	switch {
	case t.y.Limit() > 0 && x > t.bounds.W-barWidth:
		from := t.y.Offset
		t.y.Press(y)
		t.scrolled(from)
		return
	case t.x.Limit() > 0 && y > t.bounds.H-barWidth:
		t.x.Press(x)
		return
	}
	if row := t.buttonAt(x, y); row >= 0 {
		t.toggleJSON(row)
		return
	}
	at, _ := t.posAt(x, y)
	now := time.Now()
	t.doubled = at.row == t.pressed.row && now.Sub(t.pressedAt) < doubleClick
	t.pressed, t.pressedAt, t.dragging = at, now, true
	switch {
	case len(t.rows) == 0:
	case t.doubled:
		start, end := wordAt(t.rows[at.row].text, min(at.at, len(t.rows[at.row].text)))
		t.from, t.to = logPos{at.row, start}, logPos{at.row, end}
	case extend:
		t.to = at
	default:
		t.from, t.to = at, at
	}
}

func (t *logText) move(x, y float64) {
	from := t.y.Offset
	switch {
	case t.y.Dragging:
		t.y.Drag(y)
		t.scrolled(from)
	case t.x.Dragging:
		t.x.Drag(x)
	case t.dragging && !t.doubled:
		if y < 0 {
			t.y.ScrollTo(t.y.Offset + y)
			t.scrolled(from)
		} else if y > t.bounds.H {
			t.y.ScrollTo(t.y.Offset + y - t.bounds.H)
			t.scrolled(from)
		}
		t.to, _ = t.posAt(x, y)
	case !t.dragging:
		_, onText := t.posAt(x, y)
		t.hover, t.cursor = t.buttonAt(x, y), fluidui.CursorDefault
		if onText {
			t.cursor = fluidui.CursorText
		}
		if t.hover < 0 {
			t.hint.over(t.w, "", fluidui.Rect{})
			return
		}
		t.cursor = fluidui.CursorPointer
		label := "Show formatted JSON"
		if t.rows[t.hover].open {
			label = "Hide formatted JSON"
		}
		at := t.jsonButton(t.hover)
		at.X, at.Y = at.X+t.bounds.X, at.Y+t.bounds.Y
		t.hint.over(t.w, label, at)
	}
}

func (t *logText) keyDown(key fluidui.Key, mods fluidui.Modifiers) bool {
	if mods.Meta || mods.Control {
		switch key {
		case fluidui.KeyC:
			t.copySelection()
		case fluidui.KeyA:
			t.selectAll()
		default:
			return false
		}
		return true
	}
	from := t.y.Offset
	switch key {
	case fluidui.KeyDown:
		t.y.ScrollTo(t.y.Offset + 3*t.lineH())
	case fluidui.KeyUp:
		t.y.ScrollTo(t.y.Offset - 3*t.lineH())
	case fluidui.KeyRight:
		t.x.ScrollTo(t.x.Offset + 8*t.cell)
	case fluidui.KeyLeft:
		t.x.ScrollTo(t.x.Offset - 8*t.cell)
	case fluidui.KeyPageDown, fluidui.KeySpace:
		t.y.ScrollTo(t.y.Offset + t.y.View - t.lineH())
	case fluidui.KeyPageUp:
		t.y.ScrollTo(t.y.Offset - t.y.View + t.lineH())
	case fluidui.KeyHome:
		t.y.ScrollTo(0)
	case fluidui.KeyEnd:
		t.y.ScrollTo(t.y.Limit())
	default:
		return false
	}
	t.scrolled(from)
	return true
}

// ---- Screen readers ----

func (t *logText) AccessibilityChildren() []fluidui.AccessibilityChild {
	var all []fluidui.AccessibilityChild
	for i := t.rowAt(t.y.Offset); i < len(t.rows); i++ {
		r := t.rows[i]
		top := t.bounds.Y + t.pad() + float64(r.first)*t.lineH() - t.y.Offset
		if top > t.bounds.Y+t.bounds.H {
			break
		}
		name := r.logLine.text
		if t.timestamps && r.timestamp != "" {
			name = r.timestamp + " " + name
		}
		if t.prefixes && r.pod != "" {
			name = r.prefix() + " " + name
		}
		actions := fluidui.AccessibilityScrollIntoView
		if r.hasJSON {
			actions |= fluidui.AccessibilityActivate // formats the JSON
		}
		all = append(all, fluidui.AccessibilityChild{Key: r.id, Node: fluidui.AccessibilityNode{
			Role: fluidui.AccessibilityListItem, Name: name, PositionInSet: i + 1, SetSize: len(t.rows), Actions: actions,
			Bounds: fluidui.Rect{X: t.bounds.X, Y: top, W: t.bounds.W, H: float64(r.lines) * t.lineH()},
		}})
	}
	return all
}

func (t *logText) PerformAccessibilityChildRequest(key string, request fluidui.AccessibilityRequest) bool {
	row := slices.IndexFunc(t.rows, func(r logRow) bool { return r.id == key })
	if row < 0 {
		return false
	}
	if request.Action == fluidui.AccessibilityActivate && t.rows[row].hasJSON {
		t.toggleJSON(row)
		return true
	}
	t.show(logPos{row: row}, logPos{row: row})
	return true
}

// status is what the search field says.
func (t *logText) status() string {
	switch {
	case t.query == "":
		return ""
	case len(t.matches) == 0:
		return "No matches"
	}
	return strconv.Itoa(t.match+1) + " of " + strconv.Itoa(len(t.matches))
}
