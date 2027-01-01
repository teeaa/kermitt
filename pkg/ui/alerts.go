package ui

import (
	"fmt"
	"maps"
	"strings"
	"time"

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

// podInstance tells a pod from an earlier one of the same name, as a StatefulSet reuses names.
type podInstance struct {
	namespace, name string
	created         int64
}

func instanceOf(p ipc.PodSummary) podInstance {
	return podInstance{p.Namespace, p.Name, p.CreatedAt.Unix()}
}

type podState struct {
	restarts   int32
	status     ipc.PodPhase
	controller string
}

type deletedPod struct {
	controller string
	at         time.Time
	replaced   bool
}

// alertMonitor compares each pod list with the one before it.
type alertMonitor struct {
	scope    string
	previous map[podInstance]podState // nil when there is nothing to compare with yet
	deleted  map[podInstance]deletedPod
}

const maxListedAlerts = 5

// A controller starts the replacement right away, but the next pod list can take hiddenRefresh to come.
// shortcut: scaling up this soon after a pod went looks like a replacement, compare with the replica count if that matters.
const replacedWithin = 2 * hiddenRefresh

// noteDeleted remembers the pods that went since the previous list. They count when they start to shut down,
// which is when a ReplicaSet replaces them, and again when they are gone, which a StatefulSet and a DaemonSet wait for.
func (m *alertMonitor) noteDeleted(previous map[podInstance]podState, now time.Time) {
	for key, before := range previous {
		after, listed := m.previous[key]
		if before.controller == "" || listed && (after.status != "Terminating" || before.status == "Terminating") {
			continue
		}
		if !m.deleted[key].replaced {
			m.deleted[key] = deletedPod{controller: before.controller, at: now}
		}
	}
	maps.DeleteFunc(m.deleted, func(key podInstance, d deletedPod) bool {
		_, listed := m.previous[key]
		return !listed && now.Sub(d.at) > replacedWithin
	})
}

// replaces is whether a new pod of the controller takes the place of a deleted one. Each deleted pod counts once.
func (m *alertMonitor) replaces(controller string, now time.Time) bool {
	for key, d := range m.deleted {
		if d.controller == controller && !d.replaced && now.Sub(d.at) <= replacedWithin {
			d.replaced = true
			m.deleted[key] = d
			return true
		}
	}
	return false
}

// update takes a pod list loaded from scope (a context and namespace) and returns the one notification
// to show for what changed. The title is empty if there is none.
func (m *alertMonitor) update(scope string, pods []ipc.PodSummary, s alertSettings) (title, message string) {
	previous, now := m.previous, time.Now()
	if m.scope != scope || previous == nil {
		previous, m.deleted = nil, map[podInstance]deletedPod{}
	}
	m.scope, m.previous = scope, make(map[podInstance]podState, len(pods))
	for _, p := range pods {
		m.previous[instanceOf(p)] = podState{p.RestartCount, p.Status, p.ControllerUID}
	}
	m.noteDeleted(previous, now)
	if previous == nil || !s.Enabled {
		return "", ""
	}

	type alert struct{ title, message string }
	var failed, restarted, replaced []alert
	for _, p := range pods {
		before, known := previous[instanceOf(p)]
		switch {
		// First, as a pod that starts to crash has often restarted too. One that already failed goes back and
		// forth between statuses such as ErrImagePull and ImagePullBackOff.
		case s.OnFailed && p.Status.Failing() && (!known || !before.status.Failing()):
			failed = append(failed, alert{"Pod failed", fmt.Sprintf("Pod %s in %s is now %s.", p.Name, p.Namespace, p.Status)})
		case s.OnRestarted && known && p.RestartCount > before.restarts:
			restarted = append(restarted, alert{"Pod restarted", fmt.Sprintf("Pod %s in %s restarted. Restarts so far: %d.", p.Name, p.Namespace, p.RestartCount)})
		case s.OnRecreated && !known && m.replaces(p.ControllerUID, now):
			replaced = append(replaced, alert{"Pod replaced", fmt.Sprintf("Pod %s in %s replaces a deleted one.", p.Name, p.Namespace)})
		}
	}
	all := append(append(failed, restarted...), replaced...)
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
