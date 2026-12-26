package ui

import (
	"testing"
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
