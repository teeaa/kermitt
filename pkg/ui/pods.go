package ui

import (
	"cmp"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/teeaa/kermitt/pkg/ipc"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
)

const showCompletedKey = "kermitt:show-completed-pods"

func podCompleted(p ipc.PodSummary) bool {
	s := strings.ToLower(string(p.Status))
	return s == "completed" || s == "succeeded"
}

func podHasIssue(p ipc.PodSummary) bool { return p.Status.Failing() }

func podTone(p ipc.PodSummary) statusTone {
	switch {
	case podHasIssue(p):
		return toneBad
	case p.Status == ipc.PodPhaseRunning || podCompleted(p):
		return toneOK
	}
	return toneBusy
}

var statusSeverity = map[ipc.PodPhase]int{
	"CrashLoopBackOff": 10, "Failed": 9, "Error": 8, "Pending": 7, "ContainerCreating": 6, "Running": 5, "Succeeded": 4, "Completed": 3,
}

// millicores reads an amount of CPU as Kubernetes writes it. Without one it is -1, to sort first.
func millicores(s string) float64 {
	s = strings.TrimSpace(s)
	switch {
	case strings.HasSuffix(s, "m"):
		return amount(s[:len(s)-1], 1)
	case strings.HasSuffix(s, "u"):
		return amount(s[:len(s)-1], 1e-3)
	case strings.HasSuffix(s, "n"):
		return amount(s[:len(s)-1], 1e-6)
	}
	return amount(s, 1000)
}

// memoryBytes reads an amount of memory as Kubernetes writes it.
func memoryBytes(s string) float64 {
	s = strings.TrimSpace(s)
	switch {
	case strings.HasSuffix(s, "Ki"):
		return amount(s[:len(s)-2], 1<<10)
	case strings.HasSuffix(s, "Mi"):
		return amount(s[:len(s)-2], 1<<20)
	case strings.HasSuffix(s, "Gi"):
		return amount(s[:len(s)-2], 1<<30)
	case strings.HasSuffix(s, "Ti"):
		return amount(s[:len(s)-2], 1<<40)
	}
	return amount(s, 1)
}

func amount(number string, scale float64) float64 {
	if number == "" { // common, and the error of ParseFloat is slow to make
		return -1
	}
	n, err := strconv.ParseFloat(number, 64)
	if err != nil {
		return -1
	}
	return n * scale
}

// compareReady orders by the share that is ready, then by how many.
func compareReady(readyA, totalA, readyB, totalB int) int {
	share := func(ready, total int) float64 { return float64(ready) / float64(max(1, total)) }
	return cmp.Or(cmp.Compare(share(readyA, totalA), share(readyB, totalB)), cmp.Compare(readyA, readyB))
}

func cpuLimit(p ipc.PodSummary) string    { return cmp.Or(p.CPULimit, p.CPURequest) }
func memoryLimit(p ipc.PodSummary) string { return cmp.Or(p.MemoryLimit, p.MemoryRequest) }

func compareBy[T any, K cmp.Ordered](key func(T) K) func(a, b T) int {
	return func(a, b T) int { return cmp.Compare(key(a), key(b)) }
}

