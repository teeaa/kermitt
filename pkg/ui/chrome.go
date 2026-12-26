package ui

import (
	"bytes"
	"cmp"
	"fmt"
	"image/color"
	"log/slog"
	"slices"
	"strconv"
	"strings"

	"github.com/teeaa/kermitt/pkg/ipc"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
)

// ---- Sidebar ----

var navigation = []struct {
	title string
	items []navItem
}{
	{"Workloads", []navItem{
		{"pods", "Pods", lucide.Box}, {"jobs", "Jobs", lucide.Briefcase}, {"cronjobs", "CronJobs", lucide.CalendarClock},
		{"deployments", "Deployments", lucide.Boxes}, {"statefulsets", "StatefulSets", lucide.Database},
	}},
	{"Cluster and config", []navItem{
		{"nodes", "Nodes", lucide.Server}, {"services", "Services and ingresses", lucide.Network}, {"configmaps", "ConfigMaps and secrets", lucide.FileCog},
	}},
}

type navItem struct {
	resource, label string
	icon            lucide.Icon
}

// count is the number beside a view: "" if it is not known, and such as "5+" if only a part of it is.
func (m *mainWindow) count(resource string) string {
	c := m.counts
	parts := map[string][]int{
		"pods": {len(m.pods.all)}, "jobs": {c.JobCount}, "cronjobs": {c.CronJobCount}, "deployments": {c.DeploymentCount}, "statefulsets": {c.StatefulSetCount},
		"nodes": {c.NodeCount}, "services": {c.ServiceCount, c.IngressCount}, "configmaps": {c.ConfigMapCount, c.SecretCount},
	}[resource]
	total, known := 0, 0
	for _, n := range parts {
		if n != ipc.CountUnknown {
			total += n
			known++
		}
	}
	switch known {
	case 0:
		return ""
	case len(parts):
		return strconv.Itoa(total)
	}
	return strconv.Itoa(total) + "+"
}

func (w *win) appIcon(size float64) fluidui.Element {
	if w.icon == nil {
		icon, err := fluidui.DecodeBitmap(bytes.NewReader(w.Icon))
		if err != nil {
			slog.Warn("[UI] Could not read the app's icon", "error", err)
			return row()
		}
		w.icon = icon
	}
	return fluidui.NewImage(fluidui.ImageProps{Image: w.icon}).Width(fluidui.Px(size)).Height(fluidui.Px(size)).NoShrink()
}

// versionLabel is the version as it stands after the name: v0.1.2, or "version dev" for a build without a number.
func versionLabel(version string) string {
	number := strings.TrimPrefix(version, "v")
	if number == "" || number[0] < '0' || number[0] > '9' {
		return "version " + version
	}
	return "v" + number
}

func (m *mainWindow) sidebar() fluidui.Element {
	if !m.sidebarOpen() {
		return row()
	}
	p := m.pal
	name := row(text("Kermitt", 14, p.text).Weight(600).NoShrink(), clipped(versionLabel(m.Version), textSmall, p.muted)).
		Align(fluidui.AlignBaseline).Gap(6).Grow(1).MinWidth(fluidui.Px(0))
	title := row(m.appIcon(24), name,
		iconButton("Hide sidebar (Ctrl+B)", lucide.PanelLeftClose, controlH, m.toggleSidebar)).
		Gap(8).Height(fluidui.Px(48)).Padding(0, 8, 0, 16).NoShrink()

	pinned := []fluidui.Element{row(text("Pinned", textSmall, p.muted), spacer(), iconButton("New pin", lucide.Plus, smallH, m.newPin)).
		Height(fluidui.Px(controlH)).Padding(0, 0, 0, 8)}
	pins := m.prefs.pins()
	if len(pins) == 0 {
		pinned = append(pinned, text("Pin a pod from its menu to get back to it from here.", textBody, p.muted).Padding(0, 8))
	}
	for _, v := range pins {
		pinned = append(pinned, m.pinElement(v))
	}
	groups := []fluidui.Element{stack(pinned...).Gap(4)}
	for _, g := range navigation {
		items := []fluidui.Element{row(text(g.title, textSmall, p.muted)).Height(fluidui.Px(28)).Padding(0, 8)}
		for _, it := range g.items {
			on, ink, mark := m.resource == it.resource, p.muted, p.muted
			e := row().Gap(10).Height(fluidui.Px(controlH)).Padding(0, 8).Radius(6)
			weight := 400
			if on {
				ink, mark, weight = p.text, p.accent, 500
				e = e.Background(fluidui.Solid(p.hover))
			}
			n := m.count(it.resource)
			e.Children = []fluidui.Element{icon(it.icon, 16, mark), text(it.label, textBody, ink).Weight(weight).Truncate().Grow(1).MinWidth(fluidui.Px(0)), text(n, textBody, p.muted)}
			items = append(items, m.pressable(e, strings.TrimSpace(it.label+" "+n), on, func() { m.selectResource(it.resource) }))
		}
		groups = append(groups, stack(items...))
	}
	return row(
		stack(title, m.scroll("nav", stack(groups...).Fluid().Gap(16).Padding(0, 8, 16, 8)).Grow(1).MinHeight(fluidui.Px(0)).Fluid()).
			Width(fluidui.Px(239*m.prefs.zoom())).Height(fluidui.Percent(100)).Background(fluidui.Solid(p.surface)),
		line(p.line, true),
	).Height(fluidui.Percent(100))
}

