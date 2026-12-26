package kube

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	clienttesting "k8s.io/client-go/testing"
)

func TestStreamReconnectsUntilTheContainerHasFinished(t *testing.T) {
	at := func(second int) string {
		return time.Date(2026, 1, 1, 0, 0, second, 5, time.UTC).Format(time.RFC3339Nano)
	}
	running := corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}
	exited := corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 1}}
	// What the server says at each connection: the log, and then the container
	steps := []struct {
		log   string
		run   string
		state corev1.ContainerState
	}{
		{at(1) + " a\n" + at(2) + " b\n" + at(2) + " c\n", "r1", running},
		{at(2) + " b\n" + at(2) + " c\n" + at(2) + " d\n" + at(3) + " e\n", "r2", running},
		{at(4) + " f\n", "r2", exited},
	}

	synctest.Test(t, func(t *testing.T) {
		clientset := fake.NewClientset()
		var mu sync.Mutex
		var got []string
		var since []*metav1.Time
		say := func(s string) {
			mu.Lock()
			defer mu.Unlock()
			got = append(got, s)
		}
		opened := 0
		clientset.PrependReactor("get", "pods", func(a clienttesting.Action) (bool, runtime.Object, error) {
			mu.Lock()
			defer mu.Unlock()
			if a.GetSubresource() == "log" {
				since = append(since, a.(clienttesting.GenericAction).GetValue().(*corev1.PodLogOptions).SinceTime)
				opened++
				return true, &runtime.Unknown{Raw: []byte(steps[opened-1].log)}, nil
			}
			now := steps[opened-1]
			return true, &corev1.Pod{
				Spec:   corev1.PodSpec{RestartPolicy: corev1.RestartPolicyNever, Containers: []corev1.Container{{Name: "app"}}},
				Status: corev1.PodStatus{Phase: corev1.PodRunning, ContainerStatuses: []corev1.ContainerStatus{{Name: "app", ContainerID: now.run, State: now.state}}},
			}, nil
		})
		away := true
		err := NewLogStreamManager().StartStream(context.Background(), clientset, "s", LogStreamOptions{
			Namespace: "ns", PodName: "api", ContainerName: "app", Follow: true, Timestamps: true,
			Reconnect: func() (kubernetes.Interface, error) {
				if away {
					away = false
					return nil, errors.New("another context is active")
				}
				return clientset, nil
			},
			OnStatus: say,
		}, func(line string) { say(line[len(line)-1:]) }, func(reason string) { say(reason) }, func(err error) { t.Error(err) })
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		want := []string{"a", "b", "c", LogReconnecting, LogReconnected, "d", "e", LogReconnecting, LogRestarted, "f", LogReconnecting, "eof"}
		if !slices.Equal(got, want) {
			t.Errorf("got  %q\nwant %q", got, want)
		}
		if len(since) != 3 || since[0] != nil || since[1].Second() != 2 || since[2].Second() != 3 {
			t.Errorf("opened from %v", since)
		}
	})
}

func TestStreamEndsWhenItsContainerIsGone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// A pod of a StatefulSet can come back under the same name with other containers
		clientset := fake.NewClientset(&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: "db-0"},
			Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "renamed"}}},
			Status:     corev1.PodStatus{Phase: corev1.PodRunning},
		})
		mgr := NewLogStreamManager()
		err := mgr.StartStream(context.Background(), clientset, "s", LogStreamOptions{
			Namespace: "ns", PodName: "db-0", ContainerName: "app", Follow: true, Timestamps: true,
			Reconnect: func() (kubernetes.Interface, error) { return clientset, nil },
		}, nil, nil, func(err error) { t.Error(err) })
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if mgr.HasStream("s") {
			t.Error("the stream still tries to reconnect")
			mgr.StopAll()
		}
	})
}

func TestContainerFinished(t *testing.T) {
	always := corev1.ContainerRestartPolicyAlways
	stopped := func(code int32) corev1.ContainerStatus {
		return corev1.ContainerStatus{Name: "c", State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: code}}}
	}
	pod := func(policy corev1.RestartPolicy) *corev1.Pod {
		return &corev1.Pod{Spec: corev1.PodSpec{RestartPolicy: policy, Containers: []corev1.Container{{Name: "c"}}}}
	}
	setup := &corev1.Pod{Spec: corev1.PodSpec{RestartPolicy: corev1.RestartPolicyAlways, InitContainers: []corev1.Container{{Name: "c"}}}}
	sidecar := &corev1.Pod{Spec: corev1.PodSpec{RestartPolicy: corev1.RestartPolicyNever, InitContainers: []corev1.Container{{Name: "c", RestartPolicy: &always}}}}
	debug := pod(corev1.RestartPolicyAlways)
	debug.Spec.Containers[0].Name = "app"
	debug.Spec.EphemeralContainers = []corev1.EphemeralContainer{{EphemeralContainerCommon: corev1.EphemeralContainerCommon{Name: "c"}}}
	done := pod(corev1.RestartPolicyAlways)
	done.Status.Phase = corev1.PodSucceeded
	for name, tt := range map[string]struct {
		pod    *corev1.Pod
		status corev1.ContainerStatus
		want   bool
	}{
		"always restarts":        {pod(corev1.RestartPolicyAlways), stopped(0), false},
		"job succeeded":          {pod(corev1.RestartPolicyOnFailure), stopped(0), true},
		"job tries again":        {pod(corev1.RestartPolicyOnFailure), stopped(1), false},
		"never restarts":         {pod(corev1.RestartPolicyNever), stopped(1), true},
		"init container is done": {setup, stopped(0), true},
		"init container failed":  {setup, stopped(1), false},
		"sidecar":                {sidecar, stopped(0), false},
		"debug container":        {debug, stopped(1), true},
		"waiting":                {pod(corev1.RestartPolicyAlways), corev1.ContainerStatus{}, false},
		"pod is done":            {done, corev1.ContainerStatus{}, true},
	} {
		container, _ := containerIn(tt.pod, "c")
		if got := containerFinished(tt.pod, container, tt.status); got != tt.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
