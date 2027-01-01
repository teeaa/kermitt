package ui

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/teeaa/kermitt/pkg/ipc"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
)

func press(t *testing.T, w *win, key fluidui.Key, mods fluidui.Modifiers) {
	t.Helper()
	if err := w.ui.KeyDownWithModifiers(key, mods); err != nil {
		t.Fatal(err)
	}
}

func TestDrawerShowsSearchesAndEndsAPodLog(t *testing.T) {
	b := &fakeBridge{}
	m := openMain(t, b)
	m.until(t, "the pods", func() bool { return len(m.pods.items) > 0 })
	pod := fakePods()[0]
	m.drawer.openPod(pod, false)
	pane := m.drawer.active.pane
	m.until(t, "the lines on screen", func() bool {
		return len(pane.text.rows) == len(fakeLines) && pane.text.bounds.H > 100 && !pane.any(streamConnecting)
	})
	if !b.has("logs acme-prod default/" + pod.Name + " app") {
		t.Errorf("calls: %q", b.calls)
	}
	m.drawer.openPod(pod, false)
	if len(m.drawer.tabs) != 1 {
		t.Errorf("a pod that is open got %d tabs", len(m.drawer.tabs))
	}

	if !m.drawer.search() {
		t.Fatal("the search field did not open")
	}
	m.until(t, "the search field", func() bool { return m.ui.Focused() == logSearchID })
	pane.text.search("10.")
	if got := pane.text.status(); got != "1 of 2" {
		t.Errorf("search says %q", got)
	}

	pane.setRules(logRules{filters: []filterRule{{Type: "exclude", Pattern: "healthz", Active: true}}})
	if len(pane.visible) != len(fakeLines)-1 {
		t.Errorf("%d lines pass the filter", len(pane.visible))
	}

	// Formatted JSON takes more lines, and copying gives what is on screen
	pane.text.toggleJSON(1)
	if row := pane.text.rows[1]; row.lines != 9 || pane.text.rows[2].first != 10 {
		t.Errorf("the JSON takes %d lines and the next row starts at %d", row.lines, pane.text.rows[2].first)
	}
	pane.text.from, pane.text.to = logPos{0, 9}, logPos{1, 1}
	if got := pane.text.selected(); got != "server on :8080\n{" {
		t.Errorf("selected %q", got)
	}

	b.emit(ipc.EventResourceChanged, ipc.ResourceChangeEvent{ResourceType: "pod", Action: "delete", Name: pod.Name, Namespace: "default", Context: "another"})
	b.emit(ipc.EventResourceChanged, ipc.ResourceChangeEvent{ResourceType: "pod", Action: "delete", Name: pod.Name, Namespace: "default", Context: "acme-prod"})
	m.until(t, "the pod to end", pane.terminated)
	last := pane.visible[len(pane.visible)-1]
	if !last.banner || !strings.Contains(last.text, "terminated") || pane.text.following {
		t.Errorf("last line %+v, following %v", last, pane.text.following)
	}
	m.drawer.close()
	if m.drawer.active != nil {
		t.Error("the drawer is still open")
	}
}

func TestScrollingUpLeavesTheNewestLine(t *testing.T) {
	text := newLogText(newWin(fakeApp(t, &fakeBridge{})))
	var lines []*logLine
	for range 200 {
		lines = append(lines, &logLine{text: "a line", cells: 6})
	}
	text.setLines(lines)
	size := fluidui.ElementSize{Width: 800, Height: 300}
	text.Layout(size)
	wheel := func(by float64) {
		text.HandleEvent(fluidui.CustomElementContext{}, fluidui.CustomElementEvent{Kind: fluidui.CustomWheel, DeltaY: by})
		text.Layout(size) // as every new line does
	}
	for range 5 {
		wheel(-3)
	}
	if got := text.y.Limit() - text.y.Offset; text.following || got != 15 {
		t.Errorf("following %v, %v above the end", text.following, got)
	}
	wheel(3)
	if !text.following || text.y.Offset != text.y.Limit() {
		t.Error("scrolling back down does not follow again")
	}
	start, _ := text.y.Handle()
	text.press(size.Width-2, start+5, false)
	text.move(size.Width-2, start+4)
	text.Layout(size)
	if text.following || text.y.Offset == text.y.Limit() {
		t.Error("the scrollbar slipped back to the end")
	}
}

