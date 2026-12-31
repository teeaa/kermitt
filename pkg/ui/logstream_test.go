package ui

import (
	"errors"
	"testing"
	"time"

	"github.com/teeaa/kermitt/pkg/ipc"
)

// answeredLogs lets a test answer every request for a log with the ID of its stream, or none if it fails.
type answeredLogs struct {
	*fakeBridge
	requests chan chan string
}

func (b answeredLogs) StartLogStream(ipc.LogStreamRequest) (string, error) {
	answer := make(chan string)
	b.requests <- answer
	id := <-answer
	if id == "" {
		return "", errors.New("pod not found")
	}
	b.emit(ipc.EventLogStreamData, []ipc.LogPayload{{StreamID: id, Line: "from " + id}})
	return id, nil
}

// connecting is a log window whose only stream has been asked for, but not answered.
func connecting(t *testing.T) (b answeredLogs, w *win, p *logPane, answer chan string) {
	t.Helper()
	b = answeredLogs{&fakeBridge{}, make(chan chan string)}
	a := fakeApp(t, b)
	b.emit = a.Emit
	w = newWin(a)
	p = w.logWindow(LogTarget{Title: "api", Context: "acme-prod", Streams: []LogStream{{"default", "api-0", "app"}}})
	if err := w.mount(p.element()); err != nil {
		t.Fatal(err)
	}
	return b, w, p, <-b.requests
}

func (w *win) settle(t *testing.T) {
	t.Helper()
	settled := time.Now().Add(100 * time.Millisecond)
	w.until(t, "what is under way", func() bool { return time.Now().After(settled) })
}

var podDeleted = ipc.ResourceChangeEvent{ResourceType: "pod", Action: "delete", Namespace: "default", Name: "api-0"}

func TestAStreamOfAPodDeletedWhileConnectingIsStopped(t *testing.T) {
	b, w, p, answer := connecting(t)
	defer w.view.Close()
	p.event(podDeleted)
	answer <- "a"
	w.until(t, "the stream to stop", func() bool { return b.has("stop a") })
	w.settle(t)
	if p.streams[0].state != streamEnded || len(p.lines) != 1 || !p.lines[0].banner {
		t.Errorf("state %v, %d lines", p.streams[0].state, len(p.lines))
	}

	_, w, p, answer = connecting(t)
	defer w.view.Close()
	p.event(podDeleted)
	answer <- ""
	w.settle(t)
	if p.streams[0].state != streamEnded || p.problem != "" {
		t.Errorf("state %v, problem %q", p.streams[0].state, p.problem)
	}
}

func TestAPodMadeAgainWhileConnectingIsReadOnce(t *testing.T) {
	b, w, p, first := connecting(t)
	p.event(podDeleted)
	p.start(p.streams[0], nil) // as podStarted does for a StatefulSet
	second := <-b.requests
	second <- "b"
	w.until(t, "the second stream", func() bool { return p.streams[0].state == streamLive && len(p.lines) == 2 })
	first <- "a"
	w.until(t, "the first stream to stop", func() bool { return b.has("stop a") })
	w.settle(t)
	if len(p.lines) != 2 || p.lines[1].text != "from b" || b.has("stop b") {
		t.Errorf("%d lines, calls %q", len(p.lines), b.calls)
	}
	w.view.Close()
	w.until(t, "the second stream to stop", func() bool { return b.has("stop b") })
}

func TestAStreamThatStartsJustBeforeItsWindowClosesIsStopped(t *testing.T) {
	b, w, _, answer := connecting(t)
	answer <- "a"
	time.Sleep(20 * time.Millisecond) // the answer waits for the UI thread, which never gets to it
	w.ui.Close()
	w.view.Close()
	for deadline := time.Now().Add(time.Second); !b.has("stop a"); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the stream goes on")
		}
	}
}

// The race detector finds what this is about: lines are read on another goroutine.
func TestChoosingAContainerWhileLinesArrive(t *testing.T) {
	b := &fakeBridge{}
	a := fakeApp(t, b)
	w := newWin(a)
	p := w.logWindow(LogTarget{Title: "api", Context: "acme-prod", Streams: []LogStream{{"default", "api-0", "app"}}})
	if err := w.mount(p.element()); err != nil {
		t.Fatal(err)
	}
	defer w.view.Close()
	done, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-done:
				return
			default:
				a.Emit(ipc.EventLogStreamData, []ipc.LogPayload{{StreamID: "log-api-0-app", Line: "x"}, {StreamID: "log-api-0-sidecar", Line: "x"}})
			}
		}
	}()
	for i := range 40 {
		w.until(t, "the stream", func() bool { return p.streams[0].state == streamLive })
		p.selectContainer([]string{"sidecar", "app"}[i%2])
	}
	close(done)
	<-stopped
}

// slowPods finds the pods of a workload only when it is told to.
type slowPods struct {
	*fakeBridge
	answer chan struct{}
}

func (b slowPods) GetControllerPods(context, namespace, kind, name string) ([]ipc.PodSummary, error) {
	<-b.answer
	return b.fakeBridge.GetControllerPods(context, namespace, kind, name)
}

func TestAWorkloadCanBeChangedOrClosedWhileItsPodsAreLookedUp(t *testing.T) {
	b := slowPods{&fakeBridge{}, make(chan struct{})}
	m := openMain(t, b)
	b.emit = m.Emit
	m.until(t, "the pods", func() bool { return len(m.pods.items) > 0 })
	m.drawer.openWorkload("Deployment", "closed", "default", "")
	closed := m.drawer.active.pane
	m.drawer.close()
	m.drawer.openWorkload("Deployment", "api", "default", "")
	pane := m.drawer.active.pane
	pane.span = timeRanges[1]
	pane.restart() // as choosing a time range does
	close(b.answer)
	m.until(t, "the lines of three pods", func() bool { return len(pane.visible) == 3*len(fakeLines) })
	m.settle(t)
	if len(closed.streams) != 0 {
		t.Errorf("the closed tab reads %d streams", len(closed.streams))
	}
}
