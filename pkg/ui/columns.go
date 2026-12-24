package ui

import (
	"cmp"
	"math"
	"regexp"
	"slices"
	"strconv"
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

func (c *tableColumns[T]) visible() []column[T] {
	return slices.DeleteFunc(slices.Clone(c.all), func(col column[T]) bool { return !c.isVisible(col) })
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
			c.save()
		}
	}
}

func (c *tableColumns[T]) reset() {
	c.saved = savedColumns{Widths: map[string]float64{}, Visibility: map[string]bool{}}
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
	compare := col.compare
	if compare == nil {
		compare = func(a, b T) int { return cmp.Compare(strings.ToLower(col.text(a)), strings.ToLower(col.text(b))) }
	}
	rows = slices.Clone(rows)
	slices.SortStableFunc(rows, func(a, b T) int {
		if c.desc {
			return compare(b, a)
		}
		return compare(a, b)
	})
	return rows
}

var agePartRe = regexp.MustCompile(`(?i)(\d+)([dhms])`)

// ageSeconds reads an age as the backend writes it, such as 1h30m.
func ageSeconds(age string) int {
	total := 0
	for _, m := range agePartRe.FindAllStringSubmatch(age, -1) {
		n, _ := strconv.Atoi(m[1])
		total += n * map[string]int{"d": 86400, "h": 3600, "m": 60, "s": 1}[strings.ToLower(m[2])]
	}
	return total
}

func byAge[T any](age func(T) string) func(a, b T) int {
	return func(a, b T) int { return cmp.Compare(ageSeconds(age(a)), ageSeconds(age(b))) }
}
