package ui

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/teeaa/kermitt/pkg/ipc"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
)

// Tests of what must not outlive the dialog, view, cluster or window that it belonged to.

func TestClosedDialogsAreForgotten(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.openConfigData("secret", "default", "db")
	m.until(t, "the keys", func() bool { return m.regions["config-values"] != nil && len(m.dirty) == 0 })
	m.close(inspectorID)
	m.until(t, "the values to be forgotten", func() bool { return m.regions["config-values"] == nil && m.regions["inspector-body"] == nil })
	if m.regions["list-body"] == nil || m.regions["sidebar"] == nil {
		t.Error("regions on screen were forgotten too")
	}
	m.openConfigData("secret", "default", "db")
	m.openConfigData("secret", "default", "db") // replaces the first
	m.until(t, "the keys again", func() bool { b, _ := m.ui.Bounds("config-values"); return b.H > 0 })
}

func TestDroppedLinesAreNotKeptOpen(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	text := newLogText(m.win)
	l := newLogLine(logLine{text: `{"a":1}`})
	text.open[l] = true
	text.setLines([]*logLine{l})
	if !text.rows[0].open {
		t.Error("the line is not shown as JSON")
	}
	text.setLines(nil)
	if len(text.open) != 0 {
		t.Error("a line that is gone is still kept")
	}
}

func TestAnActionDoesNotCloseALaterDialog(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.until(t, "the context", func() bool { return m.context == "acme-prod" })
	for _, failure := range []error{nil, errors.New("refused")} {
		m.errors = nil
		answer, done := make(chan struct{}), false
		m.confirm(confirmation{title: "Delete pod", name: "first", done: func() { done = true }, run: func(string, bool) (string, error) {
			<-answer
			return "deleted", failure
		}})
		m.until(t, "the button", func() bool { return len(m.dirty) == 0 && m.ui.Focus("confirm-do") == nil })
		press(t, m.win, fluidui.KeyEnter, fluidui.Modifiers{})
		m.close("confirm")
		m.confirm(confirmation{title: "Delete pod", name: "second"})
		close(answer)
		m.until(t, "the answer", func() bool { return done || len(m.errors) > 0 })
		if !m.isOpen("confirm") {
			t.Error("the first action closed the dialog of the second")
		}
		if done != (failure == nil) {
			t.Errorf("done is %v after %v", done, failure)
		}
		m.close("confirm")
	}
}

func TestAListThatWasLeftReportsNothing(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.until(t, "the pods", func() bool { return len(m.pods.items) > 0 })
	m.selectResource("deployments")
	m.until(t, "the view", func() bool { return len(m.dirty) == 0 })
	left := m.view.(*listView[ipc.DeploymentSummary])
	answer, reads := make(chan struct{}), 0
	left.fetch = func(string) ([]ipc.DeploymentSummary, error) {
		reads++
		<-answer
		return nil, errors.New("too late")
	}
	left.load()
	m.selectResource("nodes")
	close(answer)
	time.Sleep(20 * time.Millisecond)
	m.until(t, "the nodes", func() bool { return len(m.view.(*listView[ipc.NodeSummary]).items) == 1 && len(m.dirty) == 0 })
	if len(m.errors) != 0 {
		t.Errorf("reported %q", m.errors[0].title())
	}
	left.refresh()
	if reads != 1 || len(m.dirty) != 0 {
		t.Errorf("read %d times, and redraws %v", reads, m.dirty)
	}
}

func TestOnlyTheListOnScreenIsRedrawn(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.until(t, "the pods", func() bool { return len(m.pods.items) > 0 })
	m.selectResource("services")
	both := m.view.(*pair)
	settled := func() bool {
		return len(m.dirty) == 0 && !both.both[0].(*listView[ipc.ServiceSummary]).loading && !both.both[1].(*listView[ipc.IngressSummary]).loading
	}
	m.until(t, "the lists", settled)
	both.both[1].(*listView[ipc.IngressSummary]).loaded([]ipc.IngressSummary{{Name: "web"}}, nil)
	if m.dirty["list-body"] || !m.dirty["list-title"] {
		t.Errorf("the list behind the other tab redraws %v", m.dirty)
	}
	m.until(t, "the count", settled)
	m.pods.loaded(nil, nil)
	if len(m.dirty) != 0 {
		t.Errorf("the pods, which are not on screen, redraw %v", m.dirty)
	}
}

