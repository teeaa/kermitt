package ui

import (
	"cmp"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/teeaa/kermitt/pkg/ipc"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
)

// The parts of a log pane around its text. Only one pane is on screen in a window, so their IDs are fixed.

const (
	logSearchID = "log-search"
	timeMenuID  = "log-time"
	addPodID    = "log-add"
	morePodsID  = "log-pods"
	awayMessage = "These logs are in the context %q. Switch to it in the main window first."
)

// away is whether another cluster is active than the one these logs come from. Restarting would end the
// streams that still run, and the backend would refuse the new ones.
func (p *logPane) away() bool {
	if active := p.w.activeContext(); active != "" && active != p.context {
		p.w.toast(fmt.Sprintf(awayMessage, p.context))
		return true
	}
	return false
}

func (p *logPane) element() fluidui.Element {
	return stack(
		p.w.region("log-bar", p.bar).NoShrink(),
		p.w.region("log-body", p.body).Grow(1).MinHeight(fluidui.Px(0)),
		p.w.region("log-note", p.note).NoShrink(),
		p.w.region("log-foot", p.foot).NoShrink(),
	).Fill()
}

// barButton is a button of the toolbar; on fills it.
func barButton(id, label, hint string, glyph lucide.Icon, on bool, do func()) fluidui.Element {
	variant := fluidui.Ghost
	if on {
		variant = fluidui.Secondary
	}
	return button(label, variant, glyph, do).ID(id).Height(fluidui.Px(smallH)).WithTooltip(hint)
}

func (p *logPane) bar() fluidui.Element {
	w := p.w
	tone, state := p.state()
	parts := []fluidui.Element{w.pal.badge(tone, state).NoShrink()}
	single := len(p.streams) == 1
	if single && len(p.streams[0].details) > 1 {
		details := p.streams[0].details
		options := make([]fluidui.SelectOption, len(details))
		for i, c := range details {
			options[i] = fluidui.SelectOption{Value: c.Name, Label: containerLabel(c)}
		}
		parts = append(parts, fluidui.NewSelect(fluidui.SelectProps{
			Value: cmp.Or(p.streams[0].Container, details[0].Name), Options: options,
			OnChange: func(name string) { w.post(func() { p.selectContainer(name) }) },
		}).Height(fluidui.Px(smallH)).Width(fluidui.Px(190)).AccessibleName("Container").NoShrink())
	}
	if !single || p.streams[0].Pod != p.title || p.hidden[p.streams[0].podKey()] { // the chip is what shows a hidden pod again
		parts = append(parts, p.chips()...)
	}
	if !p.previous && p.at.IsZero() && p.resolved {
		parts = append(parts, barButton("log-add-button", "Add pod", "Show the logs of another pod here too", lucide.Plus, false, p.openAddPod))
	}
	parts = append(parts, spacer())
	if p.finding {
		parts = append(parts, p.searchField()...)
	} else {
		parts = append(parts, iconButton("Search logs (Ctrl+F)", lucide.Search, smallH, p.openSearch))
	}

	rules := p.rules.activeCount()
	filter := cmp.Or(p.rules.preset, "Filter")
	if rules > 0 {
		filter += fmt.Sprintf(" (%d)", rules)
	}
	span := p.span.label
	if p.previous {
		span = "Jump"
	} else if !p.at.IsZero() {
		span = p.at.UTC().Format(time.TimeOnly)
	}
	parts = append(parts,
		barButton("log-filter-button", filter, "Filters and highlights", lucide.SlidersHorizontal, rules > 0, p.openFilterMenu),
		barButton("log-time-button", span, "Time range", lucide.Clock, !p.previous && (p.span != timeRanges[0] || !p.at.IsZero()), p.openTime))
	switch following := p.text.following; {
	case p.ended():
		parts = append(parts, barButton("log-follow", "Bottom", "Jump to the last line", lucide.CircleArrowDown, false, p.toBottom))
	case following:
		parts = append(parts, barButton("log-follow", "Follow", "Following new lines. Click to stop", lucide.CircleArrowDown, true, func() {
			p.text.following = false
			w.redraw("log-bar")
		}))
	default:
		parts = append(parts, barButton("log-follow", "Follow", "Jump to the latest line and follow new ones", lucide.CircleArrowDown, false, p.toBottom))
	}
	parts = append(parts, iconButton("Display options, copy, export and clear", lucide.Ellipsis, smallH, p.openMore).ID("log-more"))
	return row(parts...).Wrap().GapXY(4, 8).Padding(5, 10)
}

