package ui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
)

var filterTypes = []choice{{value: "exclude", label: "Hide"}, {value: "include", label: "Show only"}}

func filterTypeLabel(kind string) string {
	if kind == "include" {
		return "Show only"
	}
	return "Hide"
}

var quickFilters = []filterRule{
	{Type: "exclude", Pattern: "GET /healthz"},
	{Type: "exclude", Pattern: "kube-probe"},
	{Type: "include", Pattern: "ERROR"},
	{Type: "include", Pattern: "WARN"},
}

func colorOptions() []fluidui.SelectOption {
	var all []fluidui.SelectOption
	for _, c := range highlightColors {
		all = append(all, fluidui.SelectOption{Value: c, Label: strings.ToUpper(c[:1]) + c[1:]})
	}
	return all
}

const filtersID = "log-filters"

// filterDialog edits the rules of a log pane, which change the log behind it at once.
type filterDialog struct {
	p   *logPane
	w   *win
	tab string

	kind, scope, color          string
	pattern, name, mark, preset *fluidui.Property[string]
	patternIsRegex, markIsRegex bool
	editing                     string // the ID of the filter being edited
	editText                    *fluidui.Property[string]
	editKind                    string
	editIsRegex                 bool
	saved                       string
}

func (p *logPane) openFilters() {
	text := func() *fluidui.Property[string] { return fluidui.NewProperty("") }
	d := &filterDialog{
		p: p, w: p.w, tab: "filters", kind: "exclude", scope: "workload", color: "cyan", markIsRegex: true,
		pattern: text(), name: text(), mark: text(), preset: text(), editText: text(),
	}
	p.w.open(dialog{id: filtersID, title: "Filters and highlights", width: 760, height: max(420, p.w.ui.Viewport.H*.8), footer: "filters-footer", focus: "filter-pattern", back: d.stopEditing},
		p.w.region("filters-tabs", d.tabs),
		p.w.region("filters-body", d.body).Grow(1).MinHeight(fluidui.Px(0)),
		p.w.region("filters-footer", d.footer))
}

// stopEditing leaves the filter being edited as it was. It reports whether there was one.
func (d *filterDialog) stopEditing() bool {
	was := d.editing != ""
	d.editing = ""
	d.w.redraw("filters-body")
	return was
}

func (d *filterDialog) redraw() { d.w.redraw("filters-tabs", "filters-body", "filters-footer") }

func (d *filterDialog) change(edit func(*logRules)) {
	rules := logRules{filters: slices.Clone(d.p.rules.filters), highlights: slices.Clone(d.p.rules.highlights)}
	edit(&rules)
	d.p.setRules(rules)
	d.redraw()
}

func (d *filterDialog) tabs() fluidui.Element {
	count := func(name string, n int) string { return fmt.Sprintf("%s (%d)", name, n) }
	return row(d.w.segmented("Filters and highlights", []choice{
		{value: "filters", label: count("Filters", len(d.p.rules.filters))},
		{value: "highlights", label: count("Highlights", len(d.p.rules.highlights))},
		{value: "presets", label: count("Presets", len(d.w.prefs.presets()))},
	}, d.tab, d.show))
}

func (d *filterDialog) show(tab string) {
	d.tab, d.editing, d.saved = tab, "", ""
	d.redraw()
}

func (d *filterDialog) canSave() bool {
	return len(d.p.rules.filters)+len(d.p.rules.highlights) > 0
}

func (d *filterDialog) footer() fluidui.Element {
	parts := []fluidui.Element{spacer(), button("Close", fluidui.Outline, noIcon, func() { d.w.close(filtersID) })}
	if d.tab != "presets" && d.canSave() {
		parts = append([]fluidui.Element{button("Save as preset…", fluidui.Ghost, noIcon, func() {
			d.show("presets")
			d.w.post(func() { _ = d.w.ui.Focus("preset-name") })
		})}, parts...)
	}
	return row(parts...).Gap(8)
}

func (d *filterDialog) body() fluidui.Element {
	var parts []fluidui.Element
	switch d.tab {
	case "filters":
		parts = d.filters()
	case "highlights":
		parts = d.highlights()
	default:
		parts = d.presets()
	}
	return d.w.scroll("filters-scroll-"+d.tab, stack(parts...).Gap(20).Padding(2, 12, 2, 2).Fluid()).Fill()
}