func TestDrawerFollowsAllPodsOfAWorkload(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.until(t, "the pods", func() bool { return len(m.pods.items) > 0 })
	m.drawer.openWorkload("Deployment", "api", "default", "")
	pane := m.drawer.active.pane
	m.until(t, "the lines of three pods", func() bool { return len(pane.visible) == 3*len(fakeLines) })
	if pane.title != "api (3 pods)" {
		t.Errorf("title %q", pane.title)
	}
	pane.hidden[pane.streams[0].podKey()] = true
	pane.refilter()
	if len(pane.visible) != 2*len(fakeLines) {
		t.Errorf("%d lines with a pod hidden", len(pane.visible))
	}
	pane.remove(pane.streams[0])
	if pane.title != "api (2 pods)" {
		t.Errorf("title after removing a pod %q", pane.title)
	}
}

func TestDrawerFollowsNewPodsOfAWorkload(t *testing.T) {
	b := &fakeBridge{}
	m := openMain(t, b)
	m.until(t, "the pods", func() bool { return len(m.pods.items) > 0 })
	m.drawer.openWorkload("Deployment", "api", "default", "")
	pane := m.drawer.active.pane
	m.until(t, "the first pods", func() bool { return len(pane.streams) == 3 && !pane.any(streamConnecting) })
	pod := func(action, name, phase string) {
		b.emit(ipc.EventResourceChanged, ipc.ResourceChangeEvent{ResourceType: "pod", Action: action, Name: name, Namespace: "default", Context: "acme-prod", Phase: phase})
	}
	follows := func(name string) bool {
		return slices.ContainsFunc(pane.streams, func(s *podStream) bool { return s.Pod == name && s.state == streamLive })
	}

	// A StatefulSet gives a new pod the old name
	again := pane.streams[0].Pod
	pod("delete", again, "Terminated")
	m.until(t, "the pod to end", func() bool { return pane.streams[0].gone && pane.title == "api (2 pods)" })
	pod("update", again, "Running")
	m.until(t, "the new pod", func() bool { return follows(again) && pane.title == "api (3 pods)" })

	name := func(i int) string { return fmt.Sprintf("api-new-%02d", i) }
	b.mu.Lock()
	for i := range maxStreams {
		b.extra = append(b.extra, ipc.PodSummary{Name: name(i), Namespace: "default", Containers: []string{"app"}})
	}
	b.mu.Unlock()
	pod("update", "another-1", "Running")
	pod("add", name(0), "Pending")
	for i := range maxStreams {
		pod("update", name(i), "Running")
	}
	m.until(t, "as many pods as fit", func() bool { return len(pane.streams) == maxStreams && !pane.any(streamConnecting) })
	if pane.title != "api (25 of 28 pods)" || follows("another-1") || pane.others["another-1"] != podUnwanted {
		t.Errorf("title %q, others %v", pane.title, pane.others)
	}

	first := pane.streams[0].Pod
	pod("delete", first, "Terminated")
	m.until(t, "a waiting pod to take the place", func() bool {
		return pane.title == "api (25 of 27 pods)" && len(pane.streams) == maxStreams && !pane.any(streamConnecting) && !follows(first)
	})
	if !pane.text.following {
		t.Error("the log does not follow new lines any more")
	}
}

func TestLogShowsRestartsAndReconnects(t *testing.T) {
	b := &fakeBridge{}
	m := openMain(t, b)
	m.until(t, "the pods", func() bool { return len(m.pods.items) > 0 })
	m.drawer.openPod(fakePods()[0], false)
	pane := m.drawer.active.pane
	m.until(t, "the log", func() bool { return len(pane.lines) == len(fakeLines) && pane.any(streamLive) })
	id := "log-" + pane.target + "-app"
	b.emit(ipc.EventLogStreamStatus, ipc.StreamStatusPayload{StreamID: id, Status: ipc.StreamReconnecting})
	m.until(t, "the interruption", func() bool { _, state := pane.state(); return state == "Reconnecting…" && !pane.ended() })
	b.emit(ipc.EventLogStreamStatus, ipc.StreamStatusPayload{StreamID: id, Status: ipc.StreamRestarted})
	b.emit(ipc.EventLogStreamData, []ipc.LogPayload{{StreamID: id, Line: "hello again"}})
	m.until(t, "the new lines", func() bool { return len(pane.lines) == len(fakeLines)+2 && pane.any(streamLive) })
	if l := pane.lines[len(fakeLines)]; !l.banner || !strings.Contains(l.text, "restarted") {
		t.Errorf("before the new lines is %+v", l)
	}
	b.emit(ipc.EventLogStreamStatus, ipc.StreamStatusPayload{StreamID: id, Status: ipc.StreamReconnecting})
	m.until(t, "the interruption", func() bool { return pane.any(streamReconnecting) })
	m.drawer.close()
	m.until(t, "the stream to stop", func() bool { return b.has("stop " + id) })
}

