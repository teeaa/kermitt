package ui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/teeaa/kermitt/pkg/ipc"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
)

const searchID = "search"

// statusFilter is one of the buttons that narrow a list.
type statusFilter[T any] struct {
	value, label string
	matches      func(T) bool
	alert        bool // its number stands out when it is above zero
}

// listView is a list of resources of one kind: a toolbar, and a table or a message.
type listView[T any] struct {
	m *mainWindow
	*table[T]

	title    string
	what     string           // the plural in a sentence, such as "deployments"
	one      string           // the singular
	resource string           // what its settings are saved under
	history  string           // what its searches are saved under
	action   string           // what an error is reported as; "load " and the resource by default
	fields   func(T) []string // what the search looks in
	filters  []statusFilter[T]
	fetch    func(namespace string) ([]T, error)
	tabs     func() fluidui.Element // a switch between two lists, in place of the title
	extra    func() []fluidui.Element
	hides    func(T) bool // rows left out while no status is chosen
	empty    func() (title, button string, do func())
	overlay  func() []fluidui.Element
	global   bool // the resource is not in a namespace

	all     []T
	found   []T // those that the search finds
	query   *fluidui.Property[string]
	status  string
	loading bool
	failed  bool
	known   bool // the last read worked, so no rows means that there are none
	seq     int
	showing string // what the body shows now
}

func (v *listView[T]) init(m *mainWindow, columns []column[T]) {
	v.m, v.w = m, m.win
	v.cols = newTableColumns(m.prefs, v.resource, columns)
	v.label, v.status, v.query = v.title, "ALL", fluidui.NewProperty("")
	v.sorted = v.update
	if v.history == "" {
		v.history = v.resource + "-search"
	}
	if v.action == "" {
		v.action = "load " + v.resource
	}
}

func (v *listView[T]) load() { v.read(false) }

func (v *listView[T]) refresh() {
	if !v.global { // nodes change too rarely to follow
		v.read(true)
	}
}

func (v *listView[T]) lists() []any { return []any{v} }

// inView is whether the main area shows this list, or the one that it shares a view with.
func (v *listView[T]) inView() bool { return slices.Contains(v.m.view.lists(), any(v)) }

// read lists the resources. A failed background read keeps the rows on screen.
func (v *listView[T]) read(silent bool) {
	if !v.inView() { // something was changed from a view that the user has left since
		return
	}
	seq, ns := v.setLoading(), v.m.namespace
	async(v.w, func() ([]T, error) { return v.fetch(ns) }, func(rows []T, err error) {
		if seq != v.seq || !v.inView() {
			return
		}
		if silent && err != nil {
			v.loading = false
			v.changed()
			return
		}
		v.loaded(rows, err)
	})
}

func (v *listView[T]) setLoading() (seq int) {
	v.seq++
	v.loading = true
	v.changed()
	return v.seq
}

func (v *listView[T]) loaded(rows []T, err error) {
	v.loading, v.failed, v.known = false, err != nil, err == nil && v.m.context != ""
	v.all = rows
	ns := v.m.namespace
	if v.global {
		ns = ""
	}
	v.m.reportIn(v.action, ns, err)
	v.update()
}

// update applies the search, the filter and the order to the rows.
func (v *listView[T]) update() {
	q := strings.ToLower(strings.TrimRight(strings.TrimSpace(v.query.Get()), "*"))
	v.found = v.found[:0]
	if q == "" {
		v.found = append(v.found, v.all...)
	} else {
		for _, item := range v.all {
			if slices.ContainsFunc(v.fields(item), func(field string) bool { return strings.Contains(strings.ToLower(field), q) }) {
				v.found = append(v.found, item)
			}
		}
	}
	var rows []T
	filter := v.filter()
	for _, item := range v.found {
		if v.status == "ALL" && (v.hides == nil || !v.hides(item)) || v.status != "ALL" && filter.matches(item) {
			rows = append(rows, item)
		}
	}
	v.setItems(v.cols.sorted(rows))
	v.changed()
}

func (v *listView[T]) filter() statusFilter[T] {
	for _, f := range v.filters {
		if f.value == v.status {
			return f
		}
	}
	return statusFilter[T]{matches: func(T) bool { return true }}
}

func (v *listView[T]) search(term string) {
	v.m.setField(searchID, v.query, term)
	v.update()
}

func (v *listView[T]) setStatus(status string) {
	v.status = status
	v.update()
}

// changed redraws what is around the rows. All lists use the same regions, so only the one on screen may.
func (v *listView[T]) changed() {
	if v.m.view.lists()[0] != any(v) {
		if v.inView() {
			v.w.redraw("list-title") // the switch between the two lists counts both
		}
		return
	}
	v.w.redraw("list-title", "list-filters", "list-refresh", "list-overlay")
	if v.bodyState() != v.showing {
		v.w.redraw("list-body")
	}
}

func (v *listView[T]) bodyState() string {
	switch {
	case len(v.items) > 0:
		return "rows"
	case v.loading && len(v.all) == 0:
		return "loading"
	}
	title, _, _ := v.message()
	return title
}

