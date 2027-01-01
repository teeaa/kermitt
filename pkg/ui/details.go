package ui

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/teeaa/kermitt/pkg/ipc"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
	"sigs.k8s.io/yaml"
)

// document is text that can be selected and copied, but not edited. Without a height it fills its parent.
func (w *win) document(id, content string, height float64) fluidui.Element {
	e := fluidui.NewTextarea(fluidui.TextareaProps{Value: content}).ID(id).
		WithFontFamily(fluidui.MonospaceFont).FontSize(12).Fluid()
	e.Widget.ReadOnly = true
	if height == 0 {
		return e.Grow(1).MinHeight(fluidui.Px(0))
	}
	return e.Height(fluidui.Px(height)).NoShrink()
}

// documentHeight is enough for a text, up to a limit from which it scrolls.
func documentHeight(content string, columns int, limit float64) float64 {
	lines := 0
	for l := range strings.SplitSeq(content, "\n") {
		lines += 1 + len(l)/columns
	}
	return min(limit, float64(lines)*18+20)
}

const inspectorID = "inspector"

// inspector is a dialog with live data about one thing, in tabs. Each tab is read when it is shown.
type inspector struct {
	m      *mainWindow
	tabs   []*inspectorTab
	active *inspectorTab
	open   func() bool
}

type inspectorTab struct {
	choice
	what string // what it loads
	load func() (tabContent, error)
	tabContent
	err error
	seq int // counts the loads, so that only the latest one is shown
}

type tabContent struct {
	draw func() fluidui.Element
	n    *int   // the number beside the tab's name
	yaml string // for the button that copies it
}

func (m *mainWindow) inspect(title, subtitle, tab string, tabs func(d *inspector) []*inspectorTab) {
	d := &inspector{m: m}
	d.tabs = tabs(d)
	d.active = d.tabs[max(0, slices.IndexFunc(d.tabs, func(t *inspectorTab) bool { return t.value == tab }))]
	content := []fluidui.Element{}
	if len(d.tabs) > 1 {
		content = append(content, m.region("inspector-tabs", d.bar))
	}
	content = append(content, m.region("inspector-body", d.body).Grow(1).MinHeight(fluidui.Px(0)), m.region("inspector-footer", d.footer))
	m.open(dialog{id: inspectorID, title: title, description: subtitle, width: 820, height: max(420, m.ui.Viewport.H*.8), footer: "inspector-footer"}, content...)
	d.open = m.stillOpen(inspectorID)
	d.show(d.active)
}

func (d *inspector) show(t *inspectorTab) {
	d.active, t.tabContent, t.err = t, tabContent{n: t.n}, nil
	d.redraw()
	t.seq++
	seq := t.seq
	async(d.m.win, t.load, func(c tabContent, err error) {
		if d.open() && seq == t.seq {
			t.tabContent, t.err = c, err
			d.redraw()
		}
	})
}

func (d *inspector) redraw() { d.m.redraw("inspector-tabs", "inspector-body", "inspector-footer") }

func (d *inspector) bar() fluidui.Element {
	var options []choice
	for _, t := range d.tabs {
		t.count = t.n
		options = append(options, t.choice)
	}
	return row(d.m.segmented("Details", options, d.active.value, func(value string) {
		for _, t := range d.tabs {
			if t.value == value {
				d.show(t)
			}
		}
	}))
}

func (d *inspector) body() fluidui.Element {
	t, w := d.active, d.m.win
	switch {
	case t.err != nil:
		return w.notice("Could not load "+t.what+": "+errorText(t.err), toneBad)
	case t.draw == nil:
		return row(w.spinner(), text("Loading "+t.what+"…", textBody, w.pal.muted)).Gap(8).Justify(fluidui.JustifyCenter).Padding(32, 0)
	case t.value == "yaml":
		return t.draw()
	}
	return w.scroll("inspector-scroll-"+t.value, t.draw().Padding(2, 12, 2, 2).Fluid()).Fill()
}

