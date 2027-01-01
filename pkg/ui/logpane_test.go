package ui

import (
	"slices"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/fluidui"
)

func TestLogStreamTitles(t *testing.T) {
	s := func(pod, container string) *podStream {
		return &podStream{LogStream: LogStream{"web", pod, container}}
	}
	for _, tt := range []struct {
		streams []*podStream
		want    string
	}{
		{nil, "No pods"},
		{[]*podStream{s("a", "x")}, "a"},
		{[]*podStream{s("a", "x"), s("a", "y")}, "a (2 containers)"},
		{[]*podStream{s("a", "x"), s("b", "x")}, "Combined (2 pods)"},
	} {
		if got := streamsTitle(tt.streams); got != tt.want {
			t.Errorf("streamsTitle() = %q, want %q", got, tt.want)
		}
	}
	if got := podCount(30); got != "25 of 30 pods" {
		t.Errorf("podCount(30) = %q", got)
	}
}

// Every drain draws the window, so a tab that nobody sees collects its lines for longer.
func TestATabBehindAnotherCatchesUpWhenShown(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	behind := m.drawer.add("a", "Pod", "default", "a", "a")
	m.drawer.add("b", "Pod", "default", "b", "b")
	m.drawer.show(m.drawer.tabs[1])
	line := func() *logLine { return newLogLine(logLine{text: "ready"}) }
	running := make(chan struct{})
	behind.enqueue(running, line())
	m.until(t, "the first line", func() bool { return len(behind.lines) == 1 })
	if behind.wait != drainBehind {
		t.Errorf("waits %v behind another tab, want %v", behind.wait, drainBehind)
	}

	last := line()
	behind.enqueue(running, last)
	m.drawer.show(m.drawer.tabs[0])
	if n := len(behind.lines); n != 2 || behind.lines[1] != last {
		t.Errorf("shows %d lines, want both", n)
	}
	if behind.wait != drainEvery {
		t.Errorf("waits %v when shown, want %v", behind.wait, drainEvery)
	}

	for range maxLogLines + 5 {
		behind.enqueue(running, line())
	}
	behind.enqueue(running, last)
	if n := len(behind.queue); n != maxLogLines || behind.queue[n-1] != last {
		t.Errorf("%d lines wait, want the last %d", n, maxLogLines)
	}
}

// The pods of a combined log send their older lines one after the other.
func TestCombinedLogsAreInTimeOrder(t *testing.T) {
	p := newLogPane(newWin(fakeApp(t, &fakeBridge{})), "Combined", "default", "", "")
	p.setRules(logRules{filters: []filterRule{{ID: "f", Type: "exclude", Pattern: "drop", Active: true}}})
	p.text.Layout(fluidui.ElementSize{Width: 400, Height: 200})
	start := time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)
	line := func(pod, text string, second int) *logLine {
		return newLogLine(logLine{namespace: "default", pod: pod, text: text, timestamp: start.Add(time.Duration(second) * time.Second).Format(time.RFC3339Nano)})
	}
	check := func(lines []*logLine, want ...string) {
		t.Helper()
		var got, rows []string
		for _, l := range lines {
			got = append(got, l.text)
		}
		for _, r := range p.text.rows {
			rows = append(rows, r.logLine.text)
		}
		if !slices.Equal(got, want) || !slices.Equal(rows, want) {
			t.Fatalf("lines %q and rows %q, want %q", got, rows, want)
		}
	}

	p.append([]*logLine{line("a", "a10", 10), line("a", "a20", 20), line("a", "a30", 30)})
	p.text.showRow(1)
	p.append([]*logLine{line("b", "b5", 5), line("b", "drop", 15), line("b", "b20", 20), line("b", "b40", 40)})
	check(p.visible, "b5", "a10", "a20", "b20", "a30", "b40")
	if len(p.lines) != 7 || p.lines[2].text != "drop" {
		t.Errorf("%d lines, the third is %q", len(p.lines), p.lines[2].text)
	}
	if row := nearestRow(p.visible, start.Add(25*time.Second)); p.visible[row].text != "a30" {
		t.Errorf("jumps to %q", p.visible[row].text)
	}

	// A restart is known before the first lines of the new run arrive, when other pods may have said more
	restarted := bannerLine(LogStream{"default", "a", ""}, "restarted")
	p.append([]*logLine{restarted})
	p.append([]*logLine{line("a", "a35", 35), line("b", "b50", 50)})
	check(p.visible, "b5", "a10", "a20", "b20", "a30", restarted.text, "a35", "b40", "b50")

	// A full log drops the oldest lines, and not those that came first
	old := make([]*logLine, maxLogLines)
	for i := range old {
		old[i] = line("c", "c", -1)
	}
	p.append(old)
	if len(p.lines) != maxLogLines || p.lines[0].text != "c" || p.visible[len(p.visible)-1].text != "b50" {
		t.Errorf("%d lines, from %q to %q", len(p.lines), p.lines[0].text, p.visible[len(p.visible)-1].text)
	}
}