func (v *listView[T]) element() fluidui.Element {
	w := v.w
	bar := row(
		w.region("list-title", v.titleElement),
		w.region("list-filters", v.filterElement),
		spacer(),
		row(
			w.clearable(w.historyInput(searchID, v.history, "Search "+v.what, v.query, func(string) { v.update() }), v.query, func(string) { v.update() }).
				Width(fluidui.Px(240)).Height(fluidui.Px(controlH)),
			w.region("list-refresh", func() fluidui.Element {
				if v.loading {
					return fluidui.NewSpinner().Width(fluidui.Px(controlH)).Height(fluidui.Px(controlH)).Padding(8)
				}
				return iconButton("Refresh", lucide.RotateCw, controlH, v.reload)
			}),
			iconButton("Choose columns", lucide.Columns3, controlH, func() { w.openMenuUnder("columns", v.columnMenu()) }).ID("columns"),
		).Gap(8).NoShrink(),
	).Wrap().GapXY(8, 16).Padding(12, 16).NoShrink()
	return stack(
		bar,
		line(w.pal.line, false),
		w.region("list-body", v.body).Grow(1).MinHeight(fluidui.Px(0)),
		w.region("list-overlay", func() fluidui.Element {
			if v.overlay == nil {
				return row()
			}
			return row(v.overlay()...)
		}).Absolute(fluidui.Length{}, fluidui.Px(0), fluidui.Px(16), fluidui.Px(0)).Align(fluidui.AlignCenter),
	).Fill()
}

// reload is what the Refresh button does.
func (v *listView[T]) reload() {
	if v.m.context == "" {
		v.m.start()
		return
	}
	v.m.view.load()
}

// count is the number of resources, or ipc.CountUnknown.
func (v *listView[T]) count() int {
	if len(v.all) == 0 && !v.known {
		return ipc.CountUnknown
	}
	return len(v.all)
}

// ifKnown is the number for a button, which has none while the resources are not known.
func (v *listView[T]) ifKnown(n int) *int {
	if v.count() == ipc.CountUnknown {
		return nil
	}
	return &n
}

func (v *listView[T]) titleElement() fluidui.Element {
	if v.tabs != nil {
		return v.tabs()
	}
	count := ""
	if v.count() != ipc.CountUnknown {
		count = strconv.Itoa(len(v.all))
	}
	if len(v.items) != len(v.all) {
		count = fmt.Sprintf("%d of %d", len(v.items), len(v.all))
	}
	return row(text(v.title, 14, v.w.pal.text).Weight(600), text(count, textBody, v.w.pal.muted)).Gap(8).Height(fluidui.Px(controlH))
}

func (v *listView[T]) filterElement() fluidui.Element {
	var parts []fluidui.Element
	if len(v.filters) > 0 {
		options := []choice{{value: "ALL", label: "All"}}
		for _, f := range v.filters {
			n := 0
			for _, item := range v.found {
				if f.matches(item) {
					n++
				}
			}
			options = append(options, choice{value: f.value, label: f.label, count: v.ifKnown(n), alert: f.alert})
		}
		parts = append(parts, v.w.segmented("Status", options, v.status, v.setStatus))
	}
	if v.extra != nil {
		parts = append(parts, v.extra()...)
	}
	return row(parts...).Gap(16)
}

func (v *listView[T]) body() fluidui.Element {
	v.showing = v.bodyState()
	if v.showing == "rows" {
		return v.table.element()
	}
	if v.showing == "loading" {
		return stack(
			fluidui.NewSpinner().Width(fluidui.Px(24)).Height(fluidui.Px(24)), text("Loading "+v.what+"…", 14, v.w.pal.text),
		).Fill().Align(fluidui.AlignCenter).Gap(12).Padding(64, 16)
	}
	title, label, do := v.message()
	parts := []fluidui.Element{text(title, 14, v.w.pal.text).Weight(500).TextAlign(fluidui.TextAlignCenter)}
	if do != nil {
		parts = append(parts, button(label, fluidui.Outline, noIcon, do))
	} else if label != "" {
		parts = append(parts, text(label, textBody, v.w.pal.muted).TextAlign(fluidui.TextAlignCenter))
	}
	return stack(parts...).Fill().Align(fluidui.AlignCenter).Gap(12).Padding(64, 16)
}

// message is what to say instead of an empty table, and what may help.
func (v *listView[T]) message() (title, button string, do func()) {
	switch {
	case len(v.found) > 0 && v.empty != nil:
		return v.empty()
	case len(v.found) > 0:
		return fmt.Sprintf("No %s is %s", v.one, strings.ToLower(v.filter().label)), "Show all", func() { v.setStatus("ALL") }
	case v.failed && len(v.all) == 0:
		return "Could not load " + v.what, "Try again", v.reload
	case v.m.started && v.m.context == "" && len(v.m.searched) > 0:
		return "No cluster found", "Kermitt looked in " + strings.Join(v.m.searched, ", ") + ". Add a kubeconfig there, then press Refresh.", nil
	case v.m.started && v.m.context == "":
		return "Not connected to a cluster", "Choose a context at the top.", nil
	case strings.TrimRight(strings.TrimSpace(v.query.Get()), "*") != "":
		return fmt.Sprintf("No %s match %q", v.what, strings.TrimSpace(v.query.Get())), "Clear search", func() { v.search("") }
	case !v.global && v.m.namespace != "all":
		return fmt.Sprintf("No %s in %s", v.what, v.m.namespace), "Choose another namespace at the top to look elsewhere.", nil
	}
	return "No " + v.what + " in this cluster", "", nil
}

func (v *listView[T]) key(key fluidui.Key, mods fluidui.Modifiers) bool {
	if key == fluidui.KeySlash && mods == (fluidui.Modifiers{}) {
		return v.w.ui.Focus(searchID) == nil
	}
	return len(v.items) > 0 && v.keyDown(key, mods)
}
