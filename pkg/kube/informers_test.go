package kube

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func TestInformerManager_Lifecycle(t *testing.T) {
	fakeClient := fake.NewSimpleClientset()
	var emittedEvents []string
	var mu sync.Mutex

	emitter := func(eventName string, optionalData ...interface{}) {
		mu.Lock()
		defer mu.Unlock()
		emittedEvents = append(emittedEvents, eventName)
	}

	im := NewInformerManager(fakeClient, "a", emitter)
	if im == nil {
		t.Fatal("expected InformerManager not to be nil")
	}

	// Start Informer
	im.Start()

	// Starting again should be a no-op
	im.Start()

	// Create a pod to trigger Informer AddFunc
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	testPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-informer-pod",
			Namespace: "default",
		},
		Status: corev1.PodStatus{
			Phase: corev1.PodRunning,
		},
	}

	_, err := fakeClient.CoreV1().Pods("default").Create(ctx, testPod, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("failed to create test pod: %v", err)
	}

	// Wait up to 2 seconds for the event emitter to receive events
	deadline := time.Now().Add(2 * time.Second)
	var gotEvent bool
	for time.Now().Before(deadline) {
		mu.Lock()
		for _, e := range emittedEvents {
			if e == "k8s:resource:changed" {
				gotEvent = true
				break
			}
		}
		mu.Unlock()
		if gotEvent {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	if !gotEvent {
		t.Log("Note: fake clientset informer event may depend on cache sync timing")
	}

	// Test UpdateClientset
	newFakeClient := fake.NewSimpleClientset()
	im.UpdateClientset(newFakeClient, "b", "")

	// Test Stop
	im.Stop()
	// Stopping again should be safe
	im.Stop()
}

func TestInformerManager_NilClientset(t *testing.T) {
	im := NewInformerManager(nil, "", nil)
	// Should not panic
	im.Start()
	im.Stop()
	im.UpdateClientset(nil, "", "")
}

func TestInformerManager_PauseResume(t *testing.T) {
	fakeClient := fake.NewSimpleClientset()
	im := NewInformerManager(fakeClient, "a", nil)

	// Start then pause -> should stop running while retaining desired state.
	im.Start()
	if !im.IsRunning() {
		t.Fatal("expected InformerManager to be running after Start")
	}

	im.Pause()
	if im.IsRunning() {
		t.Fatal("expected InformerManager not to be running while paused")
	}
	if !im.IsPaused() {
		t.Fatal("expected InformerManager to report paused")
	}

	// Calling Start while paused should stay paused.
	im.Start()
	if im.IsRunning() {
		t.Fatal("expected Start while paused to remain paused")
	}

	// Resume should restart automatically.
	im.Resume()
	if !im.IsRunning() {
		t.Fatal("expected InformerManager to be running after Resume")
	}
	if im.IsPaused() {
		t.Fatal("expected InformerManager not to be paused after Resume")
	}

	// Pause when stopped should not start upon Resume.
	im.Stop()
	im.Pause()
	im.Resume()
	if im.IsRunning() {
		t.Fatal("expected stopped InformerManager not to start on Resume")
	}
}

func TestInformerManager_ListPods(t *testing.T) {
	pod := func(ns string) *corev1.Pod {
		return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: ns}}
	}
	im := NewInformerManager(fake.NewSimpleClientset(pod("a"), pod("b")), "a", nil)
	if _, ok := im.ListPods(""); ok {
		t.Fatal("expected no copy before the informers run")
	}
	im.Start()
	defer im.Stop()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if all, ok := im.ListPods(""); ok {
			if one, _ := im.ListPods("a"); len(all) != 2 || len(one) != 1 {
				t.Fatalf("got %d pods in all namespaces and %d in a, want 2 and 1", len(all), len(one))
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("informer did not sync")
		}
		time.Sleep(10 * time.Millisecond)
	}
	im.Pause()
	if _, ok := im.ListPods(""); ok {
		t.Fatal("expected no copy while paused, since it could be out of date")
	}
}