func TestDrawerRunsAShell(t *testing.T) {
	b := &fakeBridge{}
	m := openMain(t, b)
	m.until(t, "the pods", func() bool { return len(m.pods.items) > 0 })
	m.drawer.openShell(fakePods()[0])
	s := m.drawer.active.shell
	m.until(t, "the session", func() bool { return s.session == "s1" })
	if s.columns < 100 {
		t.Errorf("the terminal has %d columns in a wide window", s.columns)
	}
	m.until(t, "the focus", func() bool { return strings.HasPrefix(m.ui.Focused(), terminalID) })
	m.ui.TextInput("ls")
	press(t, m.win, fluidui.KeyEnter, fluidui.Modifiers{})
	m.until(t, "the input to arrive", func() bool { return b.has("write s1 ls") && b.has("write s1 \r") })
	m.redraw("sidebar") // which leaves its room to the terminal for a moment
	m.until(t, "the redraw", func() bool { return len(m.dirty) == 0 })
	frames := 0
	m.until(t, "a few frames", func() bool { frames++; return frames > 4 })
	if b.has("resize s1") {
		t.Error("a redraw of the sidebar gave the shell another size")
	}
	press(t, m.win, "k", fluidui.Modifiers{})
	if m.pods.focus != -1 {
		t.Error("a key for the shell moved in the table")
	}
	b.emit(ipc.EventExecExitPrefix+"s1", ipc.ExecExitPayload{SessionID: "s1", ExitCode: 127, Error: "no compatible shell"})
	m.until(t, "the end", func() bool { return s.left })
	if s.problem != "no compatible shell" {
		t.Errorf("problem %q", s.problem)
	}
	press(t, m.win, fluidui.KeyF6, fluidui.Modifiers{Shift: true})
	m.until(t, "the focus on the tab", func() bool { return m.ui.Focused() == tabsFocusID })
	m.switchContext("acme-staging", nil)
	m.until(t, "the drawer to close", func() bool { return m.drawer.active == nil && m.context == "acme-staging" })
}

func TestShellKeepsTheFocus(t *testing.T) {
	b := &fakeBridge{}
	m := openMain(t, b)
	m.until(t, "the pods", func() bool { return len(m.pods.items) > 0 })
	m.drawer.openShell(fakePods()[0])
	s := m.drawer.active.shell
	terminal := terminalID + "-" + s.id
	m.until(t, "the session", func() bool { return s.session == "s1" && m.ui.Focused() == terminal })
	click := func(name string) {
		t.Helper()
		m.settle(t)
		for _, n := range m.ui.AccessibilityTree() {
			if n.Name == name {
				windows[m.win].Click(n.WidgetID)
				m.settle(t)
				if m.ui.Focused() != terminal {
					t.Errorf("after %q the focus is on %q", name, m.ui.Focused())
				}
				return
			}
		}
		t.Fatalf("no button %q", name)
	}
	click("Make larger")
	click("Make smaller")

	b.emit(ipc.EventExecExitPrefix+"s1", ipc.ExecExitPayload{SessionID: "s1", ExitCode: 127})
	m.until(t, "the end", func() bool { return s.left })
	if _, state := s.state(); s.problem != "" || state != "Ended" { // 127 is also what a mistyped last command leaves
		t.Errorf("problem %q, state %q", s.problem, state)
	}
	click("Open a new shell")
	if s.session != "s1" {
		t.Error("no new session")
	}
}

