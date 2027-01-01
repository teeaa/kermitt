package ui

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/teeaa/kermitt/pkg/ipc"
	"github.com/teeaa/kermitt/pkg/settings"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
)

func TestMainWindowShowsPodsAndDeletesOneAfterAsking(t *testing.T) {
	b := &fakeBridge{}
	m := openMain(t, b)
	m.until(t, "the pods", func() bool { return len(m.pods.items) > 0 })
	if got := len(m.pods.items); got != 4 { // the completed pod is hidden
		t.Fatalf("%d pods are shown, want 4", got)
	}
	m.until(t, "the table to fill its space", func() bool {
		b, _ := m.ui.Bounds(m.pods.id())
		return b.W > 500 && b.H > 300
	})
	m.until(t, "the namespaces", func() bool { return len(m.namespaces) == 3 })

	m.pods.find("", "ISSUES")
	if got := len(m.pods.items); got != 1 {
		t.Fatalf("%d pods have issues, want 1", got)
	}
	m.runTool("kill", m.pods.items[0])
	m.until(t, "the dialog, with the focus on Cancel", func() bool { return m.isOpen("confirm") && m.ui.Focused() == "confirm-cancel" })
	if b.has("delete acme-prod default/worker-6b7c9d8f4-abcde") {
		t.Fatal("the pod was deleted before the user agreed")
	}
	if err := m.ui.KeyDownWithModifiers(fluidui.KeyEscape, fluidui.Modifiers{}); err != nil {
		t.Fatal(err)
	}
	m.until(t, "Escape to close the dialog", func() bool { return !m.isOpen("confirm") })
}

func TestEveryViewOpens(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	for _, g := range navigation {
		for _, item := range g.items {
			m.selectResource(item.resource)
			m.until(t, item.resource, func() bool { return len(m.dirty) == 0 })
		}
	}
}

// The control that opens a popover is drawn anew when its data arrives, which must not close the popover.
func TestPopoversOutliveARedrawOfTheirControl(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.until(t, "the pods", func() bool { return len(m.pods.items) > 0 })
	m.openPicker("context")
	m.until(t, "the contexts", func() bool { return !m.loadingContexts && len(m.dirty) == 0 })
	m.redraw("topbar")
	m.until(t, "the redraw", func() bool { return len(m.dirty) == 0 })
	if !m.isOpen(pickerID + "context") {
		t.Fatal("the picker closed")
	}
	button, _ := m.ui.Bounds("choose-context")
	if list, _ := m.ui.Bounds(pickerID + "context"); list.X != button.X || list.Y < button.Y+button.H {
		t.Fatalf("the picker is at %v, which is not under its button at %v", list, button)
	}
	m.close(pickerID + "context")

	m.openFiles("default", "api", "app", []string{"app"})
	m.until(t, "the dialog", func() bool { return m.isOpen(filesID) })
	m.openPopover("inside", "files-footer", 200, "", text("hello", textBody, m.pal.text))
	if got := m.dialogs["inside"].parent; got != filesID {
		t.Fatalf("a popover in a dialog belongs to %q", got)
	}
	m.until(t, "the popover to stay open", func() bool { _, ok := m.ui.Bounds("inside"); return ok && m.isOpen("inside") })
	m.close(filesID)
	if m.isOpen("inside") {
		t.Fatal("the popover outlived its dialog")
	}
}

