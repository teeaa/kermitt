package ui

import (
	"cmp"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/teeaa/kermitt/pkg/ipc"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
)

// Events that the application sends to the main window with Emit.
const (
	EventOpenAbout    = "menu:open-about"
	EventOpenSettings = "menu:open-settings"
	EventOpenAppLogs  = "menu:open-app-logs"
	EventZoomIn       = "menu:zoom-in"
	EventZoomOut      = "menu:zoom-out"
	EventZoomReset    = "menu:zoom-reset"
	EventFocused      = "main:focused"
	EventHidden       = "main:hidden" // with a bool: whether the window is hidden or minimised
)

const (
	sidebarKey  = "kermitt:sidebar-open"
	resourceKey = "kermitt:active-resource"

	watchRefresh  = 30 * time.Second
	hiddenRefresh = 5 * time.Second
	// Longer than the backend's workloadCacheTTL, so that the read after a change is a live one
	workloadRefresh  = 3500 * time.Millisecond
	namespaceRefresh = 500 * time.Millisecond
	focusRefresh     = 10 * time.Second
)

// resourceView is what the main area shows.
type resourceView interface {
	element() fluidui.Element
	load()        // reads the list again, and says so
	refresh()     // reads it again in the background
	lists() []any // its lists, with the one on screen first
	key(fluidui.Key, fluidui.Modifiers) bool
	describe() ListState
}

type mainWindow struct {
	*win

	context, namespace string
	contexts           []ipc.KubeContext
	namespaces         []ipc.Namespace
	loadingContexts    bool
	loadingNamespaces  bool
	askedNamespaces    map[string]bool // those of pods that made it load the namespaces
	switching          bool            // while a context switch runs, nothing may be changed in a cluster
	started            bool
	searched           []string // the kubeconfig files without any context, if the start found none
	overview           *ipc.ClusterOverview
	health             *ipc.ClusterHealthInfo
	counts             ipc.ClusterConfigCounts
	errors             errorAlerts
	expandedError      string
	monitor            alertMonitor
	appLog             *appLog // nil unless it is open
	forwards           []ipc.PortForward

	resource string
	pods     *podsView
	view     resourceView
	drawer   *drawer

	hidden         bool
	missedRefresh  bool // a full refresh came while the window was hidden
	lastRefresh    time.Time
	lastFocus      time.Time
	restTimer      *time.Timer
	hiddenTimer    *time.Timer
	workloadTimer  *time.Timer
	podTimer       *time.Timer
	namespaceTimer *time.Timer
}

// MainContent is what the main window shows.
func (a *App) MainContent() application.Content {
	return a.content(func(w *win) fluidui.Element {
		m := newMainWindow(w)
		a.mainOpened(m)
		m.start()
		return m.element()
	})
}

func newMainWindow(w *win) *mainWindow {
	m := &mainWindow{win: w, namespace: "all", loadingContexts: true, loadingNamespaces: true, askedNamespaces: map[string]bool{}, counts: ipc.UnknownCounts(), lastRefresh: time.Now()}
	m.resource = w.prefs.choice(resourceKey, "pods", "deployments", "statefulsets", "jobs", "cronjobs", "nodes", "services", "configmaps")
	m.pods = newPodsView(m)
	m.drawer = newDrawer(m)
	m.view = m.newView(m.resource)
	w.events = append(w.events, m.event)
	w.ui.OnKey = m.shortcut
	w.post(m.warnAboutSettings) // once the window is there to show it
	w.closers = append(w.closers, m.drawer.stop, m.stopTimers, m.listenToShells(), m.listenToHidden(), w.prefs.watch(func(key string) {
		w.post(func() {
			switch key {
			case pinsKey, sidebarKey:
				m.redraw("sidebar", "topbar", "drawer-tabs")
			case zoomKey:
				m.redraw("sidebar") // its width follows the zoom
			case environmentsKey:
				m.redraw("topbar", "picker-list")
			case densityKey, quickToolsKey:
				w.view.Invalidate()
			}
		})
	}))
	return m
}

