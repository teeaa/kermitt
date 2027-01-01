package ui

import (
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/teeaa/kermitt/pkg/ipc"
)

func testPod(name string, status ipc.PodPhase, restarts int32) ipc.PodSummary {
	return ipc.PodSummary{Name: name, Namespace: "ns", Status: status, RestartCount: restarts}
}

func TestAlertMonitor(t *testing.T) {
	type pods = []ipc.PodSummary
	api := testPod("api", "Running", 0)
	noRestarts := defaultAlerts
	noRestarts.OnRestarted = false
	for _, tc := range []struct {
		name     string
		settings alertSettings
		updates  []pods
		want     []string // the titles after each update
	}{
		{"problems from before the start", defaultAlerts, []pods{{testPod("api", "CrashLoopBackOff", 9)}, {testPod("api", "CrashLoopBackOff", 9)}}, []string{"", ""}},
		{"restart", defaultAlerts, []pods{{api}, {testPod("api", "Running", 1)}}, []string{"", "Pod restarted"}},
		{"failure", defaultAlerts, []pods{{api}, {testPod("api", "CrashLoopBackOff", 0)}}, []string{"", "Pod failed"}},
		{"new pod", defaultAlerts, []pods{{api}, {api, testPod("web", "Running", 0)}}, []string{"", ""}},
		{"ordinary change", defaultAlerts, []pods{{testPod("api", "Pending", 0)}, {api}}, []string{"", ""}},
		{"failure after another alert", defaultAlerts, []pods{{api}, {testPod("api", "Running", 1)}, {testPod("api", "Error", 1)}}, []string{"", "Pod restarted", "Pod failed"}},
		{"scaled up from nothing", defaultAlerts, []pods{{}, {api}, {}, {testPod("api", "Error", 0)}}, []string{"", "", "", "Pod failed"}},
		{"failure with a restart", defaultAlerts, []pods{{api}, {testPod("api", "CrashLoopBackOff", 1)}}, []string{"", "Pod failed"}},
		{"image that can't be pulled", defaultAlerts, []pods{{testPod("api", "ContainerCreating", 0)}, {testPod("api", "ErrImagePull", 0)}, {testPod("api", "ImagePullBackOff", 0)}, {testPod("api", "ErrImagePull", 0)}}, []string{"", "Pod failed", "", ""}},
		{"new pod that fails", defaultAlerts, []pods{{api}, {api, testPod("web", "InvalidImageName", 0)}}, []string{"", "Pod failed"}},
		{"disabled", alertSettings{OnRestarted: true}, []pods{{api}, {testPod("api", "Running", 1)}}, []string{"", ""}},
		{"disabled trigger", noRestarts, []pods{{api}, {testPod("api", "Running", 1)}}, []string{"", ""}},
	} {
		var m alertMonitor
		for i, update := range tc.updates {
			if title, _ := m.update("ctx/ns", update, tc.settings); title != tc.want[i] {
				t.Errorf("%s: update %d gave %q, want %q", tc.name, i, title, tc.want[i])
			}
		}
	}
}

func ownedPod(name string, status ipc.PodPhase, controller string, created int64) ipc.PodSummary {
	p := testPod(name, status, 0)
	p.ControllerUID, p.CreatedAt = controller, time.Unix(created, 0)
	return p
}

