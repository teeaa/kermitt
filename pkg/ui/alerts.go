package ui

import (
	"fmt"
	"strings"

	"github.com/teeaa/kermitt/pkg/ipc"
)

type alertSettings struct {
	Enabled            bool `json:"enabled"`
	OnRestarted        bool `json:"onPodRestarted"`
	OnRecreated        bool `json:"onPodRecreated"`
	OnFailed           bool `json:"onPodFailed"`
	FocusWindow        bool `json:"actionFocusWindow"`
	NativeNotification bool `json:"actionNativeNotification"`
	Sound              bool `json:"actionSound"`
}

const alertsKey = "kermitt:alert-settings"

var defaultAlerts = alertSettings{Enabled: true, OnRestarted: true, OnRecreated: true, OnFailed: true, NativeNotification: true, Sound: true}

func (p *prefs) alerts() alertSettings { return loadJSON(p, alertsKey, defaultAlerts) }

type podState struct {
	restarts int32
	status   ipc.PodPhase
}

// alertMonitor compares each pod list with the one before it.
type alertMonitor struct {
	scope    string
	previous map[string]podState // nil when there is nothing to compare with yet
}

const maxListedAlerts = 5

// update takes a pod list loaded from scope (a context and namespace) and returns the one notification
// to show for what changed. The title is empty if there is none.
func (m *alertMonitor) update(scope string, pods []ipc.PodSummary, s alertSettings) (title, message string) {
	previous := m.previous
	if m.scope != scope {
		previous = nil
	}
	m.scope, m.previous = scope, make(map[string]podState, len(pods))
	for _, p := range pods {
		m.previous[p.Namespace+"/"+p.Name] = podState{p.RestartCount, p.Status}
	}
	if previous == nil || !s.Enabled {
		return "", ""
	}

	type alert struct{ title, message string }
	var failed, restarted, created []alert
	for _, p := range pods {
		before, known := previous[p.Namespace+"/"+p.Name]
		switch {
		// First, as a pod that starts to crash has often restarted too. One that already failed goes back and
		// forth between statuses such as ErrImagePull and ImagePullBackOff.
		case s.OnFailed && p.Status.Failing() && (!known || !before.status.Failing()):
			failed = append(failed, alert{"Pod failed", fmt.Sprintf("Pod %s in %s is now %s.", p.Name, p.Namespace, p.Status)})
		case s.OnRestarted && known && p.RestartCount > before.restarts:
			restarted = append(restarted, alert{"Pod restarted", fmt.Sprintf("Pod %s in %s restarted. Restarts so far: %d.", p.Name, p.Namespace, p.RestartCount)})
		case s.OnRecreated && !known:
			created = append(created, alert{"Pod created", fmt.Sprintf("Pod %s was created in %s.", p.Name, p.Namespace)})
		}
	}
	all := append(append(failed, restarted...), created...)
	if len(all) == 0 {
		return "", ""
	}
	title = all[0].title
	if len(all) > 1 {
		title = fmt.Sprintf("%d pod alerts", len(all))
	}
	var lines []string
	for _, a := range all[:min(len(all), maxListedAlerts)] {
		lines = append(lines, a.message)
	}
	if more := len(all) - len(lines); more > 0 {
		lines = append(lines, fmt.Sprintf("and %d more", more))
	}
	return title, strings.Join(lines, "\n")
}