func (m *mainWindow) element() fluidui.Element {
	return row(
		m.region("sidebar", m.sidebar).NoShrink().AlignSelf(fluidui.AlignStretch),
		stack(
			m.region("topbar", m.topbar).NoShrink(),
			m.region("view", func() fluidui.Element { return m.view.element().Fill() }).Grow(1).MinHeight(fluidui.Px(0)),
			m.drawer.element(),
			m.region("problems", m.problems).Absolute(fluidui.Px(56), fluidui.Px(16), fluidui.Length{}, fluidui.Length{}),
		).Grow(1).MinWidth(fluidui.Px(0)).AlignSelf(fluidui.AlignStretch),
	).Fill()
}

// ---- Errors ----

// report shows an error, or takes the one of the same action away when err is nil.
func (m *mainWindow) report(action string, err error) { m.reportIn(action, "", err) }

func (m *mainWindow) reportIn(action, namespace string, err error) {
	before := len(m.errors)
	m.setErrors(m.errors.report(action, namespace, err))
	if err != nil {
		slog.Error("[UI] Could not "+action, "error", err)
		m.ui.AnnounceAccessibility(m.errors[0].title()+". "+m.errors[0].message, true)
	}
	if err != nil || len(m.errors) != before {
		m.redraw("problems")
	}
}

// setErrors changes the alerts. The details of one that is gone are closed, in case it comes back.
func (m *mainWindow) setErrors(all errorAlerts) {
	m.errors = all
	if !slices.ContainsFunc(all, func(a errorAlert) bool { return a.action == m.expandedError }) {
		m.expandedError = ""
	}
}

// ---- Loading ----

func (m *mainWindow) start() {
	m.pods.setLoading()
	async(m.win, m.Bridge.GetInitialState, func(state *ipc.InitialBootstrapState, err error) {
		defer m.RunAgentServer() // only now, so that an agent that opened Kermitt finds something to see
		m.report("connect to Kubernetes", err)
		if err != nil || state == nil {
			m.pods.loaded(nil, err)
			m.loadingContexts, m.loadingNamespaces = false, false
			m.redraw("topbar", "sidebar")
			return
		}
		m.started, m.searched = true, state.SearchedPaths
		m.context, m.namespace = state.ActiveContext, cmp.Or(state.ActiveNamespace, "default")
		m.pods.setPods(state.Pods)
		m.loadNamespaces()
		m.loadContexts()
		m.loadHealth()
		m.scopeChanged()
	})
}

// scopeChanged reloads everything after the context or namespace changed.
func (m *mainWindow) scopeChanged() {
	m.redraw("topbar", "sidebar")
	if m.context == "" {
		m.pods.loaded(nil, nil)
		m.redraw("list-body") // of any view, to say that there is no cluster
		return
	}
	m.loadPods(false)
	m.loadCounts()
	if m.view != resourceView(m.pods) {
		m.view.load()
	}
}

func (m *mainWindow) loadContexts() {
	m.loadingContexts = true
	m.pickerChanged("context")
	async(m.win, m.Bridge.GetContexts, func(all []ipc.KubeContext, err error) {
		m.loadingContexts = false
		if err != nil {
			slog.Warn("[UI] Could not read the contexts", "error", err)
		} else {
			m.contexts = all
		}
		m.pickerChanged("context")
	})
}

func (m *mainWindow) loadNamespaces() {
	if m.context == "" {
		m.loadingNamespaces = false
		return
	}
	m.loadingNamespaces = true
	m.pickerChanged("namespace")
	scope := m.context
	async(m.win, m.Bridge.GetNamespaces, func(all []ipc.Namespace, err error) {
		if scope != m.context {
			return
		}
		m.loadingNamespaces = false
		if err != nil {
			slog.Warn("[UI] Could not read the namespaces", "error", err)
		} else if len(all) > 0 {
			m.namespaces = all
		}
		m.pickerChanged("namespace")
	})
}