func (d *inspector) footer() fluidui.Element {
	parts := []fluidui.Element{spacer(), button("Close", fluidui.Outline, noIcon, func() { d.m.close(inspectorID) })}
	if d.active.value == "yaml" {
		yaml := d.active.yaml
		parts = append([]fluidui.Element{button("Copy YAML", fluidui.Outline, lucide.Copy, func() { d.m.copy(yaml, "Copied YAML to clipboard") }).Disabled(yaml == "")}, parts...)
	}
	return row(parts...).Gap(8)
}

func (w *win) spinner() fluidui.Element {
	return fluidui.NewSpinner().Width(fluidui.Px(16)).Height(fluidui.Px(16)).NoShrink()
}

// ---- Tabs ----

func (d *inspector) yamlTab(kind, namespace, name string) *inspectorTab {
	context := d.m.context
	return &inspectorTab{choice: choice{value: "yaml", label: "YAML"}, what: "YAML", load: func() (tabContent, error) {
		content, err := d.m.Bridge.GetResourceYAML(context, kind, namespace, name)
		if err != nil || kind != "secret" {
			return tabContent{yaml: content, draw: func() fluidui.Element {
				return stack(d.m.document("inspector-yaml", content, 0)).Fill()
			}}, err
		}
		hidden, err := hideSecretValues(content)
		shown := false
		return tabContent{yaml: content, draw: func() fluidui.Element {
			visible := hidden
			if shown {
				visible = content
			}
			return stack(
				row(spacer(), showAllButton(shown, func() {
					shown = !shown
					d.m.redraw("inspector-body")
				}).ID("yaml-reveal")),
				d.m.document("inspector-yaml", visible, 0),
			).Gap(16).Fill()
		}}, err
	}}
}

// hideSecretValues hides the data in the manifest of a secret, and its annotations, as kubectl apply and
// other tools keep copies of the manifest there.
func hideSecretValues(manifest string) (string, error) {
	var secret map[string]any
	if err := yaml.Unmarshal([]byte(manifest), &secret); err != nil {
		return "", err
	}
	metadata, _ := secret["metadata"].(map[string]any)
	for _, values := range []any{secret["data"], metadata["annotations"]} {
		values, _ := values.(map[string]any)
		for key := range values {
			values[key] = "Hidden"
		}
	}
	hidden, err := yaml.Marshal(secret)
	return string(hidden), err
}

func (d *inspector) eventsTab(kind, namespace, name string) *inspectorTab {
	context := d.m.context
	return &inspectorTab{choice: choice{value: "events", label: "Events"}, what: "events", load: func() (tabContent, error) {
		events, err := d.m.Bridge.GetResourceEvents(context, kind, namespace, name)
		n := len(events)
		return tabContent{n: &n, draw: func() fluidui.Element { return d.m.eventList(events) }}, err
	}}
}

func (m *mainWindow) eventList(events []ipc.ResourceEvent) fluidui.Element {
	if len(events) == 0 {
		return text("No recent events. Clusters usually keep events for about an hour.", textBody, m.pal.muted)
	}
	var rows []fluidui.Element
	for _, e := range events {
		reason := text(e.Reason, textBody, m.pal.text).Weight(500)
		if e.Type == "Warning" {
			reason = m.pal.badge(toneBad, e.Reason)
		}
		when := e.Age + " ago"
		if e.Count > 1 {
			when += fmt.Sprintf(", %d times", e.Count)
		}
		parts := []fluidui.Element{
			row(reason, spacer(), text(when, textBody, m.pal.muted).NoShrink(),
				iconButton("Copy event", lucide.Copy, smallH, func() { m.copy(e.Reason+": "+e.Message, "Event copied") })).Gap(8),
			text(e.Message, textBody, m.pal.text),
		}
		if e.Source != "" {
			parts = append(parts, text(e.Source, textBody, m.pal.dim))
		}
		rows = append(rows, stack(parts...).Gap(2).Padding(8, 0), line(m.pal.line, false))
	}
	return stack(rows...)
}

