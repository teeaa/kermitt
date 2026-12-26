package ui

import (
	"strings"
	"testing"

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
		{"new pod", defaultAlerts, []pods{{api}, {api, testPod("web", "Running", 0)}}, []string{"", "Pod created"}},
		{"ordinary change", defaultAlerts, []pods{{testPod("api", "Pending", 0)}, {api}}, []string{"", ""}},
		{"failure after another alert", defaultAlerts, []pods{{api}, {api, testPod("b", "Running", 0)}, {testPod("api", "Error", 0), testPod("b", "Running", 0)}}, []string{"", "Pod created", "Pod failed"}},
		{"scaled up from nothing", defaultAlerts, []pods{{}, {api}, {}, {testPod("api", "Error", 0)}}, []string{"", "Pod created", "", "Pod failed"}},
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

func TestAlertsAreCombinedFailuresFirst(t *testing.T) {
	var m alertMonitor
	m.update("s", []ipc.PodSummary{testPod("a", "Running", 0), testPod("b", "Running", 0)}, defaultAlerts)
	title, message := m.update("s", []ipc.PodSummary{testPod("new", "Running", 0), testPod("a", "Running", 1), testPod("b", "CrashLoopBackOff", 0)}, defaultAlerts)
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
