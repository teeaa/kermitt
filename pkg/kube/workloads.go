package kube

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/util/retry"
)

// restartedAtAnnotation is the pod template annotation that `kubectl rollout restart` bumps.
const restartedAtAnnotation = "kubectl.kubernetes.io/restartedAt"

// Canonical workload kinds accepted by the workload mutation helpers.
const (
	kindDeployment  = "Deployment"
	kindStatefulSet = "StatefulSet"
	kindJob         = "Job"
	kindCronJob     = "CronJob"
)

func normalizeWorkloadKind(kind string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "deployment", "deployments", "deploy":
		return kindDeployment, nil
	case "statefulset", "statefulsets", "sts":
		return kindStatefulSet, nil
	case "job", "jobs":
		return kindJob, nil
	case "cronjob", "cronjobs", "cj":
		return kindCronJob, nil
	default:
		return "", fmt.Errorf("unsupported workload kind: %q", kind)
	}
}

func validateWorkloadTarget(clientset kubernetes.Interface, namespace, kind, name string) (string, error) {
	if clientset == nil {
		return "", fmt.Errorf("kubernetes clientset is nil")
	}
	if namespace == "" || name == "" {
		return "", fmt.Errorf("namespace and name must not be empty")
	}
	return normalizeWorkloadKind(kind)
}

// ScaleWorkload sets the replica count of a Deployment or StatefulSet through its scale
// subresource, retrying when another writer (such as an autoscaler) updates it concurrently.
func ScaleWorkload(ctx context.Context, clientset kubernetes.Interface, namespace, kind, name string, replicas int32) error {
	normalized, err := validateWorkloadTarget(clientset, namespace, kind, name)
	if err != nil {
		return err
	}
	if replicas < 0 {
		return fmt.Errorf("replicas must not be negative, got %d", replicas)
	}

	err = retry.RetryOnConflict(retry.DefaultRetry, func() error {
		switch normalized {
		case kindDeployment:
			scale, err := clientset.AppsV1().Deployments(namespace).GetScale(ctx, name, metav1.GetOptions{})
			if err != nil {
				return err
			}
			scale.Spec.Replicas = replicas
			_, err = clientset.AppsV1().Deployments(namespace).UpdateScale(ctx, name, scale, metav1.UpdateOptions{})
			return err
		case kindStatefulSet:
			scale, err := clientset.AppsV1().StatefulSets(namespace).GetScale(ctx, name, metav1.GetOptions{})
			if err != nil {
				return err
			}
			scale.Spec.Replicas = replicas
			_, err = clientset.AppsV1().StatefulSets(namespace).UpdateScale(ctx, name, scale, metav1.UpdateOptions{})
			return err
		default:
			return fmt.Errorf("%s cannot be scaled", normalized)
		}
	})
	if err != nil {
		return fmt.Errorf("failed to scale %s %s/%s: %w", normalized, namespace, name, err)
	}

	slog.Info("[WORKLOADS] Scaled workload", "kind", normalized, "namespace", namespace, "name", name, "replicas", replicas)
	return nil
}

// RestartRollout triggers a rolling restart of a Deployment or StatefulSet by stamping its pod
// template, exactly as `kubectl rollout restart` does.
func RestartRollout(ctx context.Context, clientset kubernetes.Interface, namespace, kind, name string) error {
	normalized, err := validateWorkloadTarget(clientset, namespace, kind, name)
	if err != nil {
		return err
	}

	patch, err := json.Marshal(map[string]any{
		"spec": map[string]any{
			"template": map[string]any{
				"metadata": map[string]any{
					"annotations": map[string]string{
						restartedAtAnnotation: time.Now().Format(time.RFC3339),
					},
				},
			},
		},
	})
	if err != nil {
		return fmt.Errorf("failed to build restart patch: %w", err)
	}

	switch normalized {
	case kindDeployment:
		// A paused Deployment accepts the patch but never rolls out, so report it instead.
		dep, getErr := clientset.AppsV1().Deployments(namespace).Get(ctx, name, metav1.GetOptions{})
		if getErr != nil {
			return fmt.Errorf("failed to get Deployment %s/%s: %w", namespace, name, getErr)
		}
		if dep.Spec.Paused {
			return fmt.Errorf("cannot restart Deployment %s/%s while it is paused", namespace, name)
		}
		_, err = clientset.AppsV1().Deployments(namespace).Patch(ctx, name, types.StrategicMergePatchType, patch, metav1.PatchOptions{})
	case kindStatefulSet:
		_, err = clientset.AppsV1().StatefulSets(namespace).Patch(ctx, name, types.StrategicMergePatchType, patch, metav1.PatchOptions{})
	default:
		return fmt.Errorf("%s does not support rollout restarts", normalized)
	}
	if err != nil {
		return fmt.Errorf("failed to restart %s %s/%s: %w", normalized, namespace, name, err)
	}

	slog.Info("[WORKLOADS] Triggered rollout restart", "kind", normalized, "namespace", namespace, "name", name)
	return nil
}

// DeleteWorkload deletes a Deployment, StatefulSet, Job, or CronJob and lets the cluster garbage
// collect its dependents. Background propagation is explicit because the API server orphans the
// pods of a deleted batch/v1 Job by default.
func DeleteWorkload(ctx context.Context, clientset kubernetes.Interface, namespace, kind, name string) error {
	normalized, err := validateWorkloadTarget(clientset, namespace, kind, name)
	if err != nil {
		return err
	}

	propagation := metav1.DeletePropagationBackground
	opts := metav1.DeleteOptions{PropagationPolicy: &propagation}

	switch normalized {
	case kindDeployment:
		err = clientset.AppsV1().Deployments(namespace).Delete(ctx, name, opts)
	case kindStatefulSet:
		err = clientset.AppsV1().StatefulSets(namespace).Delete(ctx, name, opts)
	case kindJob:
		err = clientset.BatchV1().Jobs(namespace).Delete(ctx, name, opts)
	case kindCronJob:
		err = clientset.BatchV1().CronJobs(namespace).Delete(ctx, name, opts)
	}
	if err != nil {
		return fmt.Errorf("failed to delete %s %s/%s: %w", normalized, namespace, name, err)
	}

	slog.Info("[WORKLOADS] Deleted workload", "kind", normalized, "namespace", namespace, "name", name)
	return nil
}

// SetCronJobSuspend suspends or resumes a CronJob's schedule. Jobs already running are unaffected.
func SetCronJobSuspend(ctx context.Context, clientset kubernetes.Interface, namespace, name string, suspend bool) error {
	if _, err := validateWorkloadTarget(clientset, namespace, kindCronJob, name); err != nil {
		return err
	}

	patch := fmt.Appendf(nil, `{"spec":{"suspend":%t}}`, suspend)
	if _, err := clientset.BatchV1().CronJobs(namespace).Patch(ctx, name, types.MergePatchType, patch, metav1.PatchOptions{}); err != nil {
		return fmt.Errorf("failed to set suspend=%t on CronJob %s/%s: %w", suspend, namespace, name, err)
	}

	slog.Info("[WORKLOADS] Updated CronJob schedule", "namespace", namespace, "name", name, "suspend", suspend)
	return nil
}