func containerLabel(c ipc.ContainerDetail) string {
	if c.Ready || c.State.Status == "running" {
		return c.Name
	}
	return c.Name + " (not ready)"
}

func (p *logPane) toBottom() {
	p.text.following = true
	p.text.y.ScrollTo(p.text.y.Limit())
	p.w.redraw("log-bar")
	p.w.view.Invalidate()
}

func (p *logPane) selectContainer(name string) {
	if len(p.streams) != 1 || p.streams[0].Container == name || p.away() {
		p.w.redraw("log-bar")
		return
	}
	p.stop()
	p.streams[0].Container = name
	p.restart()
}

// ---- Pods ----

// chips are the pods shown, as many as there is room for.
func (p *logPane) chips() []fluidui.Element {
	const chipWidth, others = 230, 640 // about the width of a pod's name, and of what else the bar has
	room := max(1, int(p.w.ui.Viewport.W-others)/chipWidth)
	if p.finding {
		room = max(1, room-1)
	}
	var chips []fluidui.Element
	for i, s := range p.streams {
		if i == room && len(p.streams) > room {
			more := len(p.streams) - room
			chips = append(chips, barButton("log-pods-button", fmt.Sprintf("+ %d more %s", more, plural(more, "pod")), "More pods", lucide.ChevronDown, false, func() { p.openMorePods(room) }))
			break
		}
		chips = append(chips, p.chip(s).Height(fluidui.Px(smallH)).MaxWidth(fluidui.Px(chipWidth)).Border(1, fluidui.Solid(p.w.pal.strong)))
	}
	return chips
}

func (p *logPane) chip(s *podStream) fluidui.Element {
	pal, hidden := p.w.pal, p.hidden[s.podKey()]
	dot, ink := pal.ink(rgb(s.color)), pal.text
	hint := "Hide logs for " + s.Pod
	if hidden {
		dot, ink, hint = fade(dot, .4), pal.dim, "Show logs for "+s.Pod
	}
	name := clipped(s.Pod, textSmall, ink).WithFontFamily(fluidui.MonospaceFont)
	parts := []fluidui.Element{row().Width(fluidui.Px(8)).Height(fluidui.Px(8)).Radius(4).Background(fluidui.Solid(dot)).NoShrink(), name}
	if s.gone {
		parts = append(parts, text("terminated", textSmall, pal.muted).NoShrink())
	}
	if len(p.streams) > 1 {
		parts = append(parts, iconButton("Remove "+s.Pod, lucide.X, 20, func() { p.remove(s) }))
	}
	return p.w.pressable(row(parts...).Gap(6).Padding(0, 4, 0, 8).Radius(6).MinWidth(fluidui.Px(0)), hint, !hidden, func() {
		p.hidden[s.podKey()] = !hidden
		p.refilter()
		p.w.redraw("log-bar", "log-pods-list")
	})
}

func (p *logPane) openMorePods(from int) {
	p.w.openPopover(morePodsID, "log-pods-button", 320, "", p.w.region("log-pods-list", func() fluidui.Element {
		var rows []fluidui.Element
		for _, s := range p.streams[min(from, len(p.streams)):] {
			rows = append(rows, p.chip(s).Height(fluidui.Px(controlH)))
		}
		if len(rows) == 0 { // the toolbar has room for all that are left
			p.w.post(func() { p.w.close(morePodsID) })
		}
		return p.w.scroll("log-pods-scroll", stack(rows...).Padding(4)).Height(fluidui.Px(min(260, float64(len(rows))*controlH+8)))
	}))
}