func TestPickerFollowsWhatChangesWhileItIsOpen(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.until(t, "the contexts", func() bool { return len(m.contexts) == 3 && !m.loadingContexts && len(m.namespaces) == 3 })
	m.prefs.set(themeModeKey, "dark")
	m.until(t, "the dark theme", func() bool { return m.pal.dark && len(m.dirty) == 0 })
	m.context = "docker-desktop" // the last one
	m.openPicker("context")
	m.until(t, "the list", func() bool { _, ok := m.ui.Bounds("option-2"); return ok && !m.loadingContexts && len(m.dirty) == 0 })

	m.prefs.set(themeModeKey, "light")
	m.until(t, "the light theme", func() bool { return !m.pal.dark && len(m.dirty) == 0 })
	if chosen, _ := m.ui.Lookup("option-2"); chosen.Surface.Fill.Color != m.pal.hover {
		t.Errorf("the chosen line has the color %v of the previous theme, want %v", chosen.Surface.Fill.Color, m.pal.hover)
	}

	// Enter before the shorter list is drawn must not choose a context that was not marked
	m.contexts = m.contexts[:2]
	if err := m.ui.KeyDownWithModifiers(fluidui.KeyEnter, fluidui.Modifiers{}); err != nil {
		t.Fatal(err)
	}
	m.redraw("picker-list")
	m.until(t, "the shorter list", func() bool { _, ok := m.ui.Lookup("option-2"); return !ok && len(m.dirty) == 0 })
	if m.context != "docker-desktop" {
		t.Fatalf("Enter chose %q", m.context)
	}
	if err := m.ui.KeyDownWithModifiers(fluidui.KeyEnter, fluidui.Modifiers{}); err != nil {
		t.Fatal(err)
	}
	m.until(t, "the last context that is left", func() bool { return m.context == "acme-staging" })
}

type slowStart struct {
	*fakeBridge
	answer chan struct{}
}

func (b slowStart) GetInitialState() (*ipc.InitialBootstrapState, error) {
	<-b.answer
	return &ipc.InitialBootstrapState{ActiveContext: "acme-prod", ActiveNamespace: "default", Pods: fakePods()}, nil
}

func TestPickerOpenedDuringTheStartKnowsWhatIsActive(t *testing.T) {
	b := slowStart{&fakeBridge{}, make(chan struct{})}
	m := openMain(t, b)
	m.openPicker("namespace")
	m.until(t, "the list", func() bool { _, ok := m.ui.Bounds("option-0"); return ok && len(m.dirty) == 0 })
	close(b.answer)
	m.until(t, "the namespaces", func() bool { return m.namespace == "default" && len(m.namespaces) == 3 && len(m.dirty) == 0 })
	press(t, m.win, fluidui.KeyEnter, fluidui.Modifiers{}) // on the first line, which is all namespaces
	m.until(t, "all namespaces", func() bool { return m.namespace == "all" })
}

// A screen reader can press the button of the other picker, which a click or the Tab key can't reach.
func TestOpeningAPickerClosesTheOther(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.until(t, "the pods", func() bool { return len(m.pods.items) > 0 })
	for _, what := range []string{"context", "namespace", "context"} {
		m.openPicker(what)
		if !m.isOpen(pickerID+what) || len(m.dialogs) != 1 {
			t.Fatalf("the %s picker is not the only one open", what)
		}
	}
}

func TestCmdClickSelectsSeveralPods(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.until(t, "the pods on screen", func() bool { b, _ := m.ui.Bounds(m.pods.id()); return len(m.pods.items) > 2 && b.H > 300 })
	header, line, _, _ := m.pods.sizes()
	b, _ := m.ui.Bounds(m.pods.id())
	m.pods.bounds = b // as painting does
	click := func(row int, mods fluidui.Modifiers) {
		x, y := b.X+b.W*.6, b.Y+header+(float64(row)+.5)*line
		m.ui.PointerDownWithModifiers(x, y, mods)
		m.ui.PointerUp(x, y)
	}
	click(0, fluidui.Modifiers{Meta: true})
	click(2, fluidui.Modifiers{Meta: true})
	if got := len(m.pods.selected); got != 2 {
		t.Fatalf("%d pods are selected, want 2", got)
	}
	click(2, fluidui.Modifiers{Meta: true})
	if got := len(m.pods.selected); got != 1 {
		t.Fatalf("%d pods are selected after a second click, want 1", got)
	}
}

func TestShiftClickSelectsFromTheClickedPodAfterItMoved(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.until(t, "the pods", func() bool { return len(m.pods.items) > 2 })
	v := m.pods
	first, second := v.items[0], v.items[1]
	v.clickRow(part{kind: partRow, row: 0}, fluidui.Modifiers{})

	// A pod that starts takes the place above it
	added := first
	added.Name = "a-" + first.Name
	v.setItems(append([]ipc.PodSummary{added}, v.items...))
	v.clickRow(part{kind: partRow, row: 2}, fluidui.Modifiers{Shift: true})
	if got := v.selection(); len(got) != 2 || got[0].Name != first.Name || got[1].Name != second.Name {
		t.Errorf("selected %v, want %s and %s", got, first.Name, second.Name)
	}

	// Without the pod there is nothing to select from
	v.setItems(v.items[2:])
	v.clickRow(part{kind: partRow, row: 1}, fluidui.Modifiers{Shift: true})
	if got := v.selection(); len(got) != 1 || got[0].Name != v.items[1].Name {
		t.Errorf("selected %v, want only %s", got, v.items[1].Name)
	}
}

