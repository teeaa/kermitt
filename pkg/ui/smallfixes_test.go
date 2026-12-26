package ui

import (
	"errors"
	"slices"
	"testing"

	"github.com/teeaa/kermitt/pkg/ipc"
	"github.com/teeaa/kermitt/pkg/logger"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
)

func TestDismissedErrorIsNotExpandedWhenItComesBack(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.report("load pods", errors.New("context deadline exceeded"))
	m.expandedError = "load pods"
	m.report("load jobs", errors.New("jobs is forbidden"))
	m.report("load jobs", nil)
	if m.expandedError != "load pods" {
		t.Error("another alert that goes away closes the details")
	}
	m.report("load pods", nil)
	if m.expandedError != "" {
		t.Errorf("the details of %q stay open without the alert", m.expandedError)
	}
}

func TestLeavingTheNameOfATabSavesIt(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.until(t, "the pods", func() bool { return len(m.pods.items) > 0 })
	m.drawer.openPod(m.pods.all[0], false)
	tab := m.drawer.active
	rename := func(typed string) {
		t.Helper()
		m.drawer.rename(tab)
		m.until(t, "the field", func() bool { return m.ui.Focused() == "drawer-rename" && len(m.dirty) == 0 })
		if typed != "" {
			_ = m.ui.SetSelection("drawer-rename", 0, 100)
			m.ui.TextInput(typed)
		}
	}
	rename("")
	m.ui.Blur()
	m.until(t, "the tab", func() bool { return m.drawer.renaming == nil })
	if tab.pane.renamed {
		t.Error("a name that was not changed counts as the user's own")
	}
	rename("mine")
	m.redraw("drawer-tabs") // the field has the focus again after this, so it is not left
	m.until(t, "the redraw", func() bool { return len(m.dirty) == 0 })
	if m.drawer.renaming != tab {
		t.Fatal("a redraw ends the renaming")
	}
	_ = m.ui.SetSelection("drawer-rename", 0, 100)
	m.ui.TextInput("mine")
	m.ui.Blur()
	m.until(t, "the tab", func() bool { return m.drawer.renaming == nil })
	if tab.name() != "mine" {
		t.Errorf("the tab is called %q", tab.name())
	}
	rename("other")
	press(t, m.win, fluidui.KeyEscape, fluidui.Modifiers{})
	m.until(t, "the tab", func() bool { return m.drawer.renaming == nil })
	if tab.name() != "mine" {
		t.Errorf("after Escape the tab is called %q", tab.name())
	}
}

func TestClearingTheAppLogClearsItsError(t *testing.T) {
	m := openMain(t, &clearableBridge{})
	m.toggleAppLogs()
	d := m.appLog
	m.until(t, "the lines", func() bool { return len(d.text.rows) == 2 })
	d.failure = "Could not load the logs"
	d.clear()
	m.until(t, "no lines", func() bool { return len(d.text.rows) == 0 })
	if got := d.message(); got != "Nothing logged yet" {
		t.Errorf("says %q", got)
	}
	m.Emit(logger.EventEntry, "level=INFO msg=x")
	m.until(t, "the new line", func() bool { return len(d.text.rows) == 1 })
}

type clearableBridge struct{ fakeBridge }

func (*clearableBridge) ClearApplicationLogs() error { return nil }

// slowLogBridge answers about the application log only when it is told to.
type slowLogBridge struct {
	fakeBridge
	read, clear chan struct{}
}

func (b *slowLogBridge) GetApplicationLogs() ([]string, error) {
	lines, err := b.fakeBridge.GetApplicationLogs()
	<-b.read
	return lines, err
}

func (b *slowLogBridge) ClearApplicationLogs() error {
	<-b.clear
	return errors.New("cannot clear")
}

func TestAppLogKeepsWhatIsLoggedMeanwhile(t *testing.T) {
	b := &slowLogBridge{read: make(chan struct{}), clear: make(chan struct{})}
	m := openMain(t, b)
	m.toggleAppLogs()
	d := m.appLog
	received := func(n int) {
		t.Helper()
		m.until(t, "the events", func() bool { return len(d.lines)+len(d.queue) == n })
		d.drain()
	}
	check := func(when string, want ...string) {
		t.Helper()
		var got []string
		for _, r := range d.text.rows {
			got = append(got, r.raw)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s it shows %q, want %q", when, got, want)
		}
	}

	old, _ := b.fakeBridge.GetApplicationLogs()
	m.Emit(logger.EventEntry, old[1]) // is in what the backend returns too
	m.Emit(logger.EventEntry, "level=INFO msg=new")
	received(2)
	close(b.read)
	m.until(t, "the lines", func() bool { return len(d.text.rows) >= 2 })
	check("after loading", old[0], old[1], "level=INFO msg=new")

	d.clear()
	m.Emit(logger.EventEntry, "level=INFO msg=newer")
	received(1)
	close(b.clear)
	m.until(t, "the answer", func() bool { return d.failure != "" }) // the error shows that the answer arrived
	check("after clearing", "level=INFO msg=newer")
}

func TestQuickToolsAreACopy(t *testing.T) {
	tools := testPrefs(t).quickTools()
	was := quickTools[0]
	tools[0].label = "changed"
	if quickTools[0] != was {
		quickTools[0] = was
		t.Error("changing the chosen tools changed the list of all")
	}
}

func TestCopyDialogSaysWhyThereAreNoContainers(t *testing.T) {
	m := openMain(t, &noContainers{})
	f := m.openFiles("default", "api-1", "", nil)
	m.until(t, "the error", func() bool { return f.failure != "" })
}

type noContainers struct{ fakeBridge }

func (*noContainers) GetContainerDetails(string, string, string) ([]ipc.ContainerDetail, error) {
	return nil, errors.New("pods is forbidden")
}

func TestCountsThatAreNotKnownAreNotShown(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.counts = ipc.ClusterConfigCounts{NodeCount: ipc.CountUnknown, ServiceCount: 5, IngressCount: ipc.CountUnknown, ConfigMapCount: 2, SecretCount: 3}
	for resource, want := range map[string]string{"nodes": "", "services": "5+", "configmaps": "5", "jobs": "0"} {
		if got := m.count(resource); got != want {
			t.Errorf("%s: got %q, want %q", resource, got, want)
		}
	}
}