func (d *filterDialog) regex(id string, on bool, do func(bool)) fluidui.Element {
	return row(
		fluidui.NewCheckbox(fluidui.CheckboxProps{Checked: on, OnChange: do}).ID(id).AccessibleName("Regex").NoShrink(),
		fluidui.NewLabel("Regex").For(id).FontSize(textBody).Color(d.w.pal.text),
	).Gap(6).NoShrink()
}

// problem says what is wrong with a regular expression, in a region of its own that typing redraws.
func (d *filterDialog) problem(id string, pattern *fluidui.Property[string], isRegex *bool) fluidui.Element {
	return d.w.region(id, func() fluidui.Element {
		if message := regexProblem(pattern.Get()); *isRegex && message != "" {
			return text(message, textBody, d.w.pal.rose)
		}
		return row()
	})
}

// regexNote marks a rule as a regular expression. One saved by an older version may be invalid.
func (d *filterDialog) regexNote(pattern string) fluidui.Element {
	if problem := regexProblem(pattern); problem != "" {
		return text("invalid regex, used as plain text", textBody, d.w.pal.rose).WithTooltip(problem).NoShrink()
	}
	return text("regex", textBody, d.w.pal.muted).NoShrink()
}

// list is the rules in use, or what to do when there are none.
func (d *filterDialog) list(title, empty string, clear func(), rows []fluidui.Element) fluidui.Element {
	heading := []fluidui.Element{text(title, textBody, d.w.pal.text).Weight(600), spacer()}
	if clear != nil && len(rows) > 0 {
		heading = append(heading, button("Delete all", fluidui.Ghost, noIcon, clear).Height(fluidui.Px(smallH)))
	}
	parts := []fluidui.Element{row(heading...).Height(fluidui.Px(smallH))}
	if len(rows) == 0 {
		parts = append(parts, text(empty, textBody, d.w.pal.muted))
	}
	for _, r := range rows {
		parts = append(parts, line(d.w.pal.line, false), r)
	}
	return stack(parts...).Gap(2)
}

func (d *filterDialog) quick(label, hint string, do func()) fluidui.Element {
	e := button(label, fluidui.Outline, lucide.Plus, do).Height(fluidui.Px(smallH))
	if hint != "" {
		e = e.WithTooltip(hint)
	}
	return e
}

func (d *filterDialog) toggle(name string, on bool, do func()) fluidui.Element {
	return fluidui.NewCheckbox(fluidui.CheckboxProps{Checked: on, OnChange: func(bool) { d.w.post(do) }}).AccessibleName(name).NoShrink()
}

// ---- Filters ----

func (d *filterDialog) addFilters(rules ...filterRule) {
	d.change(func(r *logRules) {
		for _, rule := range rules {
			rule.ID, rule.Active = newID("rule"), true
			r.filters = append(r.filters, rule)
		}
	})
}

// changeFilter edits a filter, unless it is gone by now.
func (d *filterDialog) changeFilter(id string, edit func(*filterRule)) {
	d.change(func(r *logRules) {
		if i := slices.IndexFunc(r.filters, func(f filterRule) bool { return f.ID == id }); i >= 0 {
			edit(&r.filters[i])
		}
	})
}

func (d *filterDialog) filters() []fluidui.Element {
	w := d.w
	submit := func() {
		pattern := strings.TrimSpace(d.pattern.Get())
		if pattern == "" || d.patternIsRegex && regexProblem(pattern) != "" {
			return
		}
		w.prefs.remember("log-filter-pattern", pattern)
		w.setField("filter-pattern", d.pattern, "")
		d.addFilters(filterRule{Type: d.kind, Pattern: pattern, IsRegex: d.patternIsRegex})
	}
	placeholder := "ERROR"
	if d.patternIsRegex {
		placeholder = "/(?:healthz|readyz)"
	} else if d.kind == "exclude" {
		placeholder = "GET /healthz"
	}
	field := w.historyInput("filter-pattern", "log-filter-pattern", placeholder, d.pattern, func(string) { w.redraw("filter-problem") }).
		AccessibleName("Lines with this text").WithFontFamily(fluidui.MonospaceFont).Grow(1).MinWidth(fluidui.Px(0))
	onEnter(w, field, submit)
	var common []fluidui.Element
	for _, b := range starterBundles {
		common = append(common, d.quick(b.name, b.description, func() { d.addFilters(b.filters...) }))
	}
	for _, f := range quickFilters {
		common = append(common, d.quick(filterTypeLabel(f.Type)+" "+f.Pattern, "", func() { d.addFilters(f) }))
	}
	var rows []fluidui.Element
	for _, rule := range d.p.rules.filters {
		if rule.ID == d.editing {
			rows = append(rows, d.editFilter(rule.ID))
		} else {
			rows = append(rows, d.filterRow(rule))
		}
	}
	return []fluidui.Element{
		stack(
			text("Lines with this text", textBody, w.pal.text).Weight(500),
			row(
				w.segmented("What to do with the lines", filterTypes, d.kind, func(kind string) { d.kind = kind; d.redraw() }),
				field,
				d.regex("filter-regex", d.patternIsRegex, func(on bool) { d.patternIsRegex = on; d.redraw() }),
				button("Add filter", fluidui.Default, noIcon, submit),
			).Gap(10),
			d.problem("filter-problem", d.pattern, &d.patternIsRegex),
			row(common...).Wrap().Gap(4),
		).Gap(8),
		d.list("Filters in use", "Every line is shown. Add a filter to hide the ones you don't need.",
			func() { d.change(func(r *logRules) { r.filters = nil }) }, rows),
	}
}