func TestTheTabsOfAViewShareOneSearch(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.until(t, "the pods", func() bool { return len(m.pods.items) > 0 })
	m.selectResource("services")
	both := m.view.(*pair)
	services, ingresses := both.both[0].(*listView[ipc.ServiceSummary]), both.both[1].(*listView[ipc.IngressSummary])
	services.search("web")
	for i, tab := range []string{"Services 0", "Ingresses 0", "Ingresses 0", "Services 0"} { // also the one that is on already
		m.until(t, "the tabs", func() bool { return len(m.dirty) == 0 && !services.loading && !ingresses.loading })
		pressed := slices.ContainsFunc(m.ui.AccessibilityTree(), func(n fluidui.AccessibilityNode) bool {
			return n.Name == tab && m.ui.PerformAccessibilityAction(n.ID, fluidui.AccessibilityActivate)
		})
		frames := 0
		m.until(t, "the press to arrive", func() bool { frames++; return frames > 4 })
		if a, b := services.query.Get(), ingresses.query.Get(); !pressed || a != "web" || i > 0 && b != "web" {
			t.Fatalf("press %d, on %s: found it %v, and the searches are %q and %q", i, tab, pressed, a, b)
		}
	}
	if both.active != 0 {
		t.Error("the services are not shown again")
	}
}

func TestAStoppedTimerDoesNotRunOrStopTheNext(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	var timer *time.Timer
	ran := ""
	m.after(&timer, 0, func() { ran += "first " })
	time.Sleep(20 * time.Millisecond) // it went off, but the window has not come to it yet
	stop(&timer)
	m.after(&timer, 50*time.Millisecond, func() { ran += "second" })
	m.until(t, "the second", func() bool { return timer == nil })
	if ran != "second" {
		t.Errorf("ran %q", ran)
	}
	m.podChanged()
	m.view.load()
	m.win.view.Close()
	if m.podTimer != nil {
		t.Error("a timer outlives the window")
	}
}

func TestSwitchingDropsWhatIsKnownOfTheOldCluster(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.until(t, "the counts", func() bool { return m.counts.DeploymentCount == 3 })
	m.report("load deployments", errors.New("refused"))
	m.counts.JobCount = 7
	m.until(t, "the pods to compare the next ones with", func() bool { return m.monitor.previous != nil })
	m.switchContext("acme-staging", func(error) {
		if m.monitor.previous != nil {
			t.Error("alerts would tell what happened in the old cluster while another one was on screen")
		}
		if len(m.errors) != 0 || m.counts != ipc.UnknownCounts() || m.count("pods") != "" {
			t.Errorf("still shows %v and %+v", m.errors, m.counts)
		}
	})
	m.until(t, "the switch", func() bool { return m.context == "acme-staging" })
}

func TestScaleNeedsANumber(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.openScale(workload{kind: "Deployment", name: "api", namespace: "default", total: 2}, func() {})
	for _, tc := range []struct {
		typed   string
		allowed bool
	}{{"abc", false}, {"", false}, {"-1", false}, {"99999999999", false}, {"2", false}, {"0", true}, {"3", true}} {
		m.until(t, "the field", func() bool { return len(m.dirty) == 0 && m.ui.Focus("scale-count") == nil })
		_ = m.ui.SetSelection("scale-count", 0, 100)
		if tc.typed == "" {
			press(t, m.win, fluidui.KeyBackspace, fluidui.Modifiers{})
		} else {
			m.ui.TextInput(tc.typed)
		}
		m.until(t, "the button", func() bool { return len(m.dirty) == 0 })
		if do, ok := m.ui.Lookup("scale-do"); !ok || do.Disabled == tc.allowed {
			t.Errorf("%q: found %v, allowed %v", tc.typed, ok, !do.Disabled)
		}
	}
}

