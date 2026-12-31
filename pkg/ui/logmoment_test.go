package ui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/teeaa/kermitt/pkg/ipc"
)

func TestLogsAroundATime(t *testing.T) {
	b := &fakeBridge{}
	m := openMain(t, b)
	m.until(t, "the pods", func() bool { return len(m.pods.items) > 0 })
	at := time.Date(2026, 12, 24, 10, 15, 40, 0, time.UTC)
	open := func() { m.drawer.openAt("Deployment", "default", "api", "", fakePods()[:3], at, time.Minute) }
	open()
	p := m.drawer.active.pane
	m.until(t, "the line of that time in the middle", func() bool {
		return p.text.jumped != nil && p.text.hasLayout() && p.text.y.Offset > 0
	})
	// Both pods that answered, in order, under the note of one of them
	if len(p.lines) != 121 || !p.lines[0].banner || !strings.Contains(p.lines[0].text, "newer than that") {
		t.Fatalf("%d lines, the first is %q", len(p.lines), p.lines[0].text)
	}
	if a, b := p.lines[1], p.lines[2]; a.timestamp != b.timestamp || a.pod == b.pod {
		t.Errorf("the lines are not in order: %q of %s, %q of %s", a.timestamp, a.pod, b.timestamp, b.pod)
	}
	if got := p.text.jumped.timestamp; got != "2026-12-24T10:15:40Z" {
		t.Errorf("jumped to %s", got)
	}
	top, _ := p.text.place(logPos{row: nearestRow(p.visible, at)})
	if top < p.text.y.Offset || top > p.text.y.Offset+p.text.y.View {
		t.Errorf("the line is at %v, the view at %v", top, p.text.y.Offset)
	}
	if !strings.Contains(p.problem, "timed out") || p.title != "api (3 pods)" || p.text.following {
		t.Errorf("problem %q, title %q, following %v", p.problem, p.title, p.text.following)
	}

	p.event(ipc.ResourceChangeEvent{ResourceType: "pod", Action: "delete", Name: fakePods()[0].Name, Namespace: "default", Context: "acme-prod"})
	open()
	if len(m.drawer.tabs) != 1 || p.any(streamConnecting) || p.streams[0].gone {
		t.Errorf("%d tabs, streams %+v", len(m.drawer.tabs), p.streams[0])
	}

	var window LogTarget
	p.popOut = func(target LogTarget) { window = target }
	p.openMore()
	m.menu[slices.IndexFunc(m.menu, func(it menuItem) bool { return it.Label == "Open in new window" })].Do()
	if !window.At.Equal(at) || window.Around != time.Minute || window.Kind != "Deployment" {
		t.Errorf("the window gets %+v", window)
	}

	// Another time range goes on to the live logs, and then the same time needs a tab again
	p.at = time.Time{}
	p.restart()
	m.until(t, "the live logs", func() bool { return p.any(streamLive) && len(p.lines) == 3*len(fakeLines) })
	if !p.followsPods() || !p.text.following {
		t.Error("the live logs are not followed")
	}
	open()
	if len(m.drawer.tabs) != 2 {
		t.Errorf("%d tabs", len(m.drawer.tabs))
	}
}
