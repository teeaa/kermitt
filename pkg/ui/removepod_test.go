package ui

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/teeaa/kermitt/pkg/ipc"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
)

// differentPods has pods of which only api has two containers, and the logs of worker and migrate cannot be read.
type differentPods struct{ *fakeBridge }

func (b differentPods) GetContainerDetails(context, namespace, pod string) ([]ipc.ContainerDetail, error) {
	all, err := b.fakeBridge.GetContainerDetails(context, namespace, pod)
	if !strings.HasPrefix(pod, "api") {
		all = all[:1]
	}
	return all, err
}

func (b differentPods) StartLogStream(r ipc.LogStreamRequest) (string, error) {
	if strings.HasPrefix(r.PodName, "worker") || strings.HasPrefix(r.PodName, "migrate") {
		return "", errors.New("no logs of " + r.PodName)
	}
	return b.fakeBridge.StartLogStream(r)
}

func openDifferent(t *testing.T) *mainWindow {
	t.Helper()
	b := differentPods{&fakeBridge{}}
	m := openMain(t, b)
	b.emit = m.Emit
	m.until(t, "the pods", func() bool { return len(m.pods.items) > 0 })
	return m
}

// has is whether a control with this name is on screen.
func (w *win) has(name string) bool {
	return slices.ContainsFunc(w.ui.AccessibilityTree(), func(n fluidui.AccessibilityNode) bool { return n.Name == name })
}

func (w *win) click(t *testing.T, name string) {
	t.Helper()
	w.until(t, "the control "+name, func() bool {
		return len(w.dirty) == 0 && slices.ContainsFunc(w.ui.AccessibilityTree(), func(n fluidui.AccessibilityNode) bool {
			return n.Name == name && w.ui.PerformAccessibilityAction(n.ID, fluidui.AccessibilityActivate)
		})
	})
}

func TestTheContainersToChooseFromAreThoseOfThePodThatIsLeft(t *testing.T) {
	m := openDifferent(t)
	api, web := fakePods()[0], fakePods()[2]
	m.drawer.openPod(api, false)
	p := m.drawer.active.pane
	m.until(t, "the containers of api", func() bool { return m.has("Container") })
	p.addPod(web)
	m.until(t, "both pods", func() bool { return !p.any(streamConnecting) })
	m.click(t, "Remove "+api.Name)
	m.settle(t)
	if len(p.streams) != 1 || m.has("Container") {
		t.Errorf("%d streams, a choice of containers: %v", len(p.streams), m.has("Container"))
	}

	p.addPod(api)
	m.until(t, "both pods again", func() bool { return !p.any(streamConnecting) })
	m.click(t, "Remove "+web.Name)
	m.until(t, "the containers of api again", func() bool { return m.has("Container") })
}

func TestAHiddenPodThatIsLeftCanBeShown(t *testing.T) {
	m := openDifferent(t)
	api, web := fakePods()[0], fakePods()[2]
	m.drawer.openPod(api, false)
	p := m.drawer.active.pane
	p.addPod(web)
	m.until(t, "the lines of both", func() bool { return len(p.visible) == 2*len(fakeLines) })
	m.click(t, "Hide logs for "+api.Name)
	m.click(t, "Remove "+web.Name)
	m.click(t, "Show logs for "+api.Name)
	m.until(t, "its lines", func() bool { return len(p.visible) == 2*len(fakeLines) })
}

func TestAHiddenPodThatIsAddedAgainIsShown(t *testing.T) {
	m := openDifferent(t)
	api, web := fakePods()[0], fakePods()[2]
	m.drawer.openPod(api, false)
	p := m.drawer.active.pane
	p.addPod(web)
	m.until(t, "the lines of both", func() bool { return len(p.visible) == 2*len(fakeLines) })
	m.click(t, "Hide logs for "+web.Name)
	m.click(t, "Remove "+web.Name)
	m.settle(t)
	p.refilter()
	if len(p.visible) != len(fakeLines) {
		t.Errorf("removing a hidden pod shows its lines: %d", len(p.visible))
	}
	m.click(t, "Add pod")
	m.click(t, "Add "+web.Name)
	m.until(t, "its lines", func() bool { return len(p.visible) == 3*len(fakeLines) })
}

func TestAProblemGoesWithItsPod(t *testing.T) {
	m := openDifferent(t)
	api, worker, migrate := fakePods()[0], fakePods()[1], fakePods()[3]
	m.drawer.openCombined([]ipc.PodSummary{api, worker, migrate})
	p := m.drawer.active.pane
	failed := func(n int) func() bool {
		return func() bool {
			count := 0
			for _, s := range p.streams {
				if s.state == streamFailed {
					count++
				}
			}
			return count == n && !p.any(streamConnecting)
		}
	}
	m.until(t, "two failures", failed(2))
	of := func(name string) *podStream {
		return p.streams[slices.IndexFunc(p.streams, func(s *podStream) bool { return s.Pod == name })]
	}
	for _, pods := range [][2]string{{worker.Name, migrate.Name}, {migrate.Name, worker.Name}} {
		p.failed(of(pods[0]), "refused") // the last to fail is the one that shows
		p.remove(of(pods[0]))
		if !strings.Contains(p.problem, pods[1]) {
			t.Errorf("without %s the problem is %q", pods[0], p.problem)
		}
		p.addPod(ipc.PodSummary{Name: pods[0], Namespace: "default"})
		m.until(t, "two failures again", failed(2))
	}

	p.remove(of(worker.Name))
	p.event(ipc.ResourceChangeEvent{ResourceType: "pod", Action: "delete", Name: migrate.Name})
	if p.problem != "" {
		t.Errorf("without failed pods the problem is %q", p.problem)
	}
}

func TestTheListOfMorePodsFollowsWhatIsRemoved(t *testing.T) {
	m := openDifferent(t)
	pods := fakePods()
	m.drawer.openCombined(pods[:4])
	m.click(t, "+ 2 more pods")
	m.click(t, "Remove "+pods[3].Name)
	m.until(t, "the shorter list", func() bool { return !m.has("Remove " + pods[3].Name) })
	if !m.isOpen(morePodsID) {
		t.Fatal("the list closed with a pod in it")
	}
	m.click(t, "Remove "+pods[2].Name)
	m.until(t, "the list to close", func() bool { return !m.isOpen(morePodsID) })
}