func TestSearchFieldCanBeCleared(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.until(t, "the pods", func() bool { return len(m.pods.items) == 4 })
	const clearID = searchID + "-clear"
	shown := func() bool {
		b, _ := m.ui.Lookup(clearID)
		in, _ := m.ui.Lookup(b.Parent)
		return !in.Hidden && in.Bounds.W > 0
	}
	m.until(t, "the field", func() bool { b, _ := m.ui.Bounds(searchID); return b.W > 100 })
	if shown() {
		t.Error("an empty field has a button to clear it")
	}
	m.pods.search("worker")
	m.until(t, "the button", shown)
	b, _ := m.ui.Bounds(clearID)
	x, y := b.X+b.W/2, b.Y+b.H/2
	m.ui.PointerDown(x, y)
	m.ui.PointerUp(x, y)
	m.until(t, "all pods", func() bool { return len(m.pods.items) == 4 && m.pods.query.Get() == "" })
	if field, _ := m.ui.Lookup(searchID); field.Text != "" {
		t.Errorf("the field still shows %q", field.Text)
	}
	if m.ui.Focused() != searchID {
		t.Errorf("the focus is on %q", m.ui.Focused())
	}
}

func TestAboutOpensWithNothingChosen(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.openAbout()
	frames := 0
	m.until(t, "the window", func() bool { frames++; return frames > 4 && m.isOpen("about") })
	if got := m.ui.Focused(); got != "" {
		t.Errorf("the focus is on %q", got)
	}
	press(t, m.win, fluidui.KeyEscape, fluidui.Modifiers{})
	m.until(t, "Escape to close it", func() bool { return !m.isOpen("about") })
}

func TestSettingsThatCannotBeReadGiveAWarning(t *testing.T) {
	for name, c := range map[string]struct {
		write func(path string) error
		says  string
	}{
		"unreadable": {func(path string) error { return os.Mkdir(path, 0o755) }, "are not saved"}, // a folder can't be read as a file
		"damaged":    {func(path string) error { return os.WriteFile(path, []byte(`{"lastContext": `), 0o600) }, "settings.json.damaged"},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "settings.json")
			if err := c.write(path); err != nil {
				t.Fatal(err)
			}
			a := fakeApp(t, &fakeBridge{})
			a.prefs = newPrefs(settings.NewStoreAt(path))
			m := openApp(t, a)
			m.until(t, "the warning", func() bool { return m.isOpen(settingsWarningID) && m.started })
			if !slices.ContainsFunc(m.ui.Inspect(), func(w fluidui.WidgetInfo) bool { return strings.Contains(w.Text, c.says) }) {
				t.Errorf("it does not say %q", c.says)
			}
			press(t, m.win, fluidui.KeyEnter, fluidui.Modifiers{}) // on its button
			m.until(t, "it to close", func() bool { return !m.isOpen(settingsWarningID) })
		})
	}
}

func TestSettingsThatAreFineGiveNoWarning(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.until(t, "the start", func() bool { return m.started })
	if len(m.dialogs) != 0 {
		t.Error("a dialog is open")
	}
}

func TestVersionLabel(t *testing.T) {
	for version, want := range map[string]string{"dev": "version dev", "v0.1.2": "v0.1.2", "0.1.2": "v0.1.2"} {
		if got := versionLabel(version); got != want {
			t.Errorf("%q is shown as %q, want %q", version, got, want)
		}
	}
}

func TestCopiedToastIsShort(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.copy("{}", "Copied JSON to clipboard")
	m.until(t, "the toast", func() bool { return len(m.toaster.State()) == 1 })
	if left := m.toaster.State()[0].Remaining; left > copiedTime {
		t.Errorf("it stays for %v", left)
	}
}