func (m *mainWindow) loadOverview() {
	scope := m.context
	async(m.win, m.Bridge.GetClusterOverview, func(o ipc.ClusterOverview, err error) {
		if scope == m.context && err == nil {
			m.overview = &o
			m.redraw("topbar")
		}
	})
}

func (m *mainWindow) loadHealth() {
	if m.context == "" {
		return
	}
	scope := m.context
	m.loadOverview()
	async(m.win, m.Bridge.GetClusterHealthInfo, func(h ipc.ClusterHealthInfo, err error) {
		if scope == m.context && err == nil {
			m.health = &h
			m.redraw("topbar")
		}
	})
}

func (m *mainWindow) loadCounts() {
	if m.context == "" {
		return
	}
	scope, ns := m.context, m.namespace
	async(m.win, func() (ipc.ClusterConfigCounts, error) { return m.Bridge.GetClusterConfigCounts(ns) }, func(c ipc.ClusterConfigCounts, err error) {
		if err != nil {
			slog.Warn("[UI] Could not count the resources", "error", err)
		}
		if scope == m.context && ns == m.namespace {
			m.counts = c
			m.redraw("sidebar")
		}
	})
}

func (m *mainWindow) loadPods(fromWatch bool) {
	if m.context == "" {
		m.start()
		return
	}
	context, ns := m.context, m.namespace
	seq := m.pods.setLoading()
	async(m.win, func() ([]ipc.PodSummary, error) { return m.Bridge.GetPods(ns, fromWatch) }, func(pods []ipc.PodSummary, err error) {
		if seq != m.pods.seq {
			return
		}
		m.pods.loaded(pods, err)
		m.redraw("sidebar")
		if err != nil {
			return
		}
		m.checkAlerts(context+"/"+ns, pods)
		if m.overview != nil { // or else it is still loading, or the user may not list all pods
			m.loadOverview() // so that the number of failing pods follows the list
		}
		if m.loadingNamespaces {
			return
		}
		// Pods in namespaces that the picker does not have yet: the cluster came up after the start. Each is
		// asked for once, as the user may not be allowed to list the namespaces.
		known := map[string]bool{}
		for _, n := range m.namespaces {
			known[n.Name] = true
		}
		ask := false
		for _, p := range pods {
			if !known[p.Namespace] && !m.askedNamespaces[p.Namespace] {
				m.askedNamespaces[p.Namespace], ask = true, true
			}
		}
		if ask {
			m.loadNamespaces()
		}
	})
}

func (m *mainWindow) checkAlerts(scope string, pods []ipc.PodSummary) {
	s := m.prefs.alerts()
	title, message := m.monitor.update(scope, pods, s)
	if title == "" {
		return
	}
	slog.Info("[ALERTS] "+title, "message", message)
	m.alert(s, title, message)
}

// ---- Keeping up with the cluster ----

func (m *mainWindow) event(name string, data any) {
	m.drawer.event(name, data)
	m.appLog.event(name, data)
	switch name {
	case ipc.EventContextsReady:
		if all, ok := data.([]ipc.KubeContext); ok {
			m.contexts, m.loadingContexts = all, false
			m.pickerChanged("context")
		}
	case ipc.EventNamespacesReady:
		if names, ok := data.([]string); ok && len(names) > 0 {
			m.namespaces = make([]ipc.Namespace, len(names))
			for i, n := range names {
				m.namespaces[i].Name = n
			}
			m.loadingNamespaces = false
			m.pickerChanged("namespace")
		}
	case ipc.EventClusterRefresh:
		m.clusterChanged(data == ipc.RefreshFromWatch)
	case ipc.EventResourceChanged:
		if e, ok := data.(ipc.ResourceChangeEvent); ok && e.ResourceType == "namespace" && !m.hidden {
			// The watch starts by adding every namespace there is
			known := slices.ContainsFunc(m.namespaces, func(n ipc.Namespace) bool { return n.Name == e.Name })
			if e.Action != "add" || !known || m.loadingNamespaces {
				m.after(&m.namespaceTimer, namespaceRefresh, m.loadNamespaces)
			}
		}
	case ipc.EventPortForwardsChanged:
		if c, ok := data.(ipc.PortForwardsChanged); ok {
			m.forwardsChanged(c)
		}
	case EventFocused:
		if time.Since(m.lastFocus) >= focusRefresh {
			m.lastFocus = time.Now()
			m.loadContexts()
			m.loadNamespaces()
		}
	case EventOpenAbout:
		m.openAbout()
	case EventOpenSettings:
		m.openSettings()
	case EventOpenAppLogs:
		m.toggleAppLogs()
	case EventZoomIn:
		m.prefs.zoomBy(1)
	case EventZoomOut:
		m.prefs.zoomBy(-1)
	case EventZoomReset:
		m.prefs.zoomBy(0)
	}
}