var podColumns = []column[ipc.PodSummary]{
	{key: "status", label: "Status", width: 190, minWidth: 80, text: func(p ipc.PodSummary) string { return string(p.Status) },
		compare: func(a, b ipc.PodSummary) int {
			return cmp.Or(cmp.Compare(statusSeverity[a.Status], statusSeverity[b.Status]), cmp.Compare(a.Status, b.Status))
		}},
	{key: "name", label: "Name", width: 280, minWidth: 120, required: true, text: func(p ipc.PodSummary) string { return p.Name }},
	{key: "namespace", label: "Namespace", width: 130, minWidth: 80, text: func(p ipc.PodSummary) string { return p.Namespace }},
	{key: "ready", label: "Ready", width: 90, minWidth: 70, align: fluidui.TextAlignEnd,
		text: func(p ipc.PodSummary) string { return fmt.Sprintf("%d/%d", p.ReadyContainers, p.TotalContainers) },
		compare: func(a, b ipc.PodSummary) int {
			return compareReady(a.ReadyContainers, a.TotalContainers, b.ReadyContainers, b.TotalContainers)
		}},
	{key: "restarts", label: "Restarts", width: 90, minWidth: 70, align: fluidui.TextAlignEnd,
		text: func(p ipc.PodSummary) string { return strconv.Itoa(int(p.RestartCount)) }, compare: compareBy(func(p ipc.PodSummary) int32 { return p.RestartCount })},
	{key: "age", label: "Age", width: 80, minWidth: 65, text: func(p ipc.PodSummary) string { return p.Age }, compare: byAge(func(p ipc.PodSummary) string { return p.Age })},
	{key: "cpu", label: "CPU", width: 130, minWidth: 80, text: func(p ipc.PodSummary) string { return usage(p.CPUUsage, cpuLimit(p)) },
		compare: compareBy(func(p ipc.PodSummary) float64 { return millicores(cmp.Or(p.CPUUsage, cpuLimit(p))) })},
	{key: "memory", label: "Memory", width: 150, minWidth: 80, text: func(p ipc.PodSummary) string { return usage(p.MemoryUsage, memoryLimit(p)) },
		compare: compareBy(func(p ipc.PodSummary) float64 { return memoryBytes(cmp.Or(p.MemoryUsage, memoryLimit(p))) })},
	{key: "ip", label: "IP", width: 125, minWidth: 80, text: func(p ipc.PodSummary) string { return p.IP }},
	{key: "node", label: "Node", width: 150, minWidth: 80, text: func(p ipc.PodSummary) string { return p.NodeName }},
	{key: "logs", label: "Quick tools", width: 180, minWidth: 120, unsortable: true, text: func(ipc.PodSummary) string { return "Quick tools" }},
}

// usage is what a pod uses now, and after the slash what it may use.
func usage(used, limit string) string {
	s := cmp.Or(used, "–")
	if limit != "" {
		s += " / " + limit
	}
	return s
}

func podKey(p ipc.PodSummary) string { return p.Namespace + "/" + p.Name }

type podsView struct {
	*listView[ipc.PodSummary]
	scope string // the context and namespace that the rows are from
	known bool   // the last read worked, so no rows means no pods
}

func newPodsView(m *mainWindow) *podsView {
	v := &podsView{}
	v.listView = &listView[ipc.PodSummary]{
		title: "Pods", what: "pods", one: "pod", resource: "pods",
		fields: func(p ipc.PodSummary) []string { return []string{p.Name, p.Namespace, p.IP, p.NodeName} },
		filters: []statusFilter[ipc.PodSummary]{
			{value: "RUNNING", label: "Running", matches: func(p ipc.PodSummary) bool { return p.Status == ipc.PodPhaseRunning }},
			{value: "ISSUES", label: "Issues", matches: podHasIssue, alert: true},
			{value: "PENDING", label: "Pending", matches: func(p ipc.PodSummary) bool { return p.Status == ipc.PodPhasePending }},
			{value: "COMPLETED", label: "Completed", matches: podCompleted},
		},
		hides:   func(p ipc.PodSummary) bool { return podCompleted(p) && m.prefs.get(showCompletedKey) != "true" },
		extra:   v.completedSwitch,
		empty:   v.nothingLeft,
		overlay: v.selectionBar,
		table: &table[ipc.PodSummary]{
			key: podKey, name: func(p ipc.PodSummary) string { return p.Name },
			look: v.podLook, buttons: v.tools, menu: v.podMenu,
			open:        func(p ipc.PodSummary) { m.drawer.openPod(p, false) },
			inspect:     func(p ipc.PodSummary) { m.openPodDetails(p, "containers") },
			openOnClick: true, selected: map[string]bool{},
			onSelect: func() { m.redraw("list-overlay") },
		},
	}
	v.init(m, podColumns)
	return v
}

// load and refresh read the pods for the whole window, which counts them and raises alerts from them.
func (v *podsView) load()    { v.m.loadPods(false) }
func (v *podsView) refresh() { v.m.loadPods(true) }

func (v *podsView) setPods(pods []ipc.PodSummary) {
	v.scope = v.m.context + "/" + v.m.namespace
	v.all = pods
	v.update()
}

func (v *podsView) loaded(pods []ipc.PodSummary, err error) {
	// Rows that are a little old are more use than none, but those of another namespace are wrong
	if scope := v.m.context + "/" + v.m.namespace; err != nil && v.scope == scope {
		pods = v.all
	} else {
		v.scope = scope
	}
	v.known = err == nil && v.m.context != ""
	if err == nil || v.m.context != "" {
		v.listView.loaded(pods, err)
		return
	}
	v.loading, v.failed, v.all = false, true, nil // start reports this error
	v.update()
}

func (v *podsView) reset() {
	v.seq++ // drops what is still loading
	clear(v.selected)
	v.all, v.known = nil, false
	v.update()
}