func (p *logPane) openAddPod() {
	w := p.w
	const listID = "log-add-list"
	var pool []ipc.PodSummary
	loaded, failed, query := false, false, ""
	list := func() fluidui.Element {
		var found []ipc.PodSummary
		shown := make(map[string]bool, len(p.streams))
		for _, s := range p.streams {
			shown[s.podKey()] = true
		}
		q := strings.ToLower(strings.TrimSpace(query))
		for _, pod := range pool {
			if key := podKey(pod); !shown[key] && strings.Contains(strings.ToLower(key), q) {
				found = append(found, pod)
			}
		}
		if len(found) == 0 {
			message := "There are no other pods to add"
			switch {
			case failed:
				message = "Could not load the pods"
			case !loaded:
				message = "Loading pods…"
			case strings.TrimSpace(query) != "":
				message = fmt.Sprintf("No pod matches %q", strings.TrimSpace(query))
			}
			return row(text(message, textBody, w.pal.muted)).Padding(12)
		}
		const limit = 200
		more := len(found) - limit
		var rows []fluidui.Element
		for _, pod := range found[:min(limit, len(found))] {
			rows = append(rows, w.pressable(row(
				clipped(pod.Name, textBody, w.pal.text).WithFontFamily(fluidui.MonospaceFont).Grow(1),
				text(pod.Namespace, textSmall, w.pal.muted).NoShrink(),
			).Gap(8).Padding(0, 8).Height(fluidui.Px(controlH)).Radius(6), "Add "+pod.Name, false, func() {
				w.close(addPodID)
				if p.hidden[podKey(pod)] { // from before it was removed
					delete(p.hidden, podKey(pod))
					p.refilter()
				}
				p.addPod(pod)
			}))
		}
		if more > 0 {
			rows = append(rows, text(fmt.Sprintf("%d more. Type to search.", more), textBody, w.pal.muted).Padding(8))
		}
		return w.scroll("log-add-scroll", stack(rows...).Padding(0, 4, 4, 4)).Height(fluidui.Px(min(240, float64(len(rows))*controlH+4)))
	}
	w.openPopover(addPodID, "log-add-button", 420, "log-add-search",
		row(fluidui.NewInput(fluidui.InputProps{Placeholder: "Search pods", OnChange: func(s string) {
			query = s
			w.redraw(listID)
		}}).ID("log-add-search").AccessibleName("Search pods").Grow(1).Height(fluidui.Px(controlH))).Padding(8),
		w.region(listID, list))
	if open := w.stillOpen(addPodID); open() {
		p.pods(func(pods []ipc.PodSummary, err error) {
			pool, loaded, failed = pods, true, err != nil
			if open() {
				w.redraw(listID)
			}
		})
	}
}

// ---- Search ----

func (p *logPane) openSearch() {
	p.finding = true
	p.w.redraw("log-bar")
	p.w.post(func() { _ = p.w.ui.Focus(logSearchID) })
}

func (p *logPane) closeSearch() {
	p.finding = false
	p.query.Set("")
	p.text.search("")
	p.w.redraw("log-bar")
	p.w.post(func() { _ = p.w.ui.Focus(logTextID) })
}

func (p *logPane) searchField() []fluidui.Element {
	w := p.w
	move := func(step int) {
		p.text.moveMatch(step)
		w.redraw("log-matches")
	}
	find := func(s string) {
		p.text.search(s)
		w.redraw("log-matches")
	}
	field := w.historyInput(logSearchID, "log-search", "Search logs", p.query, find).Height(fluidui.Px(smallH))
	keys := field.Widget.OnKey
	field.Widget.OnKey = func(key fluidui.Key, mods fluidui.Modifiers) bool {
		if key == fluidui.KeyEscape && !w.isOpen(suggestionsID) {
			w.post(p.closeSearch)
			return true
		}
		picking := w.suggested != ""
		handled := keys(key, mods)
		if key == fluidui.KeyEnter && !picking {
			w.post(func() {
				if mods.Shift {
					move(-1)
				} else {
					move(1)
				}
			})
		}
		return handled
	}
	return []fluidui.Element{
		w.clearable(field, p.query, find).Width(fluidui.Px(200)).Height(fluidui.Px(smallH)).NoShrink(),
		w.region("log-matches", func() fluidui.Element {
			p.matched = p.text.status()
			return text(p.matched, textSmall, w.pal.muted).MinWidth(fluidui.Px(64)).Padding(0, 6)
		}).NoShrink(),
		iconButton("Previous match (Shift+Enter)", lucide.ChevronUp, smallH, func() { move(-1) }),
		iconButton("Next match (Enter)", lucide.ChevronDown, smallH, func() { move(1) }),
		iconButton("Close search (Esc)", lucide.X, smallH, p.closeSearch),
	}
}