func (m *mainWindow) pinElement(v pin) fluidui.Element {
	p := m.pal
	e := row(
		text(cmp.Or(v.Emoji, "📦"), textBody, p.text),
		stack(text(v.Label, textBody, p.text).Weight(500).Truncate(), text(v.Namespace, textSmall, p.muted).Truncate()).Grow(1).MinWidth(fluidui.Px(0)),
		iconButton("Edit pin "+v.Label, lucide.Pencil, smallH, func() { m.editPin(v) }),
		iconButton("Delete pin "+v.Label, lucide.X, smallH, func() { m.prefs.deletePin(v.ID) }),
	).Gap(6).Padding(6, 4, 6, 8).Radius(6).Background(fluidui.Solid(p.pinBackground(v)))
	current := m.context == v.Context && m.namespace == v.Namespace
	if current {
		e = e.Border(1, fluidui.Solid(p.control))
	}
	return m.pressable(e, fmt.Sprintf("%s: %s in %s, %s", v.Label, cmp.Or(v.PodPattern, "*"), v.Namespace, v.Context), current, func() { m.selectPin(v) })
}

func (p palette) pinBackground(v pin) color.NRGBA { return mix(p.surface, rgb(v.rgb()), .18) }

// ---- Top bar ----

func (p palette) environment(env environment) (ink, background color.NRGBA) {
	switch env {
	case envProduction:
		return rgb(0xffffff), rgb(0xb4163f)
	case envStaging:
		return p.amber, p.amberBg
	case envDev:
		return p.emerald, p.emeraldBg
	}
	return p.accent, p.tint()
}

func (w *win) environmentBadge(context string) (fluidui.Element, bool) {
	env, label := w.prefs.environment(context)
	if label == "" {
		return row(), false
	}
	ink, background := w.pal.environment(env)
	return row(text(label, textSmall, ink).Weight(600)).Padding(0, 6).Height(fluidui.Px(18)).Radius(4).Background(fluidui.Solid(background)).NoShrink(), true
}

