package ipc

import (
	"context"
	"log/slog"
	"time"

	"github.com/teeaa/kermitt/pkg/kube"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
)

const mutationTimeout = 15 * time.Second

// mutateWorkload runs a cluster mutation against the active context and, whatever the outcome,
// drops cached workload lists so the UI's next read reflects the cluster.
func (b *KubeBridge) mutateWorkload(action, kind, namespace, name string, mutate func(ctx context.Context, cs kubernetes.Interface) error) error {
	slog.Info("Workload mutation called", "action", action, "kind", kind, "namespace", namespace, "name", name)
	cs, err := b.clientsetForInspect()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(b.getContext(), mutationTimeout)
	defer cancel()

	err = mutate(ctx, cs)
	b.workloadCache.InvalidateWorkloads()
	if err != nil {
		slog.Error("Workload mutation failed", "action", action, "kind", kind, "namespace", namespace, "name", name, "error", err)
		return resourceError(err, action, kind, namespace, name)
	}
	return nil
}

// ScaleWorkload sets the replica count of a Deployment or StatefulSet.
func (b *KubeBridge) ScaleWorkload(namespace, kind, name string, replicas int32) error {
	return b.mutateWorkload("scale", kind, namespace, name, func(ctx context.Context, cs kubernetes.Interface) error {
		return kube.ScaleWorkload(ctx, cs, namespace, kind, name, replicas)
	})
}

// RestartRollout triggers a rolling restart of a Deployment or StatefulSet.
func (b *KubeBridge) RestartRollout(namespace, kind, name string) error {
	return b.mutateWorkload("restart", kind, namespace, name, func(ctx context.Context, cs kubernetes.Interface) error {
		return kube.RestartRollout(ctx, cs, namespace, kind, name)
	})
}

// DeleteWorkload deletes a Deployment, StatefulSet, Job, or CronJob and its dependents.
func (b *KubeBridge) DeleteWorkload(namespace, kind, name string) error {
	return b.mutateWorkload("delete", kind, namespace, name, func(ctx context.Context, cs kubernetes.Interface) error {
		return kube.DeleteWorkload(ctx, cs, namespace, kind, name)
	})
}

// SetCronJobSuspend suspends or resumes a CronJob's schedule.
func (b *KubeBridge) SetCronJobSuspend(namespace, name string, suspend bool) error {
	action := "resume"
	if suspend {
		action = "suspend"
	}
	return b.mutateWorkload(action, "CronJob", namespace, name, func(ctx context.Context, cs kubernetes.Interface) error {
		return kube.SetCronJobSuspend(ctx, cs, namespace, name, suspend)
	})
}

// podSelector formats the pod selector of workloads that have one.
func podSelector(obj runtime.Object) string {
	var selector *metav1.LabelSelector
	switch o := obj.(type) {
	case *appsv1.Deployment:
		selector = o.Spec.Selector
	case *appsv1.StatefulSet:
		selector = o.Spec.Selector
	case *batchv1.Job:
		selector = o.Spec.Selector
	}
	if selector == nil {
		return ""
	}
	return metav1.FormatLabelSelector(selector)
}
