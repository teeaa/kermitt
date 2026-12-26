package kube

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// ErrPodNotManaged is returned when a restart is requested for a pod that no controller would recreate.
var ErrPodNotManaged = errors.New("pod is not managed by a controller, so deleting it would not restart it")

// DeletePod deletes a pod in the specified namespace with an optional grace period.
func DeletePod(ctx context.Context, clientset kubernetes.Interface, namespace, podName string, gracePeriodSeconds *int64) error {
	if clientset == nil {
		return fmt.Errorf("kubernetes clientset is nil")
	}
	if namespace == "" || podName == "" {
		return fmt.Errorf("namespace and podName must not be empty")
	}

	deleteOptions := metav1.DeleteOptions{GracePeriodSeconds: gracePeriodSeconds}
	grace := any("default")
	if gracePeriodSeconds != nil {
		grace = *gracePeriodSeconds
	}

	slog.Info("[LIFECYCLE] Deleting pod", "namespace", namespace, "podName", podName, "gracePeriodSeconds", grace)
	err := clientset.CoreV1().Pods(namespace).Delete(ctx, podName, deleteOptions)
	if err != nil {
		slog.Error("[LIFECYCLE] Failed to delete pod", "namespace", namespace, "pod", podName, "error", err)
		return fmt.Errorf("failed to delete pod %s/%s: %w", namespace, podName, err)
	}

	slog.Info("[LIFECYCLE] Pod deleted successfully", "namespace", namespace, "pod", podName)
	return nil
}

// RestartPod restarts a pod by deleting it so that its managing controller creates a replacement.
// The pod's own termination grace period applies, so containers can shut down cleanly.
// Pods without a controller are refused: nothing would recreate them, so "restarting" one would
// permanently delete it.
func RestartPod(ctx context.Context, clientset kubernetes.Interface, namespace, podName string) error {
	if clientset == nil {
		return fmt.Errorf("kubernetes clientset is nil")
	}
	if namespace == "" || podName == "" {
		return fmt.Errorf("namespace and podName must not be empty")
	}

	pod, err := clientset.CoreV1().Pods(namespace).Get(ctx, podName, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("failed to get pod %s/%s: %w", namespace, podName, err)
	}
	owner := metav1.GetControllerOf(pod)
	if owner == nil {
		return fmt.Errorf("%w: %s/%s", ErrPodNotManaged, namespace, podName)
	}

	// The UID precondition guarantees we delete the pod we just inspected, not a namesake
	// (StatefulSet replacements reuse the same name).
	deleteOptions := metav1.DeleteOptions{Preconditions: metav1.NewUIDPreconditions(string(pod.UID))}
	if err := clientset.CoreV1().Pods(namespace).Delete(ctx, podName, deleteOptions); err != nil {
		slog.Error("[LIFECYCLE] Failed to restart pod", "namespace", namespace, "pod", podName, "error", err)
		return fmt.Errorf("failed to restart pod %s/%s: %w", namespace, podName, err)
	}

	slog.Info("[LIFECYCLE] Triggered pod restart", "namespace", namespace, "pod", podName, "ownerKind", owner.Kind, "ownerName", owner.Name)
	return nil
}

// ErrNoJobPods is returned when a Job has no pods, or a CronJob has no runs.
var ErrNoJobPods = errors.New("no pods found")

// GetCronJobLatestJob returns the name of the newest Job that a CronJob started, on schedule or
// through TriggerCronJob. Triggered jobs have no owner reference, so those are matched by name.
func GetCronJobLatestJob(ctx context.Context, clientset kubernetes.Interface, namespace, cronJobName string) (string, error) {
	if clientset == nil {
		return "", fmt.Errorf("kubernetes clientset is nil")
	}
	if namespace == "" || cronJobName == "" {
		return "", fmt.Errorf("namespace and cronJobName must not be empty")
	}
	jobs, err := clientset.BatchV1().Jobs(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return "", fmt.Errorf("failed to list jobs for cronjob %s/%s: %w", namespace, cronJobName, err)
	}

	manualPrefix := GenerateJobName(cronJobName, "manual", time.Now().Unix())
	manualPrefix = manualPrefix[:strings.LastIndex(manualPrefix, "-")+1]

	var latest *batchv1.Job
	for i := range jobs.Items {
		job := &jobs.Items[i]
		owned := len(job.OwnerReferences) == 0 && strings.HasPrefix(job.Name, manualPrefix)
		for _, owner := range job.OwnerReferences {
			owned = owned || owner.Kind == "CronJob" && owner.Name == cronJobName
		}
		if owned && (latest == nil || job.CreationTimestamp.After(latest.CreationTimestamp.Time)) {
			latest = job
		}
	}
	if latest == nil {
		return "", fmt.Errorf("%w: cronjob %s/%s has no runs", ErrNoJobPods, namespace, cronJobName)
	}
	return latest.Name, nil
}

// GetJobLatestPod locates the most recently created pod associated with a batch/v1 Job.
func GetJobLatestPod(ctx context.Context, clientset kubernetes.Interface, namespace, jobName string) (*corev1.Pod, error) {
	if clientset == nil {
		return nil, fmt.Errorf("kubernetes clientset is nil")
	}
	if namespace == "" || jobName == "" {
		return nil, fmt.Errorf("namespace and jobName must not be empty")
	}

	labelSelector := fmt.Sprintf("job-name=%s", jobName)
	podList, err := clientset.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{
		LabelSelector: labelSelector,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list pods for job %s/%s: %w", namespace, jobName, err)
	}

	if len(podList.Items) == 0 {
		return nil, fmt.Errorf("%w matching job %s/%s", ErrNoJobPods, namespace, jobName)
	}

	// Pick the latest pod created
	latest := &podList.Items[0]
	for i := range podList.Items {
		if podList.Items[i].CreationTimestamp.After(latest.CreationTimestamp.Time) {
			latest = &podList.Items[i]
		}
	}

	slog.Debug("[LIFECYCLE] Found latest pod for job", "jobName", jobName, "podName", latest.Name, "namespace", namespace)
	return latest, nil
}
