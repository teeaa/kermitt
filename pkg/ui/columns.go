package ui

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/wailsapp/wails/v3/pkg/fluidui"
)

// column is one column of a table of T.
type column[T any] struct {
	key, label      string
	width, minWidth float64
	required        bool // it can't be hidden
	unsortable      bool
	align           fluidui.TextAlign
	text            func(T) string
	// compare orders two rows; without it their text is compared.
	compare func(a, b T) int
}

type savedColumns struct {
	Widths     map[string]float64 `json:"widths"`
	Visibility map[string]bool    `json:"visibility"`
}

// tableColumns is which columns a table shows, how wide, and what it is sorted by.
type tableColumns[T any] struct {
	prefs   *prefs
	key     string
	all     []column[T]
	saved   savedColumns
	shown   []column[T] // see visible
	sortKey string
	desc    bool
}

func newTableColumns[T any](p *prefs, resource string, all []column[T]) *tableColumns[T] {
	c := &tableColumns[T]{prefs: p, key: "kermitt_cols_" + resource, all: all}
	c.saved = loadJSON(p, c.key, savedColumns{})
	if c.saved.Widths == nil {
		c.saved.Widths = map[string]float64{}
	}
	if c.saved.Visibility == nil {
		c.saved.Visibility = map[string]bool{}
	}
	return c
}

func (c *tableColumns[T]) save() { c.prefs.setJSON(c.key, c.saved) }

func (c *tableColumns[T]) isVisible(col column[T]) bool {
	visible, known := c.saved.Visibility[col.key]
	return col.required || !known || visible
}

// visible is asked for on every frame, so it is kept until toggle or reset changes it.
func (c *tableColumns[T]) visible() []column[T] {
	if c.shown == nil {
		c.shown = slices.DeleteFunc(slices.Clone(c.all), func(col column[T]) bool { return !c.isVisible(col) })
	}
	return c.shown
}

func (c *tableColumns[T]) width(col column[T]) float64 {
	if w := c.saved.Widths[col.key]; w > 0 {
		return math.Max(w, col.minWidth)
	}
	return col.width
}

// resize changes a width; call save when the drag ends.
func (c *tableColumns[T]) resize(col column[T], width float64) {
	c.saved.Widths[col.key] = math.Max(col.minWidth, math.Round(width))
}

// autoFit makes a column wide enough for its longest text.
func (c *tableColumns[T]) autoFit(col column[T], rows []T) {
	longest := utf8.RuneCountInString(col.label)
	for _, row := range rows {
		longest = max(longest, utf8.RuneCountInString(col.text(row)))
	}
	width := float64(longest)*8.5 + 44
	if col.required {
		width += 40 // the buttons beside a name
	}
	c.resize(col, math.Min(600, width))
	c.save()
}

func (c *tableColumns[T]) toggle(key string) {
	for _, col := range c.all {
		if col.key == key && !col.required {
			c.saved.Visibility[key] = !c.isVisible(col)
			c.shown = nil
			c.save()
		}
	}
}

func (c *tableColumns[T]) reset() {
	c.saved = savedColumns{Widths: map[string]float64{}, Visibility: map[string]bool{}}
	c.shown = nil
	c.save()
}

func (c *tableColumns[T]) sortBy(col column[T]) {
	if col.unsortable {
		return
	}
	c.desc = c.sortKey == col.key && !c.desc
	c.sortKey = col.key
}

func (c *tableColumns[T]) sorted(rows []T) []T {
	i := slices.IndexFunc(c.all, func(col column[T]) bool { return col.key == c.sortKey })
	if i < 0 {
		return rows
	}
	col := c.all[i]
	compare := func(a, b int) int { return col.compare(rows[a], rows[b]) }
	if col.compare == nil {
		texts := make([]string, len(rows)) // made once per row instead of for every comparison
		for i, row := range rows {
			texts[i] = strings.ToLower(col.text(row))
		}
		compare = func(a, b int) int { return cmp.Compare(texts[a], texts[b]) }
	}
	order := make([]int, len(rows))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int {
		if c.desc {
			return compare(b, a)
		}
		return compare(a, b)
	})
	sorted := make([]T, len(rows))
	for i, at := range order {
		sorted[i] = rows[at]
	}
	return sorted
}

// ageSeconds reads an age as the backend writes it, such as 1h30m.
func ageSeconds(age string) int {
	total, n := 0, 0
	for i := range len(age) {
		switch c := age[i]; c {
		case '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
			n = n*10 + int(c-'0')
			continue
		case 'd', 'D':
			total += n * 86400
		case 'h', 'H':
			total += n * 3600
		case 'm', 'M':
			total += n * 60
		case 's', 'S':
			total += n
		}
		n = 0
	}
	return total
}

func byAge[T any](age func(T) string) func(a, b T) int {
	return func(a, b T) int { return cmp.Compare(ageSeconds(age(a)), ageSeconds(age(b))) }
}