// after runs fn on the UI thread later, unless timer is already waiting to.
func (m *mainWindow) after(timer **time.Timer, delay time.Duration, fn func()) {
	if *timer != nil {
		return
	}
	var this *time.Timer
	this = time.AfterFunc(delay, func() {
		m.post(func() {
			if *timer == this { // or else it was stopped just after it went off
				*timer = nil
				fn()
			}
		})
	})
	*timer = this
}

func stop(timer **time.Timer) {
	if *timer != nil {
		(*timer).Stop()
		*timer = nil
	}
}

func (m *mainWindow) stopTimers() {
	for _, timer := range []**time.Timer{&m.restTimer, &m.hiddenTimer, &m.workloadTimer, &m.podTimer, &m.namespaceTimer} {
		stop(timer)
	}
}

// clusterChanged follows every change with the pods. The rest is only behind badges and pickers, and
// takes a dozen lists of the whole cluster, so changes that the watch saw reload it now and then.
func (m *mainWindow) clusterChanged(fromWatch bool) {
	if m.context == "" {
		return
	}
	if m.view != resourceView(m.pods) {
		m.after(&m.workloadTimer, workloadRefresh, func() { m.view.refresh() })
	}
	if m.hidden { // nobody sees the pods then, but the alerts are raised from them
		m.missedRefresh = m.missedRefresh || !fromWatch
		m.after(&m.hiddenTimer, hiddenRefresh, func() { m.loadPods(true) })
		return
	}
	m.loadPods(fromWatch)
	if !fromWatch {
		m.refreshRest()
	} else {
		m.after(&m.restTimer, max(0, watchRefresh-time.Since(m.lastRefresh)), m.refreshRest)
	}
}

func (m *mainWindow) refreshRest() {
	stop(&m.restTimer)
	m.lastRefresh = time.Now()
	m.loadCounts()
	m.loadNamespaces()
	m.loadContexts()
	m.loadHealth()
}

// listenToHidden keeps the window working while it is hidden, which post has to know before anything is posted.
func (m *mainWindow) listenToHidden() (stop func()) {
	return m.listen(func(name string, data any) {
		if name == EventHidden {
			hidden := data == true
			m.noFrames.Store(hidden)
			m.post(func() { m.setHidden(hidden) })
		}
	})
}

func (m *mainWindow) setHidden(hidden bool) {
	if m.hidden == hidden {
		return
	}
	m.hidden = hidden
	if !hidden {
		stop(&m.hiddenTimer)
		full := m.missedRefresh
		m.missedRefresh = false
		m.clusterChanged(!full)
	}
}

// ---- Choosing what to see ----

func (m *mainWindow) selectNamespace(ns string) {
	if ns == m.namespace {
		return
	}
	m.namespace = ns
	go func() {
		if err := m.Bridge.SetNamespace(ns); err != nil {
			slog.Warn("[UI] Could not save the namespace", "error", err)
		}
	}()
	m.scopeChanged()
}