// count is the number of pods, or ipc.CountUnknown.
func (v *podsView) count() int {
	if len(v.all) == 0 && !v.known {
		return ipc.CountUnknown
	}
	return len(v.all)
}

func (v *podsView) find(pattern, status string) {
	v.status = status
	v.search(pattern)
}

func (v *podsView) setShowCompleted(show bool) {
	v.m.prefs.set(showCompletedKey, strconv.FormatBool(show))
	v.update()
}

func (v *podsView) completedSwitch() []fluidui.Element {
	if v.status != "ALL" {
		return nil
	}
	for _, p := range v.found {
		if podCompleted(p) {
			return []fluidui.Element{v.w.checkbox("Include completed", v.m.prefs.get(showCompletedKey) == "true", v.setShowCompleted)}
		}
	}
	return nil
}

// nothingLeft is for when pods were found, but the filter shows none of them.
func (v *podsView) nothingLeft() (title, button string, do func()) {
	showAll := func() { v.setStatus("ALL") }
	switch v.status {
	case "ALL":
		return "Every pod here has completed", "Show completed pods", func() { v.setShowCompleted(true) }
	case "ISSUES":
		return "No pod has issues", "Show all", showAll
	}
	return "No pod is " + strings.ToLower(v.filter().label), "Show all", showAll
}

func (v *podsView) selectionBar() []fluidui.Element {
	pods := v.selection()
	if len(pods) < 2 {
		return nil
	}
	return []fluidui.Element{spacer(), row(
		button(fmt.Sprintf("View combined logs (%d)", len(pods)), fluidui.Default, noIcon, func() { v.m.drawer.openCombined(pods) }),
		button("Clear selection", fluidui.Ghost, noIcon, func() {
			clear(v.selected)
			v.m.redraw("list-overlay")
		}),
	).Gap(4).Padding(6).Radius(8).Background(fluidui.Solid(v.w.pal.surface)).Border(1, fluidui.Solid(v.w.pal.control)), spacer()}
}

func (v *podsView) podLook(col string, p ipc.PodSummary) cellLook {
	pal := v.w.pal
	warn := cellLook{ink: pal.amber, bold: true}
	switch col {
	case "status":
		return cellLook{tone: podTone(p)}
	case "ready":
		if p.ReadyContainers != p.TotalContainers && !podCompleted(p) {
			return warn
		}
	case "restarts":
		if p.RestartCount > 0 {
			return warn
		}
	case "cpu":
		return cellLook{hint: usageHint(p.CPUUsage, p.CPURequest, p.CPULimit)}
	case "memory":
		return cellLook{hint: usageHint(p.MemoryUsage, p.MemoryRequest, p.MemoryLimit)}
	case "ip":
		return cellLook{mono: true}
	}
	return cellLook{}
}

func usageHint(used, request, limit string) string {
	return fmt.Sprintf("Uses %s. Requests %s, limited to %s.", cmp.Or(used, "an unknown amount"), cmp.Or(request, "nothing"), cmp.Or(limit, "nothing"))
}

func (v *podsView) tools(col string, p ipc.PodSummary) []rowButton {
	if col != "logs" {
		return nil
	}
	var all []rowButton
	for _, t := range v.m.prefs.quickTools() {
		all = append(all, rowButton{icon: t.icon, name: t.label, danger: t.id == "kill", disabled: t.destructive && v.m.switching, do: func() { v.m.runTool(t.id, p) }})
	}
	return all
}

func (m *mainWindow) runTool(id string, p ipc.PodSummary) {
	switch id {
	case "logs":
		m.drawer.openPod(p, false)
	case "details":
		m.openPodDetails(p, "containers")
	case "exec":
		m.drawer.openShell(p)
	case "restart":
		m.confirm(confirmation{
			title: "Restart pod", namespace: p.Namespace, name: p.Name,
			description: "The pod shuts down and its controller starts a replacement. A pod without a controller cannot be restarted.",
			run: func(context string, _ bool) (string, error) {
				return fmt.Sprintf("Pod %q restarted. Its replacement is starting.", p.Name), m.Bridge.RestartPod(context, p.Namespace, p.Name)
			},
			done: m.podChanged,
		})
	case "kill":
		m.confirm(confirmation{
			title: "Delete pod", danger: true, forcible: true, namespace: p.Namespace, name: p.Name,
			description: "This cannot be undone. If a controller manages the pod, it starts a new one.",
			run: func(context string, force bool) (string, error) {
				var grace *int64
				if force {
					grace = new(int64)
				}
				return fmt.Sprintf("Pod %q deleted", p.Name), m.Bridge.DeletePod(context, p.Namespace, p.Name, grace)
			},
			done: m.podChanged,
		})
	}
}