func TestHiddenLinesDoNotRebuildTheLog(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.until(t, "the pods", func() bool { return len(m.pods.items) > 0 })
	m.drawer.openPod(fakePods()[0], false)
	p := m.drawer.active.pane
	m.until(t, "the lines", func() bool { return len(p.visible) == len(fakeLines) && p.showing == "lines" })
	p.hidden[p.streams[0].podKey()] = true
	p.refilter()
	m.until(t, "the message", func() bool { return p.showing == "hidden" && len(m.dirty) == 0 })
	line := logLine{namespace: p.streams[0].Namespace, pod: p.streams[0].Pod, text: "more"}
	p.append([]*logLine{newLogLine(line)})
	if m.dirty["log-body"] || !m.dirty["log-foot"] {
		t.Errorf("a hidden line redraws %v", m.dirty)
	}
	clear(p.hidden)
	p.refilter()
	m.until(t, "the lines again", func() bool { return p.showing == "lines" })
}

// slowLogs answers the request for a log only when it is told to.
type slowLogs struct {
	*fakeBridge
	answer chan struct{}
}

func (b slowLogs) StartLogStream(r ipc.LogStreamRequest) (string, error) {
	<-b.answer
	return b.fakeBridge.StartLogStream(r)
}

func TestAStreamThatStartsAfterItsWindowClosedIsStopped(t *testing.T) {
	b := slowLogs{&fakeBridge{}, make(chan struct{})}
	a := fakeApp(t, b)
	b.emit = a.Emit
	w := newWin(a)
	p := w.logWindow(LogTarget{Title: "api", Context: "acme-prod", Streams: []LogStream{{"default", "api-1", "app"}}})
	if err := w.mount(p.element()); err != nil {
		t.Fatal(err)
	}
	w.ui.Close() // as the host does before it calls Close
	w.view.Close()
	close(b.answer)
	for deadline := time.Now().Add(5 * time.Second); !b.has("stop log-api-1-app"); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the stream goes on")
		}
	}
	a.logs.mu.Lock()
	defer a.logs.mu.Unlock()
	if len(a.logs.active) != 0 {
		t.Error("the router still keeps the pane")
	}
}