func TestShellEndsWhenItsConnectionHangs(t *testing.T) {
	b := &fakeBridge{stall: make(chan struct{})}
	defer close(b.stall)
	m := openMain(t, b)
	m.until(t, "the pods", func() bool { return len(m.pods.items) > 0 })
	m.drawer.openShell(fakePods()[0])
	s := m.drawer.active.shell
	m.until(t, "the session", func() bool { return s.session == "s1" })
	for range 5000 {
		s.send("x") // must not block, as this is the UI thread
	}
	m.until(t, "the end", func() bool { return s.left && s.problem != "" && b.has("stop s1") })
}

func TestStartingShellIgnoresTheOutputOfOthers(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	running, starting := &shell{w: m.win, session: "s1"}, &shell{w: m.win, starting: true}
	running.element()
	m.drawer.tabs = []*drawerTab{{shell: starting}, {shell: running}}
	defer func() { m.drawer.tabs = nil }()
	m.drawer.event(ipc.EventExecStdoutPrefix+"s1", "a lot")
	m.drawer.event(ipc.EventExecStdoutPrefix+"s2", "$ ")
	if len(starting.early) != 1 || starting.early[0].name != ipc.EventExecStdoutPrefix+"s2" {
		t.Errorf("kept %+v", starting.early)
	}
}

func TestLogWindowOutlivesAContextSwitch(t *testing.T) {
	b := &fakeBridge{}
	w := newWin(fakeApp(t, b))
	p := w.logWindow(LogTarget{Title: "api", Context: "acme-prod", Streams: []LogStream{{"default", "api-1", "app"}, {"default", "api-2", "app"}}})
	if err := w.mount(p.element()); err != nil {
		t.Fatal(err)
	}
	w.until(t, "the lines", func() bool { return len(p.visible) == 2*len(fakeLines) && !p.any(streamConnecting) })
	b.emit(ipc.EventContextChanged, ipc.KubeContext{Name: "acme-staging"})
	if !p.away() || !p.any(streamLive) {
		t.Error("the streams must go on, but not be started again")
	}
	w.view.Close()
	w.until(t, "the streams to stop", func() bool { return b.has("stop log-api-1-app") && b.has("stop log-api-2-app") })
}

func TestFieldsOfferWhatWasEnteredBefore(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.until(t, "the pods", func() bool { return len(m.pods.items) > 0 })
	m.prefs.remember("log-search", "timeout")
	m.prefs.remember("log-search", "error")
	m.drawer.openPod(m.pods.all[0], false)
	m.drawer.search()
	m.until(t, "the search field", func() bool { return m.ui.Focused() == logSearchID })
	query := m.drawer.active.pane.query
	settle := func() {
		t.Helper()
		frames := 0
		m.until(t, "a few frames", func() bool { frames++; return frames > 4 })
	}

	press(t, m.win, fluidui.KeyUp, fluidui.Modifiers{}) // the last one
	settle()
	if !m.isOpen(suggestionsID) || m.ui.Focused() != logSearchID {
		t.Fatalf("suggestions open: %v, focus on %q", m.isOpen(suggestionsID), m.ui.Focused())
	}
	press(t, m.win, fluidui.KeyEnter, fluidui.Modifiers{})
	settle()
	if query.Get() != "timeout" || m.isOpen(suggestionsID) {
		t.Errorf("picked %q, suggestions open: %v", query.Get(), m.isOpen(suggestionsID))
	}

	m.setField(logSearchID, query, "")
	press(t, m.win, fluidui.KeyDown, fluidui.Modifiers{})
	settle()
	press(t, m.win, fluidui.KeyEscape, fluidui.Modifiers{})
	settle()
	if m.isOpen(suggestionsID) || m.ui.Focused() != logSearchID {
		t.Errorf("Escape left suggestions open: %v, focus on %q", m.isOpen(suggestionsID), m.ui.Focused())
	}

	press(t, m.win, fluidui.KeyDown, fluidui.Modifiers{})
	settle()
	list, _ := m.ui.Bounds(suggestionsID + bodySuffix)
	x, y := list.X+20, list.Y+5+2.5*suggestionH // the second one
	m.ui.PointerDown(x, y)
	settle()
	m.ui.PointerUp(x, y)
	settle()
	if query.Get() == "" || m.isOpen(suggestionsID) || m.ui.Focused() != logSearchID {
		t.Errorf("a click picked %q, suggestions open: %v, focus on %q", query.Get(), m.isOpen(suggestionsID), m.ui.Focused())
	}

	m.setField(logSearchID, query, "refused")
	m.ui.Blur()
	settle()
	if got := m.prefs.history("log-search"); got[0] != "refused" {
		t.Errorf("leaving the field remembered %q", got)
	}
}