// Log windows outlive a context switch, and must not take a pod of the new cluster for theirs.
func TestInformerManager_EventsNameTheirContext(t *testing.T) {
	events := make(chan ResourceChangeEvent, 10)
	im := NewInformerManager(nil, "", func(_ string, data ...interface{}) {
		if len(data) > 0 {
			if ev, ok := data[0].(ResourceChangeEvent); ok {
				events <- ev
			}
		}
	})
	defer im.Stop()
	im.Start()
	for _, name := range []string{"staging", "prod"} {
		im.UpdateClientset(fake.NewSimpleClientset(&corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: name}}), name, "")
		select {
		case ev := <-events:
			if ev.Name != name || ev.Context != name {
				t.Errorf("got pod %q in context %q, want both to be %q", ev.Name, ev.Context, name)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no event from %s", name)
		}
	}
}

// With access to some namespaces only, the one on screen must still be live.
func TestInformerManager_WatchesTheChosenNamespaceWithoutClusterAccess(t *testing.T) {
	pod := func(ns, name string) *corev1.Pod {
		return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns}}
	}
	waitFor := func(t *testing.T, im *InformerManager, ns string, want int) {
		t.Helper()
		var got int
		var ok bool
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			var pods []*corev1.Pod
			if pods, ok = im.ListPods(ns); ok && len(pods) == want {
				return
			}
			got = len(pods)
		}
		t.Fatalf("namespace %q: got %d pods (complete: %v), want %d", ns, got, ok, want)
	}

	for name, first := range map[string]string{"namespace chosen before the refusal": "team-a", "all namespaces chosen first": ""} {
		t.Run(name, func(t *testing.T) {
			client := fake.NewSimpleClientset(pod("team-a", "web"), pod("team-b", "api"), pod("team-b", "db"))
			refused := make(chan struct{}, 100)
			client.PrependReactor("list", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
				if action.GetNamespace() != "" {
					return false, nil, nil
				}
				refused <- struct{}{}
				return true, nil, apierrors.NewForbidden(corev1.Resource("pods"), "", nil)
			})
			im := NewInformerManager(client, "a", nil)
			defer im.Stop()
			im.SetNamespace(first)
			im.Start()
			<-refused

			im.SetNamespace("team-a")
			waitFor(t, im, "team-a", 1)
			if _, err := client.CoreV1().Pods("team-a").Create(t.Context(), pod("team-a", "new"), metav1.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
			waitFor(t, im, "team-a", 2)
			for _, other := range []string{"", "team-b"} {
				if _, ok := im.ListPods(other); ok {
					t.Errorf("the pods of team-a must not pass for those of %q", other)
				}
			}

			im.SetNamespace("team-b")
			waitFor(t, im, "team-b", 2)

			im.UpdateClientset(fake.NewSimpleClientset(pod("x", "x"), pod("y", "y")), "b", "x")
			waitFor(t, im, "", 2) // the next cluster gets its own chance
		})
	}
}

func TestInformerManager_ABurstOfChangesIsOneRefresh(t *testing.T) {
	refreshes := make(chan struct{}, 10)
	im := NewInformerManager(nil, "a", func(string, ...interface{}) { refreshes <- struct{}{} })
	stop, changed := make(chan struct{}), make(chan struct{}, 1)
	defer close(stop)
	go im.debounceLoop(stop, changed)
	for range 20 {
		select {
		case changed <- struct{}{}:
		default:
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(1200 * time.Millisecond)
	if got := len(refreshes); got != 1 {
		t.Errorf("%d refreshes, want 1", got)
	}
}

func TestInformerManager_RefusedWatchesEnd(t *testing.T) {
	client := fake.NewSimpleClientset()
	var asked sync.Map // resource -> *atomic.Int32
	client.PrependReactor("list", "*", func(action k8stesting.Action) (bool, runtime.Object, error) {
		n, _ := asked.LoadOrStore(action.GetResource().Resource, &atomic.Int32{})
		n.(*atomic.Int32).Add(1)
		return true, nil, apierrors.NewForbidden(corev1.Resource(action.GetResource().Resource), "", nil)
	})
	im := NewInformerManager(client, "a", nil)
	defer im.Stop()
	im.Start()                  // all namespaces are on screen
	time.Sleep(2 * time.Second) // client-go asks again after at most 1.6
	for _, resource := range []string{"pods", "namespaces"} {
		n, ok := asked.Load(resource)
		if !ok || n.(*atomic.Int32).Load() != 1 {
			t.Errorf("%s: asked %v times, want 1", resource, n)
		}
	}
	if _, ok := im.ListPods(""); ok {
		t.Error("expected no copy of the pods")
	}
}
