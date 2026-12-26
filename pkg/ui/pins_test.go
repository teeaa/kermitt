package ui

import (
	"testing"

	"github.com/teeaa/kermitt/pkg/ipc"
)

func TestPodPattern(t *testing.T) {
	for pod, want := range map[string]string{
		"web-api-589fc485f5-9m74p":   "web-api-*",
		"db-migration-job-v12-2n98r": "db-migration-job-v12-*",
		"redis-cache-0":              "redis-cache-*",
		"standalone":                 "standalone",
		"":                           "*",
	} {
		if got := podPattern(pod); got != want {
			t.Errorf("podPattern(%q) = %q, want %q", pod, got, want)
		}
	}
	if got := pinLabel("web-api-*"); got != "Web Api" {
		t.Errorf("label %q", got)
	}
}

func TestPins(t *testing.T) {
	p := testPrefs(t)
	pinned := func(context, namespace, pod string) bool { _, ok := p.pinFor(context, namespace, pod); return ok }

	p.togglePin("ctx", "ns", "web-589fc485f5-9m74p")
	p.togglePin("ctx", "ns", "auth-service-0")
	p = newPrefs(p.store) // as after a restart
	if len(p.pins()) != 2 {
		t.Fatalf("pins %+v", p.pins())
	}
	if !pinned("ctx", "ns", "web-6c7d8e9f01-abcde") {
		t.Error("the pod that replaces a pinned one is not pinned")
	}
	for _, other := range [][3]string{
		{"other", "ns", "web-589fc485f5-9m74p"}, {"ctx", "other", "web-589fc485f5-9m74p"},
		{"ctx", "ns", "redis-0"}, {"ctx", "ns", "web-api-589fc485f5-9m74p"},
	} {
		if pinned(other[0], other[1], other[2]) {
			t.Errorf("%v is pinned", other)
		}
	}
	p.togglePin("ctx", "ns", "web-589fc485f5-9m74p")
	if pinned("ctx", "ns", "web-589fc485f5-9m74p") || len(p.pins()) != 1 {
		t.Errorf("not unpinned: %+v", p.pins())
	}
}

func TestAPinFindsItsPods(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.until(t, "the pods", func() bool { return len(m.pods.items) > 0 })

	m.pods.loaded([]ipc.PodSummary{{Name: "standalone", Namespace: "default", Status: "Running"}}, nil)
	m.prefs.togglePin(m.context, "default", "standalone")
	m.pods.find(m.prefs.pins()[0].PodPattern, "ALL")
	if len(m.pods.items) != 1 {
		t.Errorf("the pin of a pod without a controller shows %d pods, want 1", len(m.pods.items))
	}

	m.namespace = "empty"
	m.pods.loaded(nil, nil)
	m.pods.find("*", "ALL") // as a new pin does
	if got, _, _ := m.pods.message(); got != "No pods in empty" {
		t.Errorf("the pin of all pods says %q", got)
	}
}