// ---- Menus ----

func presetSummary(filters, highlights int) string {
	var parts []string
	if filters > 0 {
		parts = append(parts, fmt.Sprintf("%d %s", filters, plural(filters, "filter")))
	}
	if highlights > 0 {
		parts = append(parts, fmt.Sprintf("%d %s", highlights, plural(highlights, "highlight")))
	}
	return cmp.Or(strings.Join(parts, ", "), "Empty")
}

// presets are the saved ones, those that belong to this log first.
func (p *logPane) presets() []logPreset {
	all, key := p.w.prefs.presets(), workloadKey(p.target, p.kind)
	slices.SortStableFunc(all, func(a, b logPreset) int {
		return cmp.Or(
			cmp.Compare(b.relevance(p.context, p.namespace, key), a.relevance(p.context, p.namespace, key)),
			cmp.Compare(b.UpdatedAt, a.UpdatedAt))
	})
	return all
}

func (p *logPane) apply(preset logPreset) {
	p.setRules(preset.rules())
	p.w.toast(fmt.Sprintf("Applied preset %q", preset.Name))
}

func (p *logPane) openFilterMenu() {
	presets := p.presets()
	if len(presets) == 0 {
		p.openFilters()
		return
	}
	items := []menuItem{menuHeading("Presets")}
	for _, preset := range presets {
		items = append(items, menuItem{
			Label: preset.Name + " (" + presetSummary(len(preset.Filters), len(preset.Highlights)) + ")", Kind: fluidui.MenuCheckbox, Checked: preset.Name == p.rules.preset,
			Do: func() { p.apply(preset) },
		})
	}
	p.w.openMenuUnder("log-filter-button", append(items, menuLine, menuItem{Icon: lucide.SlidersHorizontal, Label: "Edit rules…", Do: p.openFilters}))
}

func (p *logPane) openTime() {
	w := p.w
	var content []fluidui.Element
	if !p.previous {
		content = append(content, text("Time range", textSmall, w.pal.muted).Padding(4, 8))
		for _, span := range timeRanges {
			check, chosen := row().Width(fluidui.Px(16)).NoShrink(), span == p.span && p.at.IsZero()
			if chosen {
				check = icon(lucide.Check, 16, w.pal.accent)
			}
			content = append(content, w.pressable(row(check, text(span.label, textBody, w.pal.text)).Gap(8).Padding(0, 8).Height(fluidui.Px(28)).Radius(6), span.label, chosen, func() {
				w.close(timeMenuID)
				if p.away() {
					return
				}
				p.span, p.at = span, time.Time{}
				p.restart()
				w.toast("Time range set to " + span.label)
			}))
		}
		content = append(content, line(w.pal.line, false))
	}
	input := fluidui.NewProperty("")
	jump := func(to string) {
		if to = strings.TrimSpace(to); to != "" {
			w.close(timeMenuID)
			p.jumpTo(to)
		}
	}
	field := w.historyInput("log-jump", "log-jump-timestamp", "14:32:05 or -5m", input, func(string) {}).AccessibleName("Jump to time").Grow(1).MinWidth(fluidui.Px(0))
	onEnter(w, field, func() { jump(input.Get()) })
	var steps []fluidui.Element
	for _, step := range []string{"-1m", "-5m", "-15m", "-1h"} {
		steps = append(steps, button(step, fluidui.Outline, noIcon, func() { jump(step) }).Height(fluidui.Px(smallH)).Grow(1))
	}
	content = append(content,
		text("Jump to time", textSmall, w.pal.muted).Padding(4, 8),
		row(field, button("Jump", fluidui.Secondary, noIcon, func() {
			w.prefs.remember("log-jump-timestamp", input.Get())
			jump(input.Get())
		})).Gap(8).Padding(0, 8),
		row(steps...).Gap(4).Padding(4, 8))
	w.openPopover(timeMenuID, "log-time-button", 300, "log-jump", stack(content...).Gap(2).Padding(6))
}