// podChanged reads the pods now, and again once the replacement has had time to appear.
func (m *mainWindow) podChanged() {
	m.loadPods(false)
	stop(&m.podTimer)
	m.after(&m.podTimer, 1500*time.Millisecond, func() { m.loadPods(false) })
}

func (v *podsView) podMenu(p ipc.PodSummary) []menuItem {
	m := v.m
	pods := v.selection()
	var items []menuItem
	if len(pods) > 1 {
		items = append(items, menuHeading(fmt.Sprintf("%d pods selected", len(pods))),
			menuItem{Icon: lucide.Layers, Label: "View combined logs", Do: func() { m.drawer.openCombined(pods) }}, menuLine)
	}
	pinIcon, pinText := lucide.Pin, "Pin to sidebar"
	if _, pinned := m.prefs.pinFor(m.context, p.Namespace, p.Name); pinned {
		pinIcon, pinText = lucide.PinOff, "Unpin from sidebar"
	}
	previous := menuItem{Icon: lucide.Rewind, Label: "View previous logs", Disabled: p.RestartCount == 0, Do: func() { m.drawer.openPod(p, true) }}
	if previous.Disabled {
		previous.Label += " (it has not restarted)"
	}
	return append(items,
		menuItem{Icon: lucide.FileText, Label: "View logs", Do: func() { m.drawer.openPod(p, false) }},
		menuItem{Icon: lucide.ExternalLink, Label: "View logs in new window", Do: func() {
			m.openLogWindow(LogTarget{Title: p.Name, Context: m.context, Streams: []LogStream{{p.Namespace, p.Name, ""}}})
		}},
		previous,
		menuLine,
		menuItem{Icon: lucide.ScanSearch, Label: "View details", Do: func() { m.openPodDetails(p, "containers") }},
		menuItem{Icon: lucide.Activity, Label: "View events", Do: func() { m.openPodDetails(p, "events") }},
		menuItem{Icon: lucide.SquareTerminal, Label: "Open shell", Do: func() { m.drawer.openShell(p) }},
		menuItem{Icon: lucide.FolderSync, Label: "Copy files to or from pod", Do: func() { m.openFiles(p.Namespace, p.Name, "", p.Containers) }},
		m.forwardPodItem(p),
		menuItem{Icon: pinIcon, Label: pinText, Do: func() { m.prefs.togglePin(m.context, p.Namespace, p.Name) }},
		menuLine,
		m.copyItem(lucide.Copy, "Copy name", p.Name),
		menuItem{Icon: lucide.Network, Label: "Copy IP", Disabled: p.IP == "", Do: func() { m.copy(p.IP, fmt.Sprintf("Copied %q", p.IP)) }},
		menuItem{Icon: lucide.Box, Label: "Copy container image", Do: func() { m.copyImage(p) }},
		menuLine,
		menuItem{Icon: lucide.RotateCw, Label: "Restart pod", Disabled: m.switching, Do: func() { m.runTool("restart", p) }},
		menuItem{Icon: lucide.Trash, Label: "Delete pod", Danger: true, Disabled: m.switching, Do: func() { m.runTool("kill", p) }},
	)
}

func (m *mainWindow) copyItem(glyph lucide.Icon, label, value string) menuItem {
	return menuItem{Icon: glyph, Label: label, Do: func() { m.copy(value, fmt.Sprintf("Copied %q", value)) }}
}

func (m *mainWindow) copyImage(p ipc.PodSummary) {
	context := m.context
	async(m.win, func() (string, error) {
		containers, err := m.Bridge.GetContainerDetails(context, p.Namespace, p.Name)
		if err == nil && (len(containers) == 0 || containers[0].Image == "") {
			err = errors.New("no container image found")
		}
		if err != nil {
			return "", err
		}
		return containers[0].Image, nil
	}, func(image string, err error) {
		if err != nil {
			m.toast(fmt.Sprintf("Could not copy the image of pod %q: %s", p.Name, errorText(err)))
			return
		}
		m.copy(image, fmt.Sprintf("Copied %q", image))
	})
}

func (m *mainWindow) openLogWindow(target LogTarget) {
	if err := m.OpenLogWindow(target); err != nil {
		m.toast("Could not open the window: " + errorText(err))
	}
}