// oneNamespaceBridge may list the pods of the whole cluster, but not its namespaces.
type oneNamespaceBridge struct {
	fakeBridge
	asked atomic.Int32
	extra atomic.Bool // a pod in one more namespace
}

func (b *oneNamespaceBridge) GetNamespaces() ([]ipc.Namespace, error) {
	b.asked.Add(1)
	return []ipc.Namespace{{Name: "default"}}, nil
}

func (b *oneNamespaceBridge) GetPods(string, bool) ([]ipc.PodSummary, error) {
	pods := fakePods()
	if b.extra.Load() {
		pods = append(pods, ipc.PodSummary{Name: "new", Namespace: "new"})
	}
	return pods, nil
}

func TestUnknownNamespacesAreAskedForOnce(t *testing.T) {
	b := &oneNamespaceBridge{}
	m := openMain(t, b)
	reload := func() int32 {
		t.Helper()
		m.loadPods(true)
		m.until(t, "the pods and namespaces", func() bool { return !m.pods.loading && !m.loadingNamespaces })
		return b.asked.Load()
	}
	reload()
	before := reload()
	if got := reload(); got != before {
		t.Errorf("asked for the namespaces %d times more, though nothing is new", got-before)
	}
	b.extra.Store(true)
	if got := reload(); got != before+1 {
		t.Errorf("asked %d times for a new namespace, want 1", got-before)
	}
	m.askedNamespaces["old"] = true
	m.switchContext("acme-staging", nil)
	m.until(t, "the other context", func() bool { return m.context == "acme-staging" })
	if m.askedNamespaces["old"] {
		t.Error("a namespace asked for in the previous context is not asked for in this one")
	}
}

func TestNamespaceEventsLoadTheNamespacesOnce(t *testing.T) {
	b := &oneNamespaceBridge{}
	m := openMain(t, b)
	m.until(t, "the start", func() bool { return !m.pods.loading && !m.loadingNamespaces })
	m.loadPods(true)
	m.until(t, "the namespaces of the pods", func() bool { return len(m.askedNamespaces) > 0 && !m.pods.loading && !m.loadingNamespaces })
	before := b.asked.Load()
	event := func(action, name string) {
		m.event(ipc.EventResourceChanged, ipc.ResourceChangeEvent{ResourceType: "namespace", Action: action, Name: name, Context: "acme-prod"})
	}

	event("add", "default") // the watch starts with those that exist
	if m.namespaceTimer != nil || b.asked.Load() != before {
		t.Error("a namespace that is known is asked for")
	}
	for _, name := range []string{"a", "b", "c"} {
		event("add", name)
	}
	event("delete", "default")
	m.until(t, "the namespaces", func() bool { return m.namespaceTimer == nil && !m.loadingNamespaces })
	if got := b.asked.Load() - before; got != 1 {
		t.Errorf("asked for the namespaces %d times for 4 changes, want 1", got)
	}
}

// failingBridge has a number of failing pods that changes, or that the user may not see.
type failingBridge struct {
	fakeBridge
	failing, asked atomic.Int32
	forbidden      bool
}

func (b *failingBridge) GetClusterOverview() (ipc.ClusterOverview, error) {
	b.asked.Add(1)
	if b.forbidden {
		return ipc.ClusterOverview{}, errors.New("forbidden")
	}
	return ipc.ClusterOverview{FailedPods: int(b.failing.Load())}, nil
}

func TestFailingPodsAreCountedWithTheList(t *testing.T) {
	b := &failingBridge{}
	b.failing.Store(1)
	m := openMain(t, b)
	m.until(t, "the first count", func() bool { return m.overview != nil && m.overview.FailedPods == 1 && !m.pods.loading })
	b.failing.Store(2)
	m.event(ipc.EventClusterRefresh, ipc.RefreshFromWatch)
	m.until(t, "the new count", func() bool { return m.overview.FailedPods == 2 })
}