// facts are names with their values. A missing value shows a dash.
func (w *win) facts(items ...[2]string) fluidui.Element {
	var rows []fluidui.Element
	for _, f := range items {
		rows = append(rows, row(
			text(f[0], textBody, w.pal.muted).Width(fluidui.TextPx(120)).NoShrink(),
			text(cmp.Or(f[1], "–"), textBody, w.pal.text).Grow(1).MinWidth(fluidui.Px(0)),
		).Align(fluidui.AlignStart).Gap(8))
	}
	return stack(rows...).Gap(6)
}

// keyValues are labels or annotations.
func (w *win) keyValues(title string, values map[string]string) fluidui.Element {
	heading := text(title, textBody, w.pal.text).Weight(600)
	if len(values) == 0 {
		return stack(heading, text("None", textBody, w.pal.muted)).Gap(4)
	}
	rows := []fluidui.Element{line(w.pal.line, false)}
	for _, key := range slices.Sorted(maps.Keys(values)) {
		half := func(e fluidui.Element) fluidui.Element {
			return e.WithFontFamily(fluidui.MonospaceFont).Grow(1).Basis(fluidui.Px(0)).MinWidth(fluidui.Px(0))
		}
		rows = append(rows, row(
			half(text(key, 12, w.pal.muted)), half(text(values[key], 12, w.pal.text)),
			iconButton("Copy "+key, lucide.Copy, smallH, func() { w.copy(key+"="+values[key], "Copied "+key) }),
		).Align(fluidui.AlignStart).Gap(16).Padding(4, 0), line(w.pal.line, false))
	}
	return stack(heading, stack(rows...)).Gap(6)
}

// ---- Dialogs ----

func (m *mainWindow) openPodDetails(pod ipc.PodSummary, tab string) {
	context, ns, name := m.context, pod.Namespace, pod.Name
	m.inspect(name, "Pod in "+ns, tab, func(d *inspector) []*inspectorTab {
		return []*inspectorTab{
			{choice: choice{value: "containers", label: "Containers"}, what: "containers", load: func() (tabContent, error) {
				all, err := m.Bridge.GetContainerDetails(context, ns, name)
				return tabContent{draw: func() fluidui.Element { return m.containerList(all) }}, err
			}},
			{choice: choice{value: "resources", label: "Resources"}, load: func() (tabContent, error) {
				return tabContent{draw: func() fluidui.Element {
					return m.facts([2]string{"Status", string(pod.Status)}, [2]string{"Node", cmp.Or(pod.NodeName, "Not scheduled yet")},
						[2]string{"IP", pod.IP}, [2]string{"Age", pod.Age},
						[2]string{"CPU request", cmp.Or(pod.CPURequest, "Not set")}, [2]string{"CPU limit", cmp.Or(pod.CPULimit, "Not set")},
						[2]string{"Memory request", cmp.Or(pod.MemoryRequest, "Not set")}, [2]string{"Memory limit", cmp.Or(pod.MemoryLimit, "Not set")})
				}}, nil
			}},
			{choice: choice{value: "metadata", label: "Labels"}, what: "labels", load: func() (tabContent, error) {
				meta, err := m.Bridge.GetResourceMetadata(context, "Pod", ns, name)
				return tabContent{draw: func() fluidui.Element {
					return stack(m.keyValues("Labels", meta.Labels), m.keyValues("Annotations", meta.Annotations)).Gap(24)
				}}, err
			}},
			d.eventsTab("Pod", ns, name),
			d.yamlTab("Pod", ns, name),
		}
	})
}

