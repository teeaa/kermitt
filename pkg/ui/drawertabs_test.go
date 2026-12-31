package ui

import (
	"testing"

	"github.com/teeaa/kermitt/pkg/ipc"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
)

func TestARedrawKeepsWhatIsTypedAndWhere(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	d := m.drawer
	d.openPod(fakePods()[0], false)
	tab := d.active
	m.settle(t)
	typeIn := func(id, region string) {
		t.Helper()
		m.until(t, "the field", func() bool { return m.ui.Focused() == id && len(m.dirty) == 0 })
		_ = m.ui.SetSelection(id, 0, 100)
		m.ui.TextInput("my i")
		_ = m.ui.SetSelection(id, 3, 3)
		m.redraw(region) // as when a stream ends
		m.settle(t)
		m.ui.TextInput("ap")
	}
	d.rename(tab)
	typeIn("drawer-rename", "drawer-tabs")
	press(t, m.win, fluidui.KeyEnter, fluidui.Modifiers{})
	m.until(t, "the tab", func() bool { return d.renaming == nil })
	if tab.name() != "my api" {
		t.Errorf("the tab is called %q", tab.name())
	}
	d.search()
	typeIn(logSearchID, "log-bar")
	if got := tab.pane.query.Get(); got != "my api" {
		t.Errorf("searches for %q", got)
	}
}

func TestAClosedTabIsNotKept(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	d := m.drawer
	d.openPod(fakePods()[0], false)
	d.click(d.active)
	d.rename(d.active)
	d.close()
	if d.clicked != nil || d.renaming != nil {
		t.Errorf("clicked %v, renaming %v", d.clicked, d.renaming)
	}
}

func TestTabsOfDifferentThingsAreNotTheSame(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	d := m.drawer
	one, two := ipc.PodSummary{Namespace: "app-prod", Name: "api"}, ipc.PodSummary{Namespace: "app", Name: "prod-api"}
	previous := ipc.PodSummary{Namespace: "app", Name: "prod-api-prev"}
	for range 2 { // the second time shows the tabs there are
		d.openPod(one, false)
		d.openPod(two, false)
		d.openPod(two, true)
		d.openPod(previous, false)
		d.openShell(one)
		d.openShell(two)
		d.openWorkload("Deployment", one.Name, one.Namespace, "")
		d.openWorkload("Deployment", two.Name, two.Namespace, "")
		if len(d.tabs) != 8 {
			t.Fatalf("%d tabs", len(d.tabs))
		}
	}
}

func TestPreviousLogsThatGoLiveAreTheTabOfTheLiveLogs(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	d := m.drawer
	pod := fakePods()[0]
	previous := func() *drawerTab {
		d.openPod(pod, true)
		tab := d.active
		m.until(t, "the error", func() bool { return tab.pane.previous && tab.pane.problem != "" })
		return tab
	}
	tab := previous()
	tab.pane.live()
	d.openPod(pod, false)
	if len(d.tabs) != 1 || d.active != tab || tab.pane.previous {
		t.Fatalf("%d tabs, on the live logs: %v", len(d.tabs), d.active == tab)
	}

	// The live logs are open already, but of another container
	again := previous()
	again.pane.selectContainer("sidecar")
	m.until(t, "the error of the sidecar", func() bool { return again.pane.problem != "" })
	again.pane.live()
	if len(d.tabs) != 1 || d.active != tab || tab.pane.streams[0].Container != "sidecar" {
		t.Errorf("%d tabs, on the live logs: %v, of %q", len(d.tabs), d.active == tab, tab.pane.streams[0].Container)
	}
}

func TestSuggestionsGoWithTheTabOfTheirField(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	d := m.drawer
	m.prefs.remember("log-search", "timeout")
	d.openPod(fakePods()[0], false)
	d.search()
	m.until(t, "the search field", func() bool { return m.ui.Focused() == logSearchID && len(m.dirty) == 0 })
	press(t, m.win, fluidui.KeyDown, fluidui.Modifiers{})
	m.until(t, "the suggestions", func() bool { return m.isOpen(suggestionsID) })
	d.openPod(fakePods()[1], false) // by itself, as when the pod of a job was looked up
	m.settle(t)
	if m.isOpen(suggestionsID) || m.suggested != "" {
		t.Errorf("suggestions open: %v, chosen %q", m.isOpen(suggestionsID), m.suggested)
	}
}