func (d *filterDialog) filterRow(rule filterRule) fluidui.Element {
	w := d.w
	parts := []fluidui.Element{
		d.toggle(filterTypeLabel(rule.Type)+" "+rule.Pattern, rule.Active, func() {
			d.changeFilter(rule.ID, func(f *filterRule) { f.Active = !rule.Active })
		}),
		text(filterTypeLabel(rule.Type), textBody, w.pal.muted).Width(fluidui.Px(70)).NoShrink(),
		clipped(rule.Pattern, textBody, w.pal.text).WithFontFamily(fluidui.MonospaceFont),
	}
	if rule.IsRegex {
		parts = append(parts, d.regexNote(rule.Pattern))
	}
	return row(append(parts, spacer(),
		iconButton("Edit filter "+rule.Pattern, lucide.Pencil, smallH, func() {
			d.editing, d.editKind, d.editIsRegex = rule.ID, rule.Type, rule.IsRegex
			d.editText.Set(rule.Pattern)
			w.redraw("filters-body")
			w.post(func() { _ = w.ui.Focus("filter-edit") })
		}),
		iconButton("Delete filter "+rule.Pattern, lucide.Trash, smallH, func() {
			d.change(func(r *logRules) {
				r.filters = slices.DeleteFunc(r.filters, func(f filterRule) bool { return f.ID == rule.ID })
			})
		}))...).Gap(10).Padding(3, 0)
}

func (d *filterDialog) editFilter(id string) fluidui.Element {
	w := d.w
	save := func() {
		pattern := strings.TrimSpace(d.editText.Get())
		if pattern == "" || d.editIsRegex && regexProblem(pattern) != "" {
			return
		}
		d.editing = ""
		d.changeFilter(id, func(f *filterRule) { f.Type, f.Pattern, f.IsRegex = d.editKind, pattern, d.editIsRegex })
	}
	field := fluidui.NewInput(fluidui.InputProps{
		OnChange: func(s string) { d.editText.Set(s); w.redraw("filter-edit-problem") },
	}).BindValue(d.editText).ID("filter-edit").AccessibleName("Text").WithFontFamily(fluidui.MonospaceFont).
		Height(fluidui.Px(controlH)).Grow(1).MinWidth(fluidui.Px(0))
	field.Widget.OnKey = func(key fluidui.Key, _ fluidui.Modifiers) bool {
		if key == fluidui.KeyEnter {
			w.post(save)
		}
		return key == fluidui.KeyEnter
	}
	return stack(
		row(
			w.segmented("What to do with the lines", filterTypes, d.editKind, func(kind string) { d.editKind = kind; w.redraw("filters-body") }),
			field,
			d.regex("filter-edit-regex", d.editIsRegex, func(on bool) { d.editIsRegex = on; w.redraw("filter-edit-problem") }),
			iconButton("Save filter", lucide.Check, controlH, save),
			iconButton("Cancel", lucide.X, controlH, func() { d.stopEditing() }),
		).Gap(8),
		d.problem("filter-edit-problem", d.editText, &d.editIsRegex),
	).Gap(4).Padding(6, 0)
}

// ---- Highlights ----

func (d *filterDialog) addHighlight(rule highlightRule) {
	d.change(func(r *logRules) {
		rule.ID, rule.Active = newID("hl"), true
		r.highlights = append(r.highlights, rule)
	})
}

