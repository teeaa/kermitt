package ui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/teeaa/kermitt/pkg/ipc"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
)

const (
	drawerHeightKey = "kermitt_log_drawer_height"
	drawerMin       = 150.0
	drawerMax       = 1400.0
	drawerUsual     = .38 // of the window
	drawerLarge     = .82
	drawerStep      = 24.0
	handleHeight    = 7.0
	tabsFocusID     = "drawer-tab" // the tab in front
)

// drawerTab is a log or a shell in the drawer.
type drawerTab struct {
	id    string
	pane  *logPane // or
	shell *shell
	title string // of a shell; a pane has its own
}

func (t *drawerTab) name() string {
	if t.pane != nil {
		return t.pane.title
	}
	return t.title
}

// drawer is the lower part of the main window, with logs and shells in tabs.
type drawer struct {
	m        *mainWindow
	tabs     []*drawerTab
	active   *drawerTab
	renaming *drawerTab
	newName  *fluidui.Property[string] // typed so far for the tab that is renamed
	clicked  *drawerTab
	clickAt  time.Time
	height   float64
}

func newDrawer(m *mainWindow) *drawer { return &drawer{m: m, newName: fluidui.NewProperty("")} }

func (d *drawer) element() fluidui.Element {
	e := stack(
		d.handle(),
		d.m.region("drawer-tabs", d.tabBar).NoShrink(),
		d.m.region("drawer-body", d.body).MinHeight(fluidui.Px(0)),
		stack().ID("drawer-shells").MinHeight(fluidui.Px(0)),
		d.m.region("drawer-foot", d.foot).NoShrink(),
	).ID("drawer").NoShrink().MinHeight(fluidui.Percent(20)).MaxHeight(fluidui.Percent(85)).Background(fluidui.Solid(fluidui.ColorCard))
	e.Widget.Hidden = true
	return e
}

func (d *drawer) savedHeight() float64 {
	return d.m.prefs.number(drawerHeightKey, drawerMin, drawerMax, d.m.ui.Viewport.H*drawerUsual)
}

// arrange shows the drawer if it has tabs, and in it the tab in front.
func (d *drawer) arrange() {
	box, ok := d.m.ui.Lookup("drawer")
	if !ok {
		return
	}
	box.Hidden = d.active == nil
	if d.height == 0 {
		d.height = d.savedHeight()
	}
	box.Flex.Height = fluidui.Px(d.height)
	isShell := d.active != nil && d.active.shell != nil
	if body, ok := d.m.ui.Lookup("drawer-body"); ok {
		body.Flex.Grow = 1
		if isShell {
			body.Flex.Grow = 0
		}
	}
	if shells, ok := d.m.ui.Lookup("drawer-shells"); ok {
		shells.Hidden, shells.Flex.Grow = !isShell, 1
	}
	for _, t := range d.tabs {
		if t.shell != nil {
			if w, ok := d.m.ui.Lookup(t.shell.id); ok {
				w.Hidden = t != d.active
			}
		}
	}
	d.m.redraw("drawer-tabs", "drawer-body", "drawer-foot")
	d.m.win.view.Invalidate()
}

// ---- Height ----

func (d *drawer) setHeight(h float64, save bool) {
	limit := d.m.ui.Viewport.H
	d.height = max(limit*.2, min(limit*.85, h))
	if save {
		d.m.prefs.setNumber(drawerHeightKey, max(drawerMin, min(drawerMax, float64(int(d.height)))))
	}
	d.arrange()
}

func (d *drawer) large() bool { return d.height >= d.m.ui.Viewport.H*.78 }

func (d *drawer) handle() fluidui.Element {
	name := "Height of the logs"
	h := &heightHandle{d: d, cursor: fluidui.CursorNSResize}
	e := fluidui.NewCustomElement(h, fluidui.CustomElementOptions{Focusable: true, Accessibility: &fluidui.AccessibilityOptions{
		Role: fluidui.AccessibilitySeparator, Label: &name,
	}}).ID("drawer-handle").Height(fluidui.Px(handleHeight)).Fluid().NoShrink()
	e.Widget.CursorOverride = &h.cursor
	return e
}

// heightHandle is the upper edge of the drawer, which can be dragged.
type heightHandle struct {
	d        *drawer
	cursor   fluidui.Cursor
	bounds   fluidui.Rect
	grab     float64 // the pointer's distance from the drawer's lower edge, minus the height
	dragging bool
}