func TestAlertsAboutReplacedPods(t *testing.T) {
	type pods = []ipc.PodSummary
	type step struct {
		after time.Duration
		pods  pods
		want  string
	}
	a, b, c := ownedPod("a", "Running", "rs", 0), ownedPod("b", "Pending", "rs", 1), ownedPod("c", "Pending", "rs", 1)
	going := ownedPod("a", "Terminating", "rs", 0)
	db, goingDB, newDB := ownedPod("db-0", "Running", "sts", 0), ownedPod("db-0", "Terminating", "sts", 0), ownedPod("db-0", "Pending", "sts", 1)
	for name, steps := range map[string][]step{
		"scaled up":                           {{0, pods{a}, ""}, {0, pods{a, b, c}, ""}},
		"a new job":                           {{0, pods{a}, ""}, {0, pods{a, ownedPod("job", "Pending", "job", 1)}, ""}},
		"deleted and replaced at once":        {{0, pods{a}, ""}, {0, pods{b}, "Pod replaced"}},
		"replaced while it shuts down":        {{0, pods{a}, ""}, {0, pods{going, b}, "Pod replaced"}, {30 * time.Second, pods{b}, ""}, {0, pods{b, c}, ""}},
		"replaced a moment later":             {{0, pods{a}, ""}, {0, pods{going}, ""}, {5 * time.Second, pods{going, b}, "Pod replaced"}},
		"one replaced and one added":          {{0, pods{a}, ""}, {0, pods{b, c}, "Pod replaced"}},
		"same name, after it shut down":       {{0, pods{db}, ""}, {0, pods{goingDB}, ""}, {30 * time.Second, pods{}, ""}, {time.Second, pods{newDB}, "Pod replaced"}},
		"same name, between two lists":        {{0, pods{goingDB}, ""}, {0, pods{newDB}, "Pod replaced"}},
		"scaled down, and up again later":     {{0, pods{a, b}, ""}, {0, pods{a}, ""}, {time.Minute, pods{a, c}, ""}},
		"another controller starts a new pod": {{0, pods{a, db}, ""}, {0, pods{a, ownedPod("b", "Pending", "rs", 1)}, ""}},
		"no controller":                       {{0, pods{testPod("x", "Running", 0)}, ""}, {0, pods{testPod("y", "Running", 0)}, ""}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var m alertMonitor
				for i, s := range steps {
					time.Sleep(s.after)
					if title, _ := m.update("ctx/ns", s.pods, defaultAlerts); title != s.want {
						t.Errorf("update %d gave %q, want %q", i, title, s.want)
					}
				}
			})
		})
	}
}

func TestAlertsAreCombinedFailuresFirst(t *testing.T) {
	var m alertMonitor
	m.update("s", []ipc.PodSummary{ownedPod("old", "Running", "rs", 0), testPod("a", "Running", 0), testPod("b", "Running", 0)}, defaultAlerts)
	title, message := m.update("s", []ipc.PodSummary{ownedPod("new", "Running", "rs", 1), testPod("a", "Running", 1), testPod("b", "CrashLoopBackOff", 0)}, defaultAlerts)
	var names []string
	for _, line := range strings.Split(message, "\n") {
		names = append(names, strings.Fields(line)[1])
	}
	if title != "3 pod alerts" || strings.Join(names, " ") != "b a new" {
		t.Errorf("%q: %q", title, message)
	}
}

func TestAlertsStartOverInAnotherNamespace(t *testing.T) {
	var m alertMonitor
	m.update("ctx/a", []ipc.PodSummary{testPod("a", "Running", 0)}, defaultAlerts)
	if title, _ := m.update("ctx/b", []ipc.PodSummary{testPod("web", "Running", 0)}, defaultAlerts); title != "" {
		t.Errorf("the switch raised %q", title)
	}
	if title, _ := m.update("ctx/b", []ipc.PodSummary{testPod("web", "Running", 1)}, defaultAlerts); title != "Pod restarted" {
		t.Errorf("got %q", title)
	}
}

// failingLater has a pod that fails at some point.
type failingLater struct {
	*fakeBridge
	fails atomic.Bool
}

func (b *failingLater) GetPods(string, bool) ([]ipc.PodSummary, error) {
	pods := fakePods()
	if b.fails.Load() {
		pods[0].Status = "CrashLoopBackOff"
	}
	return pods, nil
}

// The toolkit runs nothing for a hidden or minimised window, so after the start this only does what OnMain gets.
func TestAlertsArriveWhileTheWindowIsHidden(t *testing.T) {
	b := &failingLater{fakeBridge: &fakeBridge{}}
	a := fakeApp(t, b)
	main, alerts := make(chan func()), make(chan string, 1)
	a.OnMain = func(fn func()) {
		select {
		case main <- fn:
		case <-t.Context().Done():
		}
	}
	a.Notify = func(title, _ string, _ bool) error { alerts <- title; return nil }
	m := openApp(t, a)
	m.until(t, "the pods to compare the next ones with", func() bool { return m.monitor.previous != nil && !m.pods.loading })

	m.post(func() {}) // one that came just before, when there was still a frame to expect
	a.Emit(EventHidden, true)
	b.fails.Store(true)
	a.Emit(ipc.EventClusterRefresh, ipc.RefreshFromWatch)
	for timeout := time.After(5 * time.Second); ; {
		select {
		case fn := <-main:
			fn()
			if m.hiddenTimer != nil {
				m.hiddenTimer.Reset(0) // instead of hiddenRefresh
			}
		case title := <-alerts:
			if title != "Pod failed" {
				t.Errorf("alert %q", title)
			}
			return
		case <-timeout:
			t.Fatal("no alert")
		}
	}
}