// onEnter runs do for the Enter key in a history field, after what the field does with it.
func onEnter(w *win, field fluidui.Element, do func()) {
	keys := field.Widget.OnKey
	field.Widget.OnKey = func(key fluidui.Key, mods fluidui.Modifiers) bool {
		picking := w.suggested != ""
		handled := keys(key, mods)
		if key == fluidui.KeyEnter && !picking {
			w.post(do)
		}
		return handled
	}
}

func (p *logPane) jumpTo(input string) {
	if len(p.visible) == 0 {
		p.w.toast("No log lines available to jump to")
		return
	}
	target, ok := parseJumpTime(input, p.visible, time.Now())
	if !ok {
		p.w.toast(fmt.Sprintf("Could not parse timestamp %q (try 14:32:05 or -5m)", input))
		return
	}
	at := nearestRow(p.visible, target)
	if at < 0 {
		p.w.toast("No timestamped log lines found in current view")
		return
	}
	p.text.showRow(at)
	p.w.redraw("log-bar")
	p.w.toast(fmt.Sprintf("Jumped to line %s (%s)", thousands(at+1), p.visible[at].timestamp))
}

// thousands writes a number with separators.
func thousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func (p *logPane) toggle(key string, on *bool) func() {
	return func() {
		*on = !*on
		if key != "" && p.popOut != nil { // a window of its own does not change the setting
			p.w.prefs.set(key, strconv.FormatBool(*on))
		}
		p.text.relayout()
	}
}

func (p *logPane) openMore() {
	n := len(p.visible)
	export := func(format string) menuItem {
		return menuItem{Label: "." + format, Do: func() { p.export(format) }}
	}
	items := []menuItem{
		menuHeading("Display"),
		{Label: "Timestamps", Kind: fluidui.MenuCheckbox, Checked: p.text.timestamps, Do: p.toggle(timestampsKey, &p.text.timestamps)},
		{Label: "Wrap lines", Kind: fluidui.MenuCheckbox, Checked: p.text.wrapped, Do: p.toggle(wrapKey, &p.text.wrapped)},
		{Label: "Pod names", Kind: fluidui.MenuCheckbox, Checked: p.text.prefixes, Do: p.toggle("", &p.text.prefixes)},
		menuLine,
		{Icon: lucide.Copy, Label: fmt.Sprintf("Copy %s %s", thousands(n), plural(n, "line")), Disabled: n == 0, Do: func() {
			lines, prefixes, timestamps := slices.Clone(p.visible), p.text.prefixes, p.text.timestamps
			async(p.w, func() (string, error) { return formatLogs(lines, "log", prefixes, timestamps) }, func(content string, err error) {
				if err != nil {
					p.w.toast("Could not copy the lines: " + errorText(err))
					return
				}
				p.w.copy(content, fmt.Sprintf("Copied %s %s to clipboard", thousands(len(lines)), plural(len(lines), "line")))
			})
		}},
		{Icon: lucide.Download, Label: "Export", Disabled: n == 0, Children: []menuItem{export("log"), export("json"), export("txt")}},
	}
	if p.popOut != nil {
		items = append(items, menuItem{Icon: lucide.ExternalLink, Label: "Open in new window", Do: func() {
			targets := p.targets()
			if len(targets) == 0 {
				p.w.toast("There are no log streams to open in a new window")
				return
			}
			target := LogTarget{Title: p.title, Context: p.context, Streams: targets, Previous: p.previous, Prefixes: p.text.prefixes, At: p.at, Around: p.around}
			if p.isWorkload() {
				target.Kind, target.Name = p.kind, p.target
			}
			p.popOut(target)
		}})
	}
	p.w.openMenuUnder("log-more", append(items, menuLine, menuItem{Icon: lucide.Trash, Label: "Clear logs", Do: p.clear}))
}

