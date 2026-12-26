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
	"k8s.io/client-go/rest"
)

const mutationTimeout = 15 * time.Second

// clientsetForMutation returns the active clientset, refusing if the UI acted on another context. What reads a
// single resource uses it too, as the new cluster can have one with the same name.
func (b *KubeBridge) clientsetForMutation(contextName string) (kubernetes.Interface, error) {
	if b.clientManager == nil {
		return nil, NewAppError(ErrCodeConnectionRefused, "no active Kubernetes client manager", "", false)
	}
	cs, err := b.clientManager.GetClientsetForContext(contextName)
	if err != nil {
		return nil, clientError(err)
	}
	return cs, nil
}

// execClientFor returns what shells and file copies connect with, refusing if the UI acted on another
// context. It waits a while if a login is needed.
func (b *KubeBridge) execClientFor(contextName string) (kubernetes.Interface, *rest.Config, error) {
	if b.clientManager == nil {
		return nil, nil, NewAppError(ErrCodeConnectionRefused, "no active Kubernetes client manager", "", false)
	}
	cs, err := b.clientManager.GetStreamingClientsetForContext(contextName)
	if err != nil {
		return nil, nil, clientError(err)
	}
	ctx, cancel := context.WithTimeout(b.getContext(), 10*time.Second)
	defer cancel()
	config, err := b.clientManager.GetRestConfig(ctx, contextName)
	if err != nil {
		return nil, nil, clientError(err)
	}
	return cs, config, nil
}

// clientError is apiError for when there is no client to send a request with.
func clientError(err error) *AppError {
	appErr := apiError(err, "unable to connect to the cluster")
	if appErr.Code == ErrCodeInternalError {
		appErr.Code = ErrCodeConnectionRefused
	}
	return appErr
}

// mutateWorkload runs a cluster mutation against contextName and, whatever the outcome,
// drops cached workload lists so the UI's next read reflects the cluster.
func (b *KubeBridge) mutateWorkload(contextName, action, kind, namespace, name string, mutate func(ctx context.Context, cs kubernetes.Interface) error) error {
	slog.Info("Workload mutation called", "context", contextName, "action", action, "kind", kind, "namespace", namespace, "name", name)
	cs, err := b.clientsetForMutation(contextName)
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
func (b *KubeBridge) ScaleWorkload(contextName, namespace, kind, name string, replicas int32) error {
	return b.mutateWorkload(contextName, "scale", kind, namespace, name, func(ctx context.Context, cs kubernetes.Interface) error {
		return kube.ScaleWorkload(ctx, cs, namespace, kind, name, replicas)
	})
}

// RestartRollout triggers a rolling restart of a Deployment or StatefulSet.
func (b *KubeBridge) RestartRollout(contextName, namespace, kind, name string) error {
	return b.mutateWorkload(contextName, "restart", kind, namespace, name, func(ctx context.Context, cs kubernetes.Interface) error {
		return kube.RestartRollout(ctx, cs, namespace, kind, name)
	})
}

// DeleteWorkload deletes a Deployment, StatefulSet, Job, or CronJob and its dependents.
func (b *KubeBridge) DeleteWorkload(contextName, namespace, kind, name string) error {
	return b.mutateWorkload(contextName, "delete", kind, namespace, name, func(ctx context.Context, cs kubernetes.Interface) error {
		return kube.DeleteWorkload(ctx, cs, namespace, kind, name)
	})
}

// SetCronJobSuspend suspends or resumes a CronJob's schedule.
func (b *KubeBridge) SetCronJobSuspend(contextName, namespace, name string, suspend bool) error {
	action := "resume"
	if suspend {
		action = "suspend"
	}
	return b.mutateWorkload(contextName, action, "CronJob", namespace, name, func(ctx context.Context, cs kubernetes.Interface) error {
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