func TestASuggestionThatIsGoneIsNotChosen(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.until(t, "the pods", func() bool { return len(m.pods.items) > 0 })
	for _, path := range []string{"/tmp/a", "/tmp/b"} {
		m.prefs.remember("cp-remote-path", path)
	}
	m.openFiles("default", "api", "app", []string{"app"})
	m.settle(t)
	_ = m.ui.Focus("files-remote-path")
	for _, left := range []int{1, 0} {
		press(t, m.win, fluidui.KeyDown, fluidui.Modifiers{})
		m.settle(t)
		if m.suggested == "" {
			t.Fatal("the arrow key chose nothing")
		}
		list, _ := m.ui.Bounds(suggestionsID + bodySuffix)
		x, y := list.X+list.W-5-smallH/2, list.Y+5+1.5*suggestionH // Forget, in the first one
		m.ui.PointerDown(x, y)
		m.settle(t)
		m.ui.PointerUp(x, y)
		m.settle(t)
		if got := m.prefs.history("cp-remote-path"); len(got) != left || m.isOpen(suggestionsID) != (left > 0) {
			t.Fatalf("remembers %q, suggestions open: %v", got, m.isOpen(suggestionsID))
		}
		if m.suggested != "" {
			t.Errorf("%q is chosen, but forgotten", m.suggested)
		}
	}

	m.prefs.remember("cp-remote-path", "/tmp/c")
	press(t, m.win, fluidui.KeyDown, fluidui.Modifiers{})
	m.settle(t)
	m.close(filesID)
	if m.isOpen(suggestionsID) || m.suggested != "" {
		t.Errorf("suggestions open: %v, chosen %q", m.isOpen(suggestionsID), m.suggested)
	}
}

func TestTabSkipsWhatTheArrowKeysReach(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.until(t, "the pods", func() bool { return len(m.pods.items) > 0 })
	tab := func() string {
		press(t, m.win, fluidui.KeyTab, fluidui.Modifiers{})
		m.settle(t)
		return m.ui.Focused()
	}

	m.prefs.remember("log-search", "timeout")
	m.drawer.openPod(fakePods()[0], false)
	m.drawer.search()
	m.until(t, "the search field", func() bool { return m.ui.Focused() == logSearchID && len(m.dirty) == 0 })
	press(t, m.win, fluidui.KeyDown, fluidui.Modifiers{})
	m.until(t, "the suggestions", func() bool { return m.isOpen(suggestionsID) })
	inside, err := m.ui.InspectTree(suggestionsID)
	if err != nil || len(inside) < 5 {
		t.Fatalf("%d elements in the suggestions: %v", len(inside), err)
	}
	for _, e := range inside {
		if m.ui.FocusWidget(e.ID) { // unlike Focus, only what Tab reaches
			t.Errorf("Tab can stop at %q in the suggestions", e.AccessibleName)
		}
	}
	_ = m.ui.Focus(logSearchID)
	if at := tab(); at == logSearchID || m.isOpen(suggestionsID) {
		t.Errorf("Tab stays in the field: focus on %q, suggestions open: %v", at, m.isOpen(suggestionsID))
	}

	_ = m.ui.Focus(tabsFocusID)
	tab()
	if v, _ := m.ui.InspectElement(m.ui.Focused()); strings.HasPrefix(v.AccessibleName, "Close "+m.drawer.active.name()) {
		t.Errorf("Tab stops at %q", v.AccessibleName)
	}

	m.openPicker("namespace")
	m.settle(t)
	for range 5 {
		at := tab()
		for v, ok := m.ui.Lookup(at); ok; v, ok = m.ui.Lookup(v.Parent) {
			if strings.HasPrefix(v.ID, "option-") {
				t.Fatalf("Tab stops at %s", v.ID)
			}
		}
	}
}