func (m *mainWindow) containerList(containers []ipc.ContainerDetail) fluidui.Element {
	var rows []fluidui.Element
	for i, c := range containers {
		if i > 0 {
			rows = append(rows, line(m.pal.line, false))
		}
		tone, ready := toneOK, "Ready"
		if !c.Ready {
			tone, ready = toneWarn, "Not ready"
		}
		rows = append(rows, stack(
			row(text(c.Name, textBody, m.pal.text).Weight(600).WithFontFamily(fluidui.MonospaceFont), spacer(), m.pal.badge(tone, ready).NoShrink()).Gap(16),
			m.facts([2]string{"State", cmp.Or(c.State.Status, "Unknown")}, [2]string{"Restarts", strconv.Itoa(int(c.RestartCount))}, [2]string{"Ports", strings.Join(c.Ports, ", ")}),
			row(
				text("Image", textBody, m.pal.muted).Width(fluidui.TextPx(120)).NoShrink(),
				text(c.Image, textBody, m.pal.text).WithFontFamily(fluidui.MonospaceFont).MinWidth(fluidui.Px(0)),
				iconButton("Copy image", lucide.Copy, smallH, func() { m.copy(c.Image, "Copied image to clipboard") }),
			).Gap(8),
		).Gap(6).Padding(12, 0))
	}
	return stack(rows...)
}

func (m *mainWindow) openWorkloadDetails(w workload, tab string) {
	context := m.context
	m.inspect(w.name, w.kind+" in "+w.namespace, tab, func(d *inspector) []*inspectorTab {
		return []*inspectorTab{
			{choice: choice{value: "details", label: "Details"}, what: "labels", load: func() (tabContent, error) {
				meta, err := m.Bridge.GetResourceMetadata(context, w.kind, w.namespace, w.name)
				return tabContent{draw: func() fluidui.Element {
					facts := append([][2]string{{"Status", w.status}, {"Ready pods", fmt.Sprintf("%d/%d", w.ready, w.total)}}, w.facts...)
					if meta.Selector != "" {
						facts = append(facts, [2]string{"Pod selector", meta.Selector})
					}
					return stack(m.facts(facts...), m.keyValues("Labels", meta.Labels)).Gap(24)
				}}, err
			}},
			d.eventsTab(w.kind, w.namespace, w.name),
			d.yamlTab(w.kind, w.namespace, w.name),
		}
	})
}

func (m *mainWindow) openJobDetails(kind, namespace, name, tab string) {
	m.inspect(name, kind+" in "+namespace, tab, func(d *inspector) []*inspectorTab {
		return []*inspectorTab{d.yamlTab(kind, namespace, name), d.eventsTab(kind, namespace, name)}
	})
}

var kindLabels = map[string]string{"node": "Node", "service": "Service", "ingress": "Ingress", "configmap": "ConfigMap", "secret": "Secret"}

func (m *mainWindow) openYAML(kind, namespace, name string) {
	subtitle := kindLabels[kind]
	if namespace != "" {
		subtitle += " in " + namespace
	}
	m.inspect(name, subtitle, "yaml", func(d *inspector) []*inspectorTab { return []*inspectorTab{d.yamlTab(kind, namespace, name)} })
}

// ---- ConfigMaps and secrets ----

func (m *mainWindow) openConfigData(kind, namespace, name string) {
	context, secret, read := m.context, kind == "secret", m.Bridge.GetConfigMapData
	if secret {
		read = m.Bridge.GetSecretData
	}
	m.inspect(name, kindLabels[kind]+" in "+namespace, "data", func(d *inspector) []*inspectorTab {
		return []*inspectorTab{{choice: choice{value: "data", label: "Data"}, what: kindLabels[kind], load: func() (tabContent, error) {
			data, err := read(context, namespace, name)
			if err == nil && data == nil {
				err = errors.New("the cluster returned no data")
			}
			if err != nil {
				return tabContent{}, err
			}
			n := len(data.Values)
			v := &configValues{m: m, data: data, secret: secret, shown: map[string]bool{}, query: fluidui.NewProperty("")}
			return tabContent{draw: v.element, n: &n}, nil
		}}, d.yamlTab(kind, namespace, name)}
	})
}