func (m *mainWindow) topbar() fluidui.Element {
	p := m.pal
	env, _ := m.prefs.environment(m.context)
	background, edge := p.surface, p.control
	if env == envProduction { // seen from any view before anything is changed there
		background, edge = p.roseBg, p.rose
	}
	var parts []fluidui.Element
	if !m.sidebarOpen() {
		parts = append(parts, iconButton("Show sidebar (Ctrl+B)", lucide.PanelLeftOpen, controlH, m.toggleSidebar))
	}

	var context []fluidui.Element
	if b, ok := m.environmentBadge(m.context); ok {
		context = append(context, b)
	}
	context = append(context, clipped(cmp.Or(m.context, "Choose a context"), textBody, p.text).Weight(500).MaxWidth(fluidui.Px(288)))
	parts = append(parts, m.pickerButton("context", m.context, edge, m.switching, context...))
	namespace := m.namespace
	if namespace == "all" {
		namespace = "All namespaces"
	}
	parts = append(parts, m.pickerButton("namespace", namespace, p.control, false, clipped(namespace, textBody, p.text).MaxWidth(fluidui.Px(224))))

	switch {
	case m.switching:
		parts = append(parts, fluidui.NewSpinner().Width(fluidui.Px(16)).Height(fluidui.Px(16)), text("Connecting…", textBody, p.text))
	case m.context != "" && m.health != nil && m.health.Status == "disconnected":
		parts = append(parts, icon(lucide.TriangleAlert, 16, p.rose), text("Not connected", textBody, p.text).WithTooltip(m.health.Error))
	}
	parts = append(parts, spacer())
	if m.overview != nil && m.overview.FailedPods > 0 {
		label := fmt.Sprintf("%d failing %s", m.overview.FailedPods, plural(m.overview.FailedPods, "pod"))
		parts = append(parts, m.pressable(
			row(icon(lucide.TriangleAlert, 16, p.rose), text(label, textBody, p.rose).Weight(500)).Gap(6).Padding(0, 12).Height(fluidui.Px(controlH)).Radius(6).NoShrink(),
			label, false,
			// The number is for the whole cluster, so nothing else may hide any of them
			func() { m.showPods("all", "", "ISSUES") }))
	}
	if len(m.forwards) > 0 {
		parts = append(parts, m.forwardsButton())
	}
	parts = append(parts, iconButton("Settings (Cmd+,)", lucide.Settings, controlH, m.openSettings))
	return stack(
		row(parts...).Gap(8).Height(fluidui.Px(47)).Padding(0, 8, 0, 16).Background(fluidui.Solid(background)),
		line(p.line, false),
	)
}

func plural(n int, one string) string {
	if n == 1 {
		return one
	}
	return one + "s"
}

// ---- Choosing the context and namespace ----

type pickerOption struct{ value, label string }

const pickerID = "picker"

func (m *mainWindow) pickerButton(what, chosen string, edge color.NRGBA, disabled bool, content ...fluidui.Element) fluidui.Element {
	e := row(append(content, icon(lucide.ChevronDown, 16, m.pal.muted))...).Gap(8).Padding(0, 10).Height(fluidui.Px(controlH)).
		Radius(8).Border(1, fluidui.Solid(edge)).MinWidth(fluidui.Px(0)).ID("choose-" + what)
	return m.pressable(e, "Choose "+what+": "+chosen, false, func() {
		if !disabled {
			m.openPicker(what)
		}
	})
}

func (m *mainWindow) pickerOptions(what string) (options []pickerOption, current string, loading bool) {
	if what == "context" {
		for _, c := range m.contexts {
			options = append(options, pickerOption{c.Name, c.Name})
		}
		return options, m.context, m.loadingContexts
	}
	options = append(options, pickerOption{"all", "All namespaces"})
	for _, n := range m.namespaces {
		options = append(options, pickerOption{n.Name, n.Name})
	}
	return options, m.namespace, m.loadingNamespaces
}

func (m *mainWindow) pickerChanged(what string) {
	m.redraw("topbar")
	if m.isOpen(pickerID + what) {
		m.redraw("picker-list", "picker-reload")
	}
}