func TestSaveAsPresetFocusesTheName(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.until(t, "the pods", func() bool { return len(m.pods.items) > 0 })
	m.drawer.openPod(m.pods.all[0], false)
	pane := m.drawer.active.pane
	pane.setRules(logRules{filters: []filterRule{{ID: "f", Type: "exclude", Pattern: "healthz", Active: true}}})
	pane.openFilters()
	m.settle(t)
	for _, n := range m.ui.AccessibilityTree() {
		if n.Name == "Save as preset…" {
			windows[m.win].Click(n.WidgetID)
			m.settle(t)
			if m.ui.Focused() != "preset-name" {
				t.Errorf("the focus is on %q", m.ui.Focused())
			}
			return
		}
	}
	t.Fatal("no button to save a preset")
}

func TestEscapeInADialogStepsBackFirst(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.until(t, "the pods", func() bool { return len(m.pods.items) > 0 })
	m.prefs.remember("log-filter-pattern", "healthz")
	m.prefs.remember("log-jump-timestamp", "-5m")
	m.drawer.openPod(m.pods.all[0], false)
	pane := m.drawer.active.pane
	m.until(t, "the log", func() bool { return len(pane.text.rows) > 0 && !pane.any(streamConnecting) })
	settle := func() {
		t.Helper()
		frames := 0
		m.until(t, "a few frames", func() bool { frames++; return frames > 4 })
	}
	m.prefs.remember("cp-remote-path", "/tmp/dump")
	for _, c := range []struct {
		dialog, field string
		open          func()
	}{
		{filtersID, "filter-pattern", pane.openFilters},
		{timeMenuID, "log-jump", pane.openTime},
		{filesID, "files-remote-path", func() { m.openFiles("default", "api", "app", []string{"app"}) }},
	} {
		dialog, field := c.dialog, c.field
		c.open()
		settle()
		_ = m.ui.Focus(field)
		size, _ := m.ui.Bounds(dialog)
		press(t, m.win, fluidui.KeyDown, fluidui.Modifiers{})
		settle()
		at, _ := m.ui.Bounds(field)
		list, ok := m.ui.Bounds(suggestionsID + bodySuffix)
		near := func(a, b float64) bool { return math.Abs(a-b) < 8 }
		if !ok || !near(list.X, at.X) || !near(list.Y, at.Y+at.H) && !near(list.Y+list.H, at.Y) {
			t.Errorf("%s: the suggestions are at %+v and the field at %+v", dialog, list, at)
		}
		if now, _ := m.ui.Bounds(dialog); now != size {
			t.Errorf("%s: suggestions changed it from %+v to %+v", dialog, size, now)
		}
		press(t, m.win, fluidui.KeyEscape, fluidui.Modifiers{})
		settle()
		if m.isOpen(suggestionsID) || !m.isOpen(dialog) || m.ui.Focused() != field {
			t.Errorf("%s: open %v, suggestions %v, focus on %q", dialog, m.isOpen(dialog), m.isOpen(suggestionsID), m.ui.Focused())
		}
		if m.suggested != "" {
			t.Errorf("%s: Enter would still pick %q", dialog, m.suggested)
		}
		press(t, m.win, fluidui.KeyEscape, fluidui.Modifiers{})
		settle()
		if m.isOpen(dialog) {
			t.Errorf("%s is still open", dialog)
		}
	}
}

func TestALogWindowLooksLikeTheDrawer(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.until(t, "the pods", func() bool { return len(m.pods.items) > 0 })
	m.prefs.set(timestampsKey, "false")
	m.prefs.set(wrapKey, "true")
	var target LogTarget
	m.OpenLogWindow = func(to LogTarget) error { target = to; return nil }
	m.drawer.openCombined(fakePods()[:1])
	p := m.drawer.active.pane
	m.until(t, "the lines", func() bool { return len(p.visible) == len(fakeLines) && len(m.dirty) == 0 })
	p.openMore()
	i := slices.IndexFunc(m.menu, func(it menuItem) bool { return it.Label == "Open in new window" })
	m.menu[i].Do()
	m.until(t, "the window", func() bool { return target.Title != "" })

	w := newWin(m.App)
	t.Cleanup(w.view.Close)
	popped := w.logWindow(target).text
	if popped.timestamps || !popped.wrapped || !popped.prefixes {
		t.Errorf("timestamps %v, wrapped %v, pod names %v", popped.timestamps, popped.wrapped, popped.prefixes)
	}
}