// changeHighlight edits a highlight, unless it is gone by now.
func (d *filterDialog) changeHighlight(id string, edit func(*highlightRule)) {
	d.change(func(r *logRules) {
		if i := slices.IndexFunc(r.highlights, func(h highlightRule) bool { return h.ID == id }); i >= 0 {
			edit(&r.highlights[i])
		}
	})
}

func (d *filterDialog) highlights() []fluidui.Element {
	w := d.w
	submit := func() {
		pattern := strings.TrimSpace(d.mark.Get())
		if pattern == "" || d.markIsRegex && regexProblem(pattern) != "" {
			return
		}
		name := strings.TrimSpace(d.name.Get())
		w.prefs.remember("log-highlight-pattern", pattern)
		w.prefs.remember("log-highlight-label", name)
		w.setField("highlight-name", d.name, "")
		w.setField("highlight-pattern", d.mark, "")
		d.addHighlight(highlightRule{Name: name, Pattern: pattern, IsRegex: d.markIsRegex, Color: d.color})
	}
	placeholder, help := "timeout", ""
	if d.markIsRegex {
		placeholder, help = "req_id=([a-z0-9-]+)", "With a group in parentheses, only the group is coloured."
	}
	name := w.historyInput("highlight-name", "log-highlight-label", "", d.name, func(string) {}).AccessibleName("Name (optional)").Fluid()
	pattern := w.historyInput("highlight-pattern", "log-highlight-pattern", placeholder, d.mark, func(string) { w.redraw("highlight-problem") }).
		AccessibleName("Text to colour").WithFontFamily(fluidui.MonospaceFont).Fluid()
	onEnter(w, name, submit)
	onEnter(w, pattern, submit)

	// On the console's background, where the colours keep their look in light mode too
	var swatches []fluidui.Element
	for _, o := range colorOptions() {
		dot := row().Justify(fluidui.JustifyCenter).Width(fluidui.Px(24)).Height(fluidui.Px(24)).Radius(12).Background(fluidui.Solid(rgb(highlightInks[o.Value])))
		if o.Value == d.color {
			dot.Children = append(dot.Children, icon(lucide.Check, 16, rgb(0x020617)))
		}
		swatches = append(swatches, w.pressable(dot, o.Label, o.Value == d.color, func() { d.color = o.Value; d.redraw() }))
	}
	var common []fluidui.Element
	for _, h := range quickHighlights {
		common = append(common, d.quick(h.Name, "", func() { d.addHighlight(h) }))
	}
	var rows []fluidui.Element
	for _, rule := range d.p.rules.highlights {
		rows = append(rows, d.highlightRow(rule))
	}
	return []fluidui.Element{
		stack(
			row(
				w.labelled("Name (optional)", name, "").Width(fluidui.Px(180)).NoShrink(),
				w.labelled("Text to colour", pattern, "").Grow(1).MinWidth(fluidui.Px(0)),
				d.regex("highlight-regex", d.markIsRegex, func(on bool) { d.markIsRegex = on; d.redraw() }).Height(fluidui.Px(controlH)),
			).Align(fluidui.AlignEnd).Gap(10),
			text(help, textBody, w.pal.muted),
			d.problem("highlight-problem", d.mark, &d.markIsRegex),
			row(
				row(swatches...).Gap(6).Padding(6).Radius(18).Background(fluidui.Solid(w.pal.terminal)).AccessibleName("Colour"),
				spacer(), button("Add highlight", fluidui.Default, noIcon, submit),
			),
			row(common...).Wrap().Gap(4),
		).Gap(8),
		d.list("Highlights in use", "Nothing is highlighted. Add a highlight to colour text in the lines.",
			func() { d.change(func(r *logRules) { r.highlights = nil }) }, rows),
	}
}

