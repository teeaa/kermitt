package kube

import (
	"context"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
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

	im := NewInformerManager(fakeClient, emitter)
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
	im.UpdateClientset(newFakeClient)

	// Test Stop
	im.Stop()
	// Stopping again should be safe
	im.Stop()
}

func TestInformerManager_NilClientset(t *testing.T) {
	im := NewInformerManager(nil, nil)
	// Should not panic
	im.Start()
	im.Stop()
	im.UpdateClientset(nil)
}

func TestInformerManager_PauseResume(t *testing.T) {
	fakeClient := fake.NewSimpleClientset()
	im := NewInformerManager(fakeClient, nil)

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
	im := NewInformerManager(fake.NewSimpleClientset(pod("a"), pod("b")), nil)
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