func (p *logPane) export(format string) {
	lines, prefixes, timestamps := slices.Clone(p.visible), p.text.prefixes, p.text.timestamps
	name := exportFilename(p.title, format, time.Now())
	async(p.w, func() (string, error) {
		content, err := formatLogs(lines, format, prefixes, timestamps)
		if err != nil {
			return "", err
		}
		return p.w.Bridge.ExportLogsToFile(name, format, content)
	}, func(path string, err error) {
		switch {
		case err != nil:
			slog.Error("[LOGS] Export failed", "error", err)
			p.w.toast("Export failed: " + errorText(err))
		case path != "": // empty when the user cancelled
			p.w.toast(fmt.Sprintf("Exported %s %s to file", thousands(len(lines)), plural(len(lines), "line")))
		}
	})
}

// ---- Around the text ----

func (p *logPane) message(parts ...fluidui.Element) fluidui.Element {
	return stack(parts...).Gap(10).Align(fluidui.AlignCenter).Justify(fluidui.JustifyCenter).Padding(16).Fill().Background(fluidui.Solid(p.w.pal.terminal))
}

// body is the log, or why there is none.
func (p *logPane) body() fluidui.Element {
	c := p.w.pal
	p.showing = p.bodyState()
	switch {
	case len(p.visible) > 0:
		return p.text.element()
	case len(p.lines) > 0:
		return p.message(
			text("All lines are hidden by filters or hidden pods", textBody, c.muted), // the footer counts them
			button("Edit filters", fluidui.Outline, lucide.SlidersHorizontal, p.openFilters))
	case p.problem != "" && p.ended():
		name := p.title
		if len(p.streams) == 1 {
			name = p.streams[0].podKey()
		}
		if p.previous {
			return p.message(
				text("Could not open the previous logs of "+name, textBody, c.text).Weight(600),
				text("This container has not restarted yet, so it has no previous logs.", textBody, c.muted),
				text(p.problem, textSmall, c.muted),
				button("View live logs", fluidui.Default, lucide.FileText, func() {
					if !p.away() {
						p.live()
					}
				}))
		}
		return p.message(
			row(icon(lucide.TriangleAlert, 16, c.rose), text("Could not open the logs of "+name, textBody, c.text).Weight(600)).Gap(8),
			text(p.problem, textBody, c.rose),
			button("Try again", fluidui.Outline, lucide.RotateCw, func() {
				if !p.away() {
					p.restart()
				}
			}))
	case !p.resolved || p.any(streamConnecting):
		return p.message(row(fluidui.NewSpinner().Width(fluidui.Px(16)).Height(fluidui.Px(16)), text("Connecting to "+p.target+"…", textBody, c.muted)).Gap(8))
	case p.ended() && !p.at.IsZero():
		return p.message(text(fmt.Sprintf("There are no log lines around %s. The time range shows the live logs.", clock(p.at)), textBody, c.muted))
	case p.ended():
		return p.message(text("There are no log lines", textBody, c.muted))
	}
	return p.message(text("Waiting for new lines…", textBody, c.muted))
}

// note is an error that came after lines, or for only some of the pods.
func (p *logPane) note() fluidui.Element {
	if p.problem == "" || len(p.lines) == 0 && p.ended() {
		return row()
	}
	label := "The logs stopped: "
	if !p.ended() || !p.at.IsZero() {
		label = "Some logs are missing. "
	}
	return p.w.notice(label+p.problem, toneBad).Radius(0).Padding(6, 12)
}

// counts says how many lines there are, and how many of them are shown.
func (p *logPane) counts() string {
	counts := fmt.Sprintf("%s %s", thousands(len(p.lines)), plural(len(p.lines), "line"))
	if len(p.visible) != len(p.lines) {
		counts = thousands(len(p.visible)) + " of " + counts
	}
	return counts
}

func (p *logPane) foot() fluidui.Element {
	p.counted = p.counts()
	where := "Namespace: " + p.namespace
	if p.popOut == nil {
		where = "Context: " + p.context + " · " + where
	}
	return p.w.footer(text(p.counted, textSmall, p.w.pal.muted), spacer(), clipped(where, textSmall, p.w.pal.muted))
}

func (w *win) footer(parts ...fluidui.Element) fluidui.Element {
	return stack(line(w.pal.line, false), row(parts...).Gap(12).Padding(0, 12).Height(fluidui.Px(24)))
}