// What the user pressed is handled a moment later, when it may be gone.
func TestPressingWhatIsGoneDoesNothing(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.until(t, "the pods on screen", func() bool { return len(m.pods.items) > 1 && len(m.dirty) == 0 })
	settle := func() {
		t.Helper()
		frames := 0
		m.until(t, "a few frames", func() bool { frames++; return frames > 4 })
	}

	m.forwards = []ipc.PortForward{{ID: "f", LocalPort: 7000}}
	m.redraw("topbar")
	m.until(t, "the button", func() bool { b, _ := m.ui.Bounds("show-forwards"); return b.W > 0 })
	button, _ := m.ui.Bounds("show-forwards")
	m.ui.PointerDown(button.X+20, button.Y+10)
	m.ui.PointerUp(button.X+20, button.Y+10)
	m.forwards = nil
	settle()
	if m.isOpen(forwardsID) {
		t.Error("a list of no port forwards opened")
	}

	d := m.drawer
	d.openPod(fakePods()[0], false)
	d.openPod(fakePods()[1], false)
	first, second := d.tabs[0], d.tabs[1]
	m.until(t, "the tabs", func() bool { return len(m.dirty) == 0 && m.ui.Focus(tabsFocusID) == nil })
	for _, key := range []fluidui.Key{fluidui.KeyRight, fluidui.KeyLeft} { // both go around
		was := d.active
		press(t, m.win, key, fluidui.Modifiers{})
		settle()
		if d.active == was || d.active != first && d.active != second {
			t.Error("the arrow key did not show the other tab")
		}
	}
	press(t, m.win, fluidui.KeyRight, fluidui.Modifiers{})
	d.close()
	settle()
	if d.active != nil {
		t.Error("a closed tab came back")
	}

	d.openPod(fakePods()[0], false)
	pane := d.active.pane
	f := &filterDialog{p: pane, w: m.win}
	f.addFilters(filterRule{Pattern: "a"}, filterRule{Pattern: "b"})
	f.addHighlight(highlightRule{Pattern: "a", Color: "cyan"})
	filter, highlight := pane.rules.filters[0], pane.rules.highlights[0]
	last := pane.rules.filters[1]
	remove := func(rule fluidui.Element) {
		button := rule.Children[len(rule.Children)-1].Widget
		button.OnEvent(fluidui.Event{Type: fluidui.Click})
	}
	filterRow, highlightRow := f.filterRow(filter), f.highlightRow(highlight)
	for range 2 {
		remove(filterRow)
		remove(highlightRow)
	}
	f.changeFilter(filter.ID, func(r *filterRule) { r.Pattern = "c" })
	f.changeHighlight(highlight.ID, func(r *highlightRule) { r.Pattern = "c" })
	if got := pane.rules; len(got.filters) != 1 || got.filters[0] != last || len(got.highlights) != 0 {
		t.Errorf("deleting twice left %+v", got)
	}

	m.pods.resizing = len(m.pods.cols.visible()) - 1
	for _, item := range m.pods.columnMenu() {
		if item.Kind == fluidui.MenuCheckbox && !item.Disabled {
			item.Do()
		}
	}
	m.pods.move(300, 5, 32)
	m.pods.release(300, 5)
}

func TestALateLoadOfATabDoesNotReplaceANewerOne(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	loads := make(chan chan string)
	slow := &inspectorTab{choice: choice{value: "slow", label: "Slow"}, load: func() (tabContent, error) {
		answer := make(chan string)
		loads <- answer
		return tabContent{yaml: <-answer}, nil
	}}
	other := &inspectorTab{choice: choice{value: "other", label: "Other"}, load: func() (tabContent, error) { return tabContent{}, nil }}
	var d *inspector
	m.inspect("api", "", "slow", func(of *inspector) []*inspectorTab { d = of; return []*inspectorTab{slow, other} })
	first := <-loads
	d.show(other)
	d.show(slow)
	second := <-loads

	second <- "new"
	m.until(t, "the newer load", func() bool { return slow.yaml == "new" })
	first <- "old"
	settled := time.Now().Add(50 * time.Millisecond)
	m.until(t, "the late load", func() bool { return time.Now().After(settled) })
	if slow.yaml != "new" {
		t.Errorf("the tab shows %q", slow.yaml)
	}
}

// slowShells starts a shell only when it is told to.
type slowShells struct {
	*fakeBridge
	answer chan struct{}
}

func (b slowShells) StartPodExec(r ipc.ExecRequest) (string, error) {
	<-b.answer
	return b.fakeBridge.StartPodExec(r)
}

func TestAShellThatStartsWhileItsWindowClosesIsStopped(t *testing.T) {
	for _, answeredFirst := range []bool{false, true} {
		b := slowShells{&fakeBridge{}, make(chan struct{})}
		m := openMain(t, b)
		b.emit = m.Emit
		m.until(t, "the pods", func() bool { return len(m.pods.items) > 0 })
		m.drawer.openShell(fakePods()[0])
		s := m.drawer.active.shell
		m.until(t, "the start", func() bool { return s.starting })
		if answeredFirst {
			close(b.answer)
			time.Sleep(20 * time.Millisecond) // the answer waits for the UI thread, which never gets to it
		}
		m.ui.Close() // as the host does before it calls Close
		m.win.view.Close()
		if !answeredFirst {
			close(b.answer)
		}
		for deadline := time.Now().Add(time.Second); !b.has("stop s1"); time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				t.Errorf("the shell goes on; answered before the window closed: %v", answeredFirst)
				break
			}
		}
	}
}