func (h *heightHandle) Measure(fluidui.ElementConstraints) fluidui.ElementSize {
	return fluidui.ElementSize{Height: handleHeight}
}
func (h *heightHandle) Layout(fluidui.ElementSize) {}
func (h *heightHandle) Paint(r *fluidui.Renderer, c fluidui.CustomPaintContext) {
	h.bounds = c.Bounds
	ink, thick := h.d.m.pal.strong, 1.0
	if h.dragging || c.State.Hovered || c.State.Focused {
		ink, thick = h.d.m.pal.accent, 3
	}
	r.Fill(fluidui.Rect{X: c.Bounds.X, Y: c.Bounds.Y, W: c.Bounds.W, H: thick}, 0, ink)
}

func (h *heightHandle) HandleEvent(_ fluidui.CustomElementContext, e fluidui.CustomElementEvent) bool {
	switch e.Kind {
	case fluidui.CustomKeyDown:
		switch e.Key {
		case fluidui.KeyUp:
			h.d.setHeight(h.d.height+drawerStep, true)
		case fluidui.KeyDown:
			h.d.setHeight(h.d.height-drawerStep, true)
		default:
			return false
		}
		return true
	case fluidui.CustomPointer:
		// From where the handle was drawn, as it moves along
		y := h.bounds.Y + e.Pointer.Y
		switch e.Pointer.Phase {
		case fluidui.PointerPress:
			h.dragging, h.grab = true, y+h.d.height
		case fluidui.PointerMove:
			if h.dragging {
				h.d.setHeight(h.grab-y, false)
			}
		case fluidui.PointerRelease, fluidui.PointerCancel:
			h.dragging = false
			h.d.setHeight(h.d.height, true)
		}
		return true
	}
	return false
}

// ---- Tabs ----

func (d *drawer) tabIcon(t *drawerTab) (lucide.Icon, bool) {
	switch {
	case t.shell != nil:
		return lucide.SquareTerminal, t.shell.problem != ""
	case t.pane.problem != "" && t.pane.ended():
		return lucide.TriangleAlert, true
	case t.pane.previous:
		return lucide.Rewind, false
	case !t.pane.at.IsZero():
		return lucide.Clock, false
	case t.pane.kind == "Pod":
		return lucide.FileText, false
	}
	return lucide.Layers, false
}

func (d *drawer) tabBar() fluidui.Element {
	m := d.m
	var tabs []fluidui.Element
	for _, t := range d.tabs {
		if t == d.renaming {
			tabs = append(tabs, d.renameField(t))
			continue
		}
		glyph, bad := d.tabIcon(t)
		ink, mark := m.pal.muted, m.pal.muted
		if t == d.active {
			ink, mark = m.pal.text, m.pal.accent
		}
		if bad {
			mark = m.pal.rose
		}
		if t.pane != nil && t.pane.terminated() {
			ink = m.pal.dim
		}
		e := row(icon(glyph, 14, mark), clipped(t.name(), textBody, ink), iconButton("Close "+t.name(), lucide.X, 20, func() { d.closeTab(t) }).WithTabStop(never)).
			Gap(6).Padding(0, 4, 0, 10).Height(fluidui.Px(30)).MaxWidth(fluidui.Px(260)).MinWidth(fluidui.Px(70)).Radius(6)
		if t == d.active {
			e = e.Background(fluidui.Solid(m.pal.active))
		}
		e = m.pressable(e, t.name(), t == d.active, func() { d.click(t) })
		if t == d.active {
			e.Children[0] = e.Children[0].ID(tabsFocusID)
		}
		e.Widget.OnKey = func(key fluidui.Key, _ fluidui.Modifiers) bool {
			switch key {
			case fluidui.KeyF2:
				m.post(func() { d.rename(t) })
			case fluidui.KeyDelete, fluidui.KeyBackspace:
				m.post(func() { d.closeTab(t) })
			case fluidui.KeyLeft, fluidui.KeyRight:
				step := 1
				if key == fluidui.KeyLeft {
					step = -1
				}
				m.post(func() {
					i := slices.Index(d.tabs, t)
					if i < 0 { // closed meanwhile
						return
					}
					d.show(d.tabs[(i+step+len(d.tabs))%len(d.tabs)])
					m.post(func() { _ = m.ui.Focus(tabsFocusID) })
				})
			default:
				return false
			}
			return true
		}
		tabs = append(tabs, e)
	}
	parts := []fluidui.Element{row(tabs...).Gap(2).Grow(1).MinWidth(fluidui.Px(0)).AccessibleName("Logs and shells")}
	if t := d.active; t != nil && t.pane != nil && t.pane.kind == "Pod" {
		if _, pinned := m.prefs.pinFor(m.context, t.pane.namespace, t.pane.target); pinned {
			parts = append(parts, iconButton("Unpin from sidebar", lucide.PinOff, 28, func() { m.prefs.togglePin(m.context, t.pane.namespace, t.pane.target) }))
		} else {
			parts = append(parts, iconButton("Pin to sidebar", lucide.Pin, 28, func() { m.prefs.togglePin(m.context, t.pane.namespace, t.pane.target) }))
		}
	}
	resize := func(share float64) func() {
		return func() {
			d.setHeight(m.ui.Viewport.H*share, true)
			if d.active != nil && d.active.shell != nil {
				d.active.shell.focus()
			}
		}
	}
	if d.large() {
		parts = append(parts, iconButton("Make smaller", lucide.Minimize2, 28, resize(drawerUsual)))
	} else {
		parts = append(parts, iconButton("Make larger", lucide.Maximize2, 28, resize(drawerLarge)))
	}
	parts = append(parts, iconButton("Close all tabs", lucide.X, 28, d.close))
	return stack(row(parts...).Gap(4).Padding(3, 8), line(m.pal.line, false))
}