// configValues shows the entries of a ConfigMap, or those of a secret, which stay hidden until asked for.
type configValues struct {
	m        *mainWindow
	data     *ipc.ConfigData
	secret   bool
	shown    map[string]bool
	shownAll bool
	query    *fluidui.Property[string]
}

// keys are those that match the search. The values of a secret are not searched: a match would tell
// what is in a hidden one.
func (v *configValues) keys() []string {
	q := strings.ToLower(strings.TrimSpace(v.query.Get()))
	return slices.DeleteFunc(slices.Sorted(maps.Keys(v.data.Values)), func(key string) bool {
		return !strings.Contains(strings.ToLower(key), q) && (v.secret || !strings.Contains(strings.ToLower(v.data.Values[key]), q))
	})
}

func (v *configValues) element() fluidui.Element {
	m := v.m
	if len(v.data.Values) == 0 {
		return text("It has no data.", textBody, m.pal.muted)
	}
	placeholder := "Search keys and values"
	if v.secret {
		placeholder = "Search keys"
	}
	return stack(
		row(
			fluidui.NewInput(fluidui.InputProps{Placeholder: placeholder, OnChange: func(s string) {
				v.query.Set(s)
				m.redraw("config-values")
			}}).ID("config-search").BindValue(v.query).Width(fluidui.Px(260)).Height(fluidui.Px(controlH)).AccessibleName(placeholder),
			spacer(),
			m.region("config-reveal", v.revealAll),
		),
		m.region("config-values", v.list),
	).Gap(16)
}

func (v *configValues) revealAll() fluidui.Element {
	if !v.secret {
		return row()
	}
	return row(showAllButton(v.shownAll, func() {
		v.shownAll = !v.shownAll
		v.m.redraw("config-reveal", "config-values")
	}))
}

// showAllButton shows or hides the values of a secret.
func showAllButton(shown bool, toggle func()) fluidui.Element {
	if shown {
		return button("Hide all values", fluidui.Outline, lucide.EyeOff, toggle)
	}
	return button("Show all values", fluidui.Outline, lucide.Eye, toggle)
}

func (v *configValues) list() fluidui.Element {
	p := v.m.pal
	keys := v.keys()
	if len(keys) == 0 {
		return text(fmt.Sprintf("Nothing matches %q", strings.TrimSpace(v.query.Get())), textBody, p.muted)
	}
	binary := make(map[string]bool, len(v.data.BinaryKeys))
	for _, key := range v.data.BinaryKeys {
		binary[key] = true
	}
	var all []fluidui.Element
	for _, key := range keys {
		value := v.data.Values[key]
		size := fmt.Sprintf("%d %s", len(value), plural(len(value), "byte"))
		if binary[key] {
			size = "Binary, shown as base64"
		}
		visible := !v.secret || v.shownAll || v.shown[key]
		heading := []fluidui.Element{
			text(key, textBody, p.text).Weight(600).WithFontFamily(fluidui.MonospaceFont).MinWidth(fluidui.Px(0)),
			text(size, textBody, p.muted).NoShrink(), spacer(),
		}
		if v.secret && !v.shownAll {
			label, glyph := "Show "+key, lucide.Eye
			if visible {
				label, glyph = "Hide "+key, lucide.EyeOff
			}
			heading = append(heading, iconButton(label, glyph, smallH, func() {
				v.shown[key] = !v.shown[key]
				v.m.redraw("config-values")
			}))
		}
		heading = append(heading, iconButton("Copy "+key, lucide.Copy, smallH, func() { v.m.copy(value, "Copied "+key) }))
		var body fluidui.Element
		switch {
		case !visible:
			body = text("Hidden", textBody, p.muted)
		case value == "":
			body = text("Empty", textBody, p.muted)
		default:
			body = v.m.document("config-value-"+key, value, documentHeight(value, 95, 240)).AccessibleName(key)
		}
		all = append(all, stack(row(heading...).Gap(8), body).Gap(4))
	}
	return stack(all...).Gap(16)
}
