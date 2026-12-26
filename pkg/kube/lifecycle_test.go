package kube

import (
	"context"
	"errors"
	"testing"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func TestDeletePod(t *testing.T) {
	ctx := context.Background()
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-pod",
			Namespace: "default",
		},
	}
	clientset := fake.NewSimpleClientset(pod)

	zeroGrace := int64(0)
	err := DeletePod(ctx, clientset, "default", "test-pod", &zeroGrace)
	if err != nil {
		t.Fatalf("expected DeletePod to succeed, got: %v", err)
	}

	// Verify pod is deleted
	_, err = clientset.CoreV1().Pods("default").Get(ctx, "test-pod", metav1.GetOptions{})
	if err == nil {
		t.Fatalf("expected pod to be deleted, but it still exists")
	}
}

func TestDeletePod_Validation(t *testing.T) {
	ctx := context.Background()
	clientset := fake.NewSimpleClientset()

	if err := DeletePod(ctx, nil, "default", "test-pod", nil); err == nil {
		t.Error("expected error with nil clientset")
	}
	if err := DeletePod(ctx, clientset, "", "test-pod", nil); err == nil {
		t.Error("expected error with empty namespace")
	}
	if err := DeletePod(ctx, clientset, "default", "", nil); err == nil {
		t.Error("expected error with empty podName")
	}
}

func TestRestartPod_DeletesManagedPodGracefully(t *testing.T) {
	ctx := context.Background()
	isController := true
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "db-0",
			Namespace: "prod",
			UID:       "uid-1",
			OwnerReferences: []metav1.OwnerReference{
				{APIVersion: "apps/v1", Kind: "StatefulSet", Name: "db", UID: "uid-sts", Controller: &isController},
			},
		},
	}
	clientset := fake.NewSimpleClientset(pod)

	if err := RestartPod(ctx, clientset, "prod", "db-0"); err != nil {
		t.Fatalf("expected RestartPod to succeed, got: %v", err)
	}

	var opts *metav1.DeleteOptions
	for _, action := range clientset.Actions() {
		if del, ok := action.(k8stesting.DeleteActionImpl); ok {
			opts = &del.DeleteOptions
		}
	}
	if opts == nil {
		t.Fatal("expected the managed pod to be deleted")
	}
	if opts.GracePeriodSeconds != nil {
		t.Errorf("restart must use the pod's own grace period, got override %d", *opts.GracePeriodSeconds)
	}
	if opts.Preconditions == nil || opts.Preconditions.UID == nil || *opts.Preconditions.UID != "uid-1" {
		t.Errorf("expected delete to be pinned to the inspected pod UID, got %+v", opts.Preconditions)
	}
}

func TestRestartPod_RefusesUnmanagedPod(t *testing.T) {
	ctx := context.Background()
	clientset := fake.NewSimpleClientset(&corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "debug", Namespace: "prod"}})

	if err := RestartPod(ctx, clientset, "prod", "debug"); !errors.Is(err, ErrPodNotManaged) {
		t.Fatalf("expected ErrPodNotManaged, got: %v", err)
	}
	if _, err := clientset.CoreV1().Pods("prod").Get(ctx, "debug", metav1.GetOptions{}); err != nil {
		t.Fatalf("unmanaged pod must survive a refused restart, got: %v", err)
	}
}

func TestGetJobLatestPod(t *testing.T) {
	ctx := context.Background()
	now := time.Now()

	pod1 := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:              "batch-job-xyz-1",
			Namespace:         "default",
			CreationTimestamp: metav1.NewTime(now.Add(-10 * time.Minute)),
			Labels: map[string]string{
				"job-name": "batch-job",
			},
		},
	}
	pod2 := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:              "batch-job-xyz-2",
			Namespace:         "default",
			CreationTimestamp: metav1.NewTime(now.Add(-1 * time.Minute)),
			Labels: map[string]string{
				"job-name": "batch-job",
			},
		},
	}

	clientset := fake.NewSimpleClientset(pod1, pod2)

	latest, err := GetJobLatestPod(ctx, clientset, "default", "batch-job")
	if err != nil {
		t.Fatalf("expected GetJobLatestPod to succeed, got: %v", err)
	}
	if latest.Name != "batch-job-xyz-2" {
		t.Errorf("expected latest pod to be batch-job-xyz-2, got: %s", latest.Name)
	}
}

func TestGetJobLatestPod_NotFound(t *testing.T) {
	ctx := context.Background()
	clientset := fake.NewSimpleClientset()

	_, err := GetJobLatestPod(ctx, clientset, "default", "nonexistent-job")
	if err == nil {
		t.Fatal("expected error when no pods match job, got nil")
	}
}

func TestGetCronJobLatestJob(t *testing.T) {
	job := func(name, owner string, minutesAgo int) *batchv1.Job {
		j := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{
			Name: name, Namespace: "default",
			CreationTimestamp: metav1.NewTime(time.Now().Add(-time.Duration(minutesAgo) * time.Minute)),
		}}
		if owner != "" {
			j.OwnerReferences = []metav1.OwnerReference{{Kind: "CronJob", Name: owner}}
		}
		return j
	}
	clientset := fake.NewSimpleClientset(
		job("backup-100", "backup", 30),
		job("backup-101", "backup", 20),
		job("backup-db-200", "backup-db", 2),
		job("backup-manual-300", "backup-manual", 1),
		job("report-1", "report", 30),
		job("report-manual-2", "", 10),
	)

	for cron, want := range map[string]string{
		"backup": "backup-101",      // not the newer runs of cronjobs with similar names
		"report": "report-manual-2", // triggered by hand after the last scheduled run
	} {
		if got, err := GetCronJobLatestJob(context.Background(), clientset, "default", cron); err != nil || got != want {
			t.Errorf("%s: got %q, %v; want %q", cron, got, err, want)
		}
	}
	if _, err := GetCronJobLatestJob(context.Background(), clientset, "default", "never-ran"); !errors.Is(err, ErrNoJobPods) {
		t.Errorf("expected ErrNoJobPods for a cronjob without runs, got %v", err)
	}
	if _, err := GetCronJobLatestJob(context.Background(), nil, "default", "backup"); err == nil {
		t.Error("expected an error without a clientset")
	}
}