// click shows a tab; a double click renames it.
func (d *drawer) click(t *drawerTab) {
	now := time.Now()
	if d.clicked == t && now.Sub(d.clickAt) < doubleClick {
		d.clicked = nil
		d.rename(t)
		return
	}
	d.clicked, d.clickAt = t, now
	d.show(t)
}

func (d *drawer) rename(t *drawerTab) {
	d.renaming = t
	d.newName.Set(t.name())
	d.m.redraw("drawer-tabs")
	d.m.post(func() {
		_ = d.m.ui.Focus("drawer-rename")
		_ = d.m.ui.SetSelection("drawer-rename", 0, len([]rune(t.name())))
	})
}

func (d *drawer) renameField(t *drawerTab) fluidui.Element {
	done := func(save bool) func() {
		return func() {
			if d.renaming != t {
				return
			}
			d.renaming = nil
			if to := strings.TrimSpace(d.newName.Get()); save && to != "" && to != t.name() {
				if t.pane != nil {
					t.pane.title, t.pane.renamed = to, true
					d.m.redraw("log-bar")
				} else {
					t.title = to
				}
			}
			d.m.redraw("drawer-tabs")
		}
	}
	field := fluidui.NewInput(fluidui.InputProps{OnCommit: func(string) { d.m.post(done(true)) }}).BindValue(d.newName).
		ID("drawer-rename").AccessibleName("Name of the tab").Width(fluidui.Px(200)).Height(fluidui.Px(28)).NoShrink()
	events := field.Widget.OnEvent
	field.Widget.OnEvent = func(e fluidui.Event) {
		events(e)
		if e.Type == fluidui.Blur {
			d.m.post(func() {
				if d.m.ui.Focused() != "drawer-rename" { // otherwise it was only drawn again
					done(true)()
				}
			})
		}
	}
	field.Widget.OnKey = func(key fluidui.Key, _ fluidui.Modifiers) bool {
		switch key {
		case fluidui.KeyEnter:
			d.m.post(done(true))
		case fluidui.KeyEscape:
			d.m.post(done(false))
		default:
			return false
		}
		return true
	}
	return field
}

func (d *drawer) show(t *drawerTab) {
	d.m.hideSuggestions() // of the search field that goes, which is not told that it loses the focus
	d.active = t
	if t != nil && t.pane != nil {
		t.pane.drain() // it collected its lines for longer while nobody saw it
	}
	d.arrange()
	if t != nil && t.shell != nil {
		t.shell.focus()
	}
}