func TestACountThatIsRefusedIsNotAskedForWithEveryChange(t *testing.T) {
	b := &failingBridge{forbidden: true}
	m := openMain(t, b)
	m.until(t, "the start", func() bool { return b.asked.Load() == 1 && m.health != nil && !m.pods.loading })
	m.event(ipc.EventClusterRefresh, ipc.RefreshFromWatch)
	m.until(t, "the pods", func() bool { return !m.pods.loading })
	time.Sleep(20 * time.Millisecond) // for a request that should not be there
	if got := b.asked.Load(); got != 1 {
		t.Errorf("asked %d times, want 1", got)
	}
}

// noContext starts without an active context.
type noContext struct {
	*fakeBridge
	searched []string
}

func (b noContext) GetInitialState() (*ipc.InitialBootstrapState, error) {
	return &ipc.InitialBootstrapState{ActiveNamespace: "default", SearchedPaths: b.searched}, nil
}

func TestWithoutAClusterTheListSaysWhy(t *testing.T) {
	for _, tc := range []struct {
		name            string
		searched        []string
		title, mentions string
	}{
		{"no kubeconfig", []string{"/home/a/.kube/config", "/etc/kube"}, "No cluster found", "/home/a/.kube/config, /etc/kube"},
		{"no current context", nil, "Not connected to a cluster", "Choose a context"},
	} {
		for _, resource := range []string{"pods", "deployments", "nodes", "services"} {
			t.Run(tc.name+", "+resource, func(t *testing.T) {
				a := fakeApp(t, noContext{&fakeBridge{}, tc.searched})
				a.prefs.set(resourceKey, resource)
				m := openApp(t, a)
				m.until(t, "the message", func() bool {
					return m.has(tc.title) && slices.ContainsFunc(m.ui.AccessibilityTree(), func(n fluidui.AccessibilityNode) bool { return strings.Contains(n.Name, tc.mentions) })
				})
				for _, g := range navigation {
					for _, it := range g.items {
						if n := m.count(it.resource); n != "" {
							t.Errorf("the sidebar counts %s %s", n, it.label)
						}
					}
				}
			})
		}
	}
}

func TestPodsAreCountedOnceTheyAreRead(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.until(t, "the pods", func() bool { return m.count("pods") == "5" && !m.pods.loading })
	m.pods.reset()
	if n := m.count("pods"); n != "" {
		t.Errorf("counts %s before they are read", n)
	}
	m.pods.loaded(nil, errors.New("timed out"))
	if n := m.count("pods"); n != "" {
		t.Errorf("counts %s after a failed read", n)
	}
	m.pods.loaded(nil, nil)
	if n := m.count("pods"); n != "0" {
		t.Errorf("counts %q in an empty namespace", n)
	}
}

// listNumbers are the names of what stands above the list and has a number.
func (m *mainWindow) listNumbers() (found []string) {
	for _, n := range m.ui.AccessibilityTree() {
		for _, label := range []string{"Running", "Issues", "Services", "Ingresses"} {
			if strings.HasPrefix(n.Name, label+" ") && strings.Trim(n.Name[len(label):], " 0123456789") == "" {
				found = append(found, n.Name)
			}
		}
	}
	return found
}

func TestNoNumbersAboveAListThatWasNotRead(t *testing.T) {
	for _, resource := range []string{"pods", "services"} {
		a := fakeApp(t, noContext{&fakeBridge{}, nil})
		a.prefs.set(resourceKey, resource)
		m := openApp(t, a)
		m.until(t, "the message", func() bool { return m.has("Not connected to a cluster") && len(m.dirty) == 0 })
		if got := m.listNumbers(); len(got) > 0 || m.has("0") {
			t.Errorf("%s: shows %q, and a 0 in the title: %v", resource, got, m.has("0"))
		}
	}

	m := openMain(t, &fakeBridge{})
	m.until(t, "the pods", func() bool { return len(m.pods.items) > 0 && !m.pods.loading })
	m.pods.reset()
	m.pods.loaded(nil, nil)
	m.until(t, "the numbers of an empty namespace", func() bool { return slices.Equal(m.listNumbers(), []string{"Running 0", "Issues 0"}) })
	m.pods.reset()
	m.pods.loaded(nil, errors.New("timed out"))
	m.until(t, "no numbers after a failed read", func() bool { return len(m.listNumbers()) == 0 })
}