// openPicker shows a list to search. The focus stays in the field, and the arrow keys move in the list.
func (m *mainWindow) openPicker(what string) {
	for _, other := range []string{"context", "namespace"} {
		if other != what {
			m.close(pickerID + other) // a screen reader can press the button of one while the other is open
		}
	}
	query := ""
	options, current, _ := m.pickerOptions(what)
	at := max(0, slices.IndexFunc(options, func(o pickerOption) bool { return o.value == current }))
	matches := func() []pickerOption {
		all, _, _ := m.pickerOptions(what)
		return slices.DeleteFunc(all, func(o pickerOption) bool {
			return !strings.Contains(strings.ToLower(o.label), strings.ToLower(strings.TrimSpace(query)))
		})
	}
	choose := func(o pickerOption) {
		m.close(pickerID + what)
		if _, current, _ := m.pickerOptions(what); o.value == current {
			return
		}
		if what == "context" {
			m.switchContext(o.value, nil)
		} else {
			m.selectNamespace(o.value)
		}
	}
	reload := m.loadContexts
	if what == "namespace" {
		reload = m.loadNamespaces
	}
	const rowHeight = 34.0
	labelling := "" // the context whose environment is being chosen
	width := 330.0
	if what == "context" {
		width = 460 // for the environments
	}
	list := func() fluidui.Element {
		p := m.pal
		found := matches()
		at = max(0, min(at, len(found)-1))
		_, current, loading := m.pickerOptions(what)
		if len(found) == 0 {
			message := "No " + what + "s"
			if q := strings.TrimSpace(query); q != "" {
				message = fmt.Sprintf("No %s matches %q", what, q)
			} else if loading {
				message = "Loading " + what + "s…"
			}
			return row(text(message, textBody, p.muted)).Padding(4, 12, 12, 12)
		}
		var rows []fluidui.Element
		height := float64(len(found))*rowHeight + 4
		for i, o := range found {
			check := icon(lucide.Check, 16, p.accent)
			if o.value != current {
				check = row().Width(fluidui.Px(16)).NoShrink()
			}
			e := row(check, clipped(o.label, textBody, p.text).Grow(1)).Gap(8).Padding(0, 8).Height(fluidui.Px(rowHeight)).Radius(6).Fluid()
			if what == "context" {
				if b, ok := m.environmentBadge(o.value); ok {
					e.Children = append(e.Children, b)
				}
				e.Children = append(e.Children, iconButton("Set the environment of "+o.label, lucide.Tag, smallH, func() {
					if labelling == o.value {
						labelling = ""
					} else {
						labelling = o.value
					}
					m.redraw("picker-list")
				}).ID("environment-"+strconv.Itoa(i)))
			}
			if i == at {
				e = e.Background(fluidui.Solid(p.hover))
			}
			e = m.pressable(e.ID("option-"+strconv.Itoa(i)), o.label, o.value == current, func() { choose(o) })
			e.Children[0] = e.Children[0].WithTabStop(never) // the arrow keys choose
			rows = append(rows, e)
			if what == "context" && o.value == labelling {
				height += rowHeight + 4
				rows = append(rows, row(m.segmented("Environment of "+o.label, []choice{
					{value: guessEnvironment, label: "Auto"}, {value: string(envProduction), label: "Production"}, {value: string(envStaging), label: "Staging"},
					{value: string(envDev), label: "Development"}, {value: string(envLocal), label: "Local"}, {value: string(envUnknown), label: "None"},
				}, string(m.prefs.chosenEnvironment(o.value)), func(env string) { m.prefs.setEnvironment(o.value, environment(env)) })).
					Height(fluidui.Px(rowHeight+4)).Padding(0, 8).NoShrink())
			}
		}
		return m.scroll("picker-scroll", stack(rows...).Padding(0, 4, 4, 4).Fluid()).Height(fluidui.Px(min(288, height))).Fluid()
	}
	field := fluidui.NewInput(fluidui.InputProps{Placeholder: "Search " + what + "s", OnChange: func(s string) {
		query, at = s, 0
		m.redraw("picker-list")
	}}).ID("picker-search").Grow(1).Height(fluidui.Px(controlH))
	field.Widget.OnKey = func(key fluidui.Key, _ fluidui.Modifiers) bool {
		if key != fluidui.KeyEnter && key != fluidui.KeyDown && key != fluidui.KeyUp {
			return false
		}
		found := matches()
		if at >= len(found) { // empty, or shorter than the list on screen, which is about to be redrawn
			return false
		}
		switch key {
		case fluidui.KeyEnter:
			o := found[at]
			m.post(func() { choose(o) })
		case fluidui.KeyDown, fluidui.KeyUp:
			step := 1
			if key == fluidui.KeyUp {
				step = len(found) - 1
			}
			at = (at + step) % len(found)
			m.redraw("picker-list")
			m.post(func() { _ = m.ui.Reveal("option-" + strconv.Itoa(at)) })
			m.ui.Announce(found[at].label)
		}
		return true
	}
	m.openPopover(pickerID+what, "choose-"+what, width, "picker-search",
		row(field, m.region("picker-reload", func() fluidui.Element {
			if _, _, loading := m.pickerOptions(what); loading {
				return fluidui.NewSpinner().Width(fluidui.Px(controlH)).Height(fluidui.Px(controlH)).Padding(8)
			}
			return iconButton("Reload "+what+"s", lucide.RotateCw, controlH, reload)
		})).Gap(4).Padding(8),
		m.region("picker-list", list),
	)
	reload()
}