func (d *drawer) closeTab(t *drawerTab) {
	if t.pane != nil {
		t.pane.stop()
	} else {
		t.shell.stop()
		t.shell.write("\x1bc") // a reset, which frees its text, as the toolkit keeps the terminal for a while
		_ = d.m.ui.RemoveTree(t.shell.id)
	}
	d.tabs = slices.DeleteFunc(d.tabs, func(o *drawerTab) bool { return o == t })
	if d.clicked == t { // these would keep all its lines
		d.clicked = nil
	}
	if d.renaming == t {
		d.renaming = nil
	}
	if len(d.tabs) == 0 {
		d.show(nil)
	} else if t == d.active {
		d.show(d.tabs[len(d.tabs)-1])
	} else {
		d.arrange()
	}
}

func (d *drawer) close() {
	for _, t := range slices.Clone(d.tabs) {
		d.closeTab(t)
	}
}

func (d *drawer) body() fluidui.Element {
	switch {
	case d.active == nil:
		return row()
	case d.active.shell != nil:
		s := d.active.shell
		return s.bar(func() {
			var containers []string
			for _, c := range s.details {
				containers = append(containers, c.Name)
			}
			if len(containers) == 0 && s.container != "" {
				containers = []string{s.container}
			}
			d.m.openFiles(s.namespace, s.pod, s.container, containers)
		})
	}
	return d.active.pane.element()
}

func (d *drawer) foot() fluidui.Element {
	if d.active == nil || d.active.shell == nil {
		return row()
	}
	return d.m.footer(text("Ctrl+D ends the shell. Shift+F6 moves the focus out of it.", textSmall, d.m.pal.muted), spacer(),
		clipped("Namespace: "+d.active.shell.namespace, textSmall, d.m.pal.muted))
}

// search opens the search field of the log in front.
func (d *drawer) search() bool {
	if d.active == nil || d.active.pane == nil {
		return false
	}
	d.active.pane.openSearch()
	return true
}

func (d *drawer) event(name string, data any) {
	for _, t := range d.tabs {
		if t.shell != nil && t.shell.owns(name) {
			t.shell.event(name, data)
			return // the other shells would keep it while they start
		}
	}
	for _, t := range d.tabs {
		if t.pane != nil {
			t.pane.event(data)
		} else {
			t.shell.event(name, data)
		}
	}
}

// ---- Opening ----

// find shows the tab with an ID, if there is one.
func (d *drawer) find(id string) bool {
	i := slices.IndexFunc(d.tabs, func(t *drawerTab) bool { return t.id == id })
	if i >= 0 {
		d.show(d.tabs[i])
	}
	return i >= 0
}

func (d *drawer) add(id, kind, namespace, target, title string) *logPane {
	p := newLogPane(d.m.win, kind, namespace, target, title)
	t := &drawerTab{id: id, pane: p}
	p.context = d.m.context
	p.active = func() bool { return d.active == t }
	p.changed = func() { d.m.redraw("drawer-tabs") }
	p.popOut = d.m.openLogWindow
	p.pods = func(done func([]ipc.PodSummary, error)) {
		if len(d.m.pods.all) > 0 {
			done(d.m.pods.all, nil)
			return
		}
		ns := d.m.namespace
		async(d.m.win, func() ([]ipc.PodSummary, error) { return d.m.Bridge.GetPods(ns, false) }, done)
	}
	d.tabs = append(d.tabs, t)
	return p
}

// showNew shows the tab that add made, and starts its streams.
func (d *drawer) showNew(p *logPane) {
	p.startAll()
	d.show(d.tabs[len(d.tabs)-1])
}

func (d *drawer) openPod(pod ipc.PodSummary, previous bool) {
	id := "pod/" + pod.Namespace + "/" + pod.Name // a name can have a "-" in it, but no "/"
	live := id
	if previous {
		id += "/prev"
	}
	if d.find(id) {
		return
	}
	p := d.add(id, "Pod", pod.Namespace, pod.Name, pod.Name)
	p.previous, p.text.following = previous, !previous
	if previous {
		t, goLive := d.tabs[len(d.tabs)-1], p.live
		p.live = func() {
			if !d.find(live) {
				t.id = live
				goLive()
				return
			}
			d.active.pane.selectContainer(p.streams[0].Container)
			d.closeTab(t)
		}
	}
	p.add(LogStream{pod.Namespace, pod.Name, firstContainer(pod)}, colorFor(pod.Name))
	d.showNew(p)
	p.loadContainers()
}