func (d *filterDialog) highlightRow(rule highlightRule) fluidui.Element {
	w, name := d.w, cmp.Or(rule.Name, rule.Pattern)
	parts := []fluidui.Element{
		d.toggle("Highlight "+name, rule.Active, func() {
			d.changeHighlight(rule.ID, func(h *highlightRule) { h.Active = !rule.Active })
		}),
		row(row().Width(fluidui.Px(12)).Height(fluidui.Px(12)).Radius(6).Background(fluidui.Solid(rgb(highlightInks[rule.Color])))).
			Padding(4).Radius(4).Background(fluidui.Solid(w.pal.terminal)).NoShrink(),
	}
	if rule.Name != "" {
		parts = append(parts, text(rule.Name, textBody, w.pal.text).NoShrink())
	}
	parts = append(parts, clipped(rule.Pattern, textBody, w.pal.muted).WithFontFamily(fluidui.MonospaceFont))
	if rule.IsRegex {
		parts = append(parts, d.regexNote(rule.Pattern))
	}
	return row(append(parts, spacer(),
		fluidui.NewSelect(fluidui.SelectProps{Value: rule.Color, Options: colorOptions(), OnChange: func(c string) {
			w.post(func() { d.changeHighlight(rule.ID, func(h *highlightRule) { h.Color = c }) })
		}}).AccessibleName("Colour of "+name).Width(fluidui.Px(104)).Height(fluidui.Px(smallH)).NoShrink(),
		iconButton("Delete highlight "+name, lucide.Trash, smallH, func() {
			d.change(func(r *logRules) {
				r.highlights = slices.DeleteFunc(r.highlights, func(h highlightRule) bool { return h.ID == rule.ID })
			})
		}))...).Gap(10).Padding(3, 0)
}

// ---- Presets ----

func (d *filterDialog) presets() []fluidui.Element {
	w, p := d.w, d.p
	key := workloadKey(p.target, p.kind)
	save := func() {
		name := strings.TrimSpace(d.preset.Get())
		if name == "" || !d.canSave() {
			return
		}
		preset := logPreset{Name: name, Scope: d.scope, Filters: slices.Clone(p.rules.filters), Highlights: slices.Clone(p.rules.highlights)}
		if d.scope != "global" {
			preset.Context, preset.Namespace = p.context, p.namespace
		}
		if d.scope == "workload" {
			preset.WorkloadKey = key
		}
		w.prefs.savePreset(preset)
		w.prefs.remember("log-preset-name", name)
		w.setField("preset-name", d.preset, "")
		d.saved = fmt.Sprintf("Saved preset %q", name)
		d.redraw()
		w.ui.Announce(d.saved)
	}
	note := "Add a filter or a highlight first, then save it here."
	if d.canSave() {
		note = "Saves " + presetSummary(len(p.rules.filters), len(p.rules.highlights)) + "."
	}
	name := w.historyInput("preset-name", "log-preset-name", "", d.preset, func(string) {}).AccessibleName("Preset name").Fluid()
	onEnter(w, name, save)
	var rows []fluidui.Element
	for _, preset := range p.presets() {
		where := "all logs"
		switch preset.Scope {
		case "workload":
			where = cmp.Or(preset.WorkloadKey, "one workload")
		case "workspace":
			where = "namespace " + cmp.Or(preset.Namespace, "all")
			if preset.Context != "" {
				where += " in " + preset.Context
			}
		}
		rows = append(rows, row(
			stack(
				clipped(preset.Name, textBody, w.pal.text),
				clipped(presetSummary(len(preset.Filters), len(preset.Highlights))+", for "+where, textBody, w.pal.muted),
			).Grow(1).MinWidth(fluidui.Px(0)),
			button("Apply", fluidui.Outline, noIcon, func() {
				p.apply(preset)
				w.close(filtersID)
			}).Height(fluidui.Px(smallH)).AccessibleName("Apply "+preset.Name),
			iconButton("Delete preset "+preset.Name, lucide.Trash, smallH, func() {
				w.prefs.deletePreset(preset.ID)
				d.redraw()
			}),
		).Gap(8).Padding(6, 0))
	}
	return []fluidui.Element{
		stack(
			row(
				w.labelled("Preset name", name, "").Grow(1).MinWidth(fluidui.Px(0)),
				w.labelled("Suggest it for", fluidui.NewSelect(fluidui.SelectProps{Value: d.scope, OnChange: func(s string) { d.scope = s }, Options: []fluidui.SelectOption{
					{Value: "workload", Label: "This workload (" + cmp.Or(key, "current") + ")"},
					{Value: "workspace", Label: "This namespace (" + cmp.Or(p.namespace, "all") + ")"},
					{Value: "global", Label: "All logs"},
				}}).AccessibleName("Suggest it for").Height(fluidui.Px(controlH)).Fluid(), "").Width(fluidui.Px(240)).NoShrink(),
				button("Save preset", fluidui.Default, noIcon, save).Disabled(!d.canSave()),
			).Align(fluidui.AlignEnd).Gap(10),
			text(cmp.Or(d.saved, note), textBody, w.pal.muted),
		).Gap(8),
		d.list("Saved presets", "There are no presets yet.", nil, rows),
	}
}