// ---- Errors ----

func (m *mainWindow) problems() fluidui.Element {
	if len(m.errors) == 0 {
		return row()
	}
	p := m.pal
	var parts []fluidui.Element
	dismiss := func(keep func(errorAlert) bool) func() {
		return func() {
			m.setErrors(slices.DeleteFunc(slices.Clone(m.errors), func(a errorAlert) bool { return !keep(a) }))
			m.redraw("problems")
		}
	}
	if len(m.errors) > 1 {
		parts = append(parts, button(fmt.Sprintf("Dismiss all %d", len(m.errors)), fluidui.Outline, noIcon, dismiss(func(errorAlert) bool { return false })).AlignSelf(fluidui.AlignEnd))
	}
	for _, a := range m.errors {
		glyph := lucide.TriangleAlert
		if a.forbidden {
			glyph = lucide.ShieldAlert
		}
		content := []fluidui.Element{text(a.title(), textBody, p.text).Weight(600), text(a.message, textBody, p.muted)}
		if a.details != "" {
			open := m.expandedError == a.action
			label, chevron, next := "Show details", lucide.ChevronDown, a.action
			if open {
				label, chevron, next = "Hide details", lucide.ChevronUp, ""
			}
			content = append(content, button(label, fluidui.Ghost, chevron, func() {
				m.expandedError = next
				m.redraw("problems")
			}).Height(fluidui.Px(smallH)).AlignSelf(fluidui.AlignStart))
			if open {
				content = append(content, m.document("problem-details", a.details, 120))
			}
		}
		copied := fmt.Sprintf("[%s]\n%s", a.title(), a.message)
		if a.details != "" {
			copied += "\nDetails: " + a.details
		}
		parts = append(parts, row(
			icon(glyph, 16, p.rose),
			stack(content...).Gap(2).Grow(1).MinWidth(fluidui.Px(0)),
			iconButton("Copy error", lucide.Copy, smallH, func() { m.copy(copied, "Error copied") }),
			iconButton("Dismiss", lucide.X, smallH, dismiss(func(o errorAlert) bool { return o.action != a.action })),
		).Align(fluidui.AlignStart).Gap(8).Padding(12).Radius(8).Background(fluidui.Solid(p.surface)).Border(1, fluidui.Solid(p.rose)))
	}
	return stack(parts...).Gap(8).Width(fluidui.Px(440))
}

// ---- About ----

const repositoryURL = "https://github.com/teeaa/kermitt"

func (m *mainWindow) openAbout() {
	p, shut := m.pal, func() { m.close("about") }
	about := []fluidui.Element{
		m.appIcon(160),
		text("Kermitt", 18, p.text).Weight(600),
		text("Kubernetes desktop app", 14, p.text),
	}
	if m.Version != "" {
		about = append(about, text("Version "+strings.TrimPrefix(m.Version, "v"), 14, p.muted))
	}
	link := button("Kermitt on GitHub", fluidui.Ghost, noIcon, func() {
		if err := application.Get().Browser.OpenURL(repositoryURL); err != nil {
			m.toast("Could not open the browser: " + err.Error())
		}
	})
	link.Widget.Icons.Trailing = lucide.ExternalLink
	m.open(dialog{id: "about", title: "About Kermitt", width: 380, bare: true},
		row(text("About Kermitt", textBody, p.text).Weight(600), spacer(), iconButton("Close", lucide.X, smallH, shut)),
		stack(append(about, row().Height(fluidui.Px(12)), link)...).Align(fluidui.AlignCenter).Gap(4))
	m.ui.Blur() // the first control would look chosen; Tab still starts there
}