func (d *drawer) openCombined(pods []ipc.PodSummary) {
	if len(pods) == 0 {
		return
	}
	keys := make([]string, len(pods))
	for i, p := range pods {
		keys[i] = p.Namespace + "/" + p.Name
	}
	slices.Sort(keys)
	id := "combined-" + strings.Join(keys, ",")
	if d.find(id) {
		return
	}
	title := "Combined (" + podCount(len(pods)) + ")"
	p := d.add(id, "Combined", pods[0].Namespace, title, title)
	p.text.prefixes = true
	p.addPods(pods)
	d.showNew(p)
}

func (p *logPane) addPods(pods []ipc.PodSummary) {
	for i, pod := range pods[:min(maxStreams, len(pods))] {
		p.add(LogStream{pod.Namespace, pod.Name, p.containerOf(pod)}, streamColors[i%len(streamColors)])
	}
}

// openAt shows the lines of some pods around a time. kind and name are the pod or workload that they belong to.
func (d *drawer) openAt(kind, namespace, name, container string, pods []ipc.PodSummary, at time.Time, around time.Duration) {
	id := fmt.Sprintf("at/%s/%s/%s/%s/%d/%s", strings.ToLower(kind), namespace, name, container, at.UnixNano(), around)
	for _, t := range d.tabs {
		if t.id == id && !t.pane.at.IsZero() { // or else the user went on to the live logs in it
			d.show(t)
			t.pane.showMoment()
			return
		}
	}
	p := d.add(id, kind, namespace, name, name)
	p.at, p.around, p.container, p.text.following, p.text.prefixes = at, around, container, false, len(pods) > 1
	p.addPods(pods)
	p.waitFor(pods)
	p.retitle()
	d.showNew(p)
	p.loadContainers()
}

// waitFor remembers the pods for which there are too many.
func (p *logPane) waitFor(pods []ipc.PodSummary) {
	for i, pod := range pods {
		delete(p.others, pod.Name)
		if i >= maxStreams {
			p.others[pod.Name] = podWaiting
		}
	}
}

// openWorkload follows all pods of a workload. container is the one to show of each, or empty for the first.
func (d *drawer) openWorkload(kind, name, namespace, container string) {
	id := "workload/" + strings.ToLower(kind) + "/" + namespace + "/" + name
	if container != "" {
		id += "/" + container
	}
	if d.find(id) {
		return
	}
	p := d.add(id, kind, namespace, name, name+" ("+kind+")")
	p.text.prefixes, p.resolved, p.container = true, false, container
	d.showNew(p)
	async(d.m.win, func() ([]ipc.PodSummary, error) {
		return d.m.Bridge.GetControllerPods(p.context, namespace, kind, name)
	}, func(pods []ipc.PodSummary, err error) {
		if !slices.ContainsFunc(d.tabs, func(t *drawerTab) bool { return t.pane == p }) { // closed
			return
		}
		p.resolved = true
		say := func(message string, isError bool) {
			p.append([]*logLine{newLogLine(logLine{namespace: namespace, pod: name, container: "controller", text: message, isStderr: isError, color: 0x94a3b8})})
		}
		switch {
		case err != nil:
			say(fmt.Sprintf("Could not find the pods of %s %q: %s", kind, name, errorText(err)), true)
		case len(pods) == 0:
			say(fmt.Sprintf("%s %q in namespace %q has no pods now.", kind, name, namespace), false)
		default:
			p.addPods(pods)
			p.waitFor(pods)
			p.retitle()
			p.startAll()
		}
		p.stateChanged()
	})
}

func (d *drawer) openShell(pod ipc.PodSummary) {
	id := "exec/" + pod.Namespace + "/" + pod.Name
	if d.find(id) {
		return
	}
	s := newShell(d.m.win, d.m.context, pod.Namespace, pod.Name, firstContainer(pod))
	t := &drawerTab{id: id, shell: s, title: "Shell: " + pod.Name}
	s.changed = func() {
		d.m.redraw("drawer-tabs")
		if d.active == t {
			d.m.redraw("drawer-body")
		}
	}
	if err := d.m.ui.AddChildTree("drawer-shells", s.element()); err != nil {
		d.m.toast("Could not open the shell: " + errorText(err))
		return
	}
	d.tabs = append(d.tabs, t)
	d.show(t)
	s.loadContainers()
}

// stop ends everything when the window closes.
func (d *drawer) stop() {
	for _, t := range d.tabs {
		if t.pane != nil {
			t.pane.stop()
		} else {
			t.shell.stop()
		}
	}
}