// switchContext connects to another cluster. done, if any, is told whether that worked.
func (m *mainWindow) switchContext(name string, done func(error)) {
	if done == nil {
		done = func(error) {}
	}
	if m.switching {
		done(errors.New("another switch to a cluster is still running"))
		return
	}
	m.switching = true
	m.redraw("topbar")
	async(m.win, func() (string, error) {
		if err := m.Bridge.SwitchContext(name); err != nil {
			return "", err
		}
		saved, err := m.Bridge.GetAppSettings()
		if err != nil { // without settings, it is all namespaces
			slog.Warn("[UI] Could not read the saved namespace", "context", name, "error", err)
		}
		return cmp.Or(saved.ContextNamespaces[name], "all"), nil
	}, func(ns string, err error) {
		m.switching = false
		m.report("switch context", err)
		if err != nil {
			m.redraw("topbar", "confirm-footer", "scale-footer", "files-footer") // their buttons were disabled
			done(err)
			return
		}
		// Everything on screen belongs to the previous cluster. Drop it, and what is still loading, so
		// that no action can target something with the same name in the new one.
		m.stopTimers()
		m.closeAll()
		m.drawer.close()
		m.pods.reset()
		m.monitor = alertMonitor{}
		m.overview, m.health, m.namespaces = nil, nil, nil
		m.askedNamespaces = map[string]bool{}
		m.counts, m.errors, m.expandedError = ipc.UnknownCounts(), nil, ""
		m.redraw("problems")
		m.context, m.namespace = name, ns
		m.setView(m.resource)
		m.loadContexts()
		m.loadNamespaces()
		m.loadHealth()
		m.scopeChanged()
		done(nil)
	})
}

func (m *mainWindow) setView(resource string) {
	m.resource = resource
	m.prefs.set(resourceKey, resource)
	stop(&m.workloadTimer)
	m.view = m.newView(resource)
	m.redraw("view", "sidebar")
}

// selectResource shows another kind of resource.
func (m *mainWindow) selectResource(resource string) {
	if m.resource == resource {
		return
	}
	m.setView(resource)
	if m.context != "" && resource != "pods" {
		m.view.load()
	}
}

// showPods shows the pods whose name starts with a pattern.
func (m *mainWindow) showPods(namespace, pattern, status string) {
	m.pods.find(pattern, status)
	m.selectResource("pods")
	if namespace != "" {
		m.selectNamespace(namespace)
	}
}

func (m *mainWindow) selectPin(p pin) {
	show := func(err error) {
		if err == nil {
			m.showPods(p.Namespace, p.PodPattern, "ALL")
		}
	}
	if p.Context != "" && p.Context != m.context {
		m.switchContext(p.Context, show)
		return
	}
	show(nil)
}

func (m *mainWindow) toggleSidebar() {
	open := "true"
	if m.sidebarOpen() {
		open = "false"
	}
	m.prefs.set(sidebarKey, open)
}

func (m *mainWindow) sidebarOpen() bool { return m.prefs.get(sidebarKey) != "false" }

// ---- Shortcuts ----

func (m *mainWindow) shortcut(key fluidui.Key, mods fluidui.Modifiers) bool {
	if mods.Meta || mods.Control {
		switch strings.ToLower(string(key)) {
		case "b":
			m.toggleSidebar()
		case ",", "<":
			m.openSettings()
		case "=", "+":
			m.prefs.zoomBy(1)
		case "-":
			m.prefs.zoomBy(-1)
		case "0":
			m.prefs.zoomBy(0)
		case "l":
			m.toggleAppLogs()
		case "f":
			return len(m.dialogs) == 0 && m.drawer.search()
		default:
			return false
		}
		return true
	}
	if len(m.dialogs) > 0 || m.typing() {
		return false
	}
	return m.view.key(key, mods)
}

// typing is whether keys go to a text field or the shell.
func (w *win) typing() bool {
	f, ok := w.ui.Lookup(w.ui.Focused())
	return ok && (f.Kind == fluidui.InputKind || f.Kind == fluidui.TextareaKind || strings.HasPrefix(f.ID, terminalID))
}
