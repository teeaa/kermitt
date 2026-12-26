package ipc

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/teeaa/kermitt/pkg/kube"
	batchv1 "k8s.io/api/batch/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// GetDeployments returns all deployments in the specified namespace.
func (b *KubeBridge) GetDeployments(namespace string) ([]DeploymentSummary, error) {
	ns := namespace
	if ns == "all" || ns == "*" {
		ns = metav1.NamespaceAll
	}

	slog.Info("GetDeployments called", "namespace", ns)

	if b.workloadCache != nil {
		if cached, ok := b.workloadCache.GetDeployments(ns); ok {
			slog.Info("GetDeployments returned", "namespace", ns, "count", len(cached), "cached", true)
			return cached, nil
		}
	}

	cacheGen := b.workloadCache.Generation()
	ctx := b.getContext()
	clientset, err := b.clientsetForInspect()
	if err != nil {
		slog.Error("GetDeployments failed: unable to acquire clientset", "namespace", ns, "error", err)
		return make([]DeploymentSummary, 0), err
	}

	timeoutCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	list, err := clientset.AppsV1().Deployments(ns).List(timeoutCtx, metav1.ListOptions{})
	if err != nil {
		slog.Error("GetDeployments failed: error listing deployments", "namespace", ns, "error", err)
		return make([]DeploymentSummary, 0), apiError(err, fmt.Sprintf("Failed to list deployments in namespace %q", namespace))
	}

	res := make([]DeploymentSummary, 0, len(list.Items))
	for i := range list.Items {
		res = append(res, MapDeploymentToSummary(&list.Items[i]))
	}
	b.workloadCache.IfCurrent(cacheGen, func() { b.workloadCache.SetDeployments(ns, res) })
	slog.Info("GetDeployments returned", "namespace", ns, "count", len(res))
	return res, nil
}

// GetStatefulSets returns all statefulsets in the specified namespace.
func (b *KubeBridge) GetStatefulSets(namespace string) ([]StatefulSetSummary, error) {
	ns := namespace
	if ns == "all" || ns == "*" {
		ns = metav1.NamespaceAll
	}

	slog.Info("GetStatefulSets called", "namespace", ns)

	if b.workloadCache != nil {
		if cached, ok := b.workloadCache.GetStatefulSets(ns); ok {
			slog.Info("GetStatefulSets returned", "namespace", ns, "count", len(cached), "cached", true)
			return cached, nil
		}
	}

	cacheGen := b.workloadCache.Generation()
	ctx := b.getContext()
	clientset, err := b.clientsetForInspect()
	if err != nil {
		slog.Error("GetStatefulSets failed: unable to acquire clientset", "namespace", ns, "error", err)
		return make([]StatefulSetSummary, 0), err
	}

	timeoutCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	list, err := clientset.AppsV1().StatefulSets(ns).List(timeoutCtx, metav1.ListOptions{})
	if err != nil {
		slog.Error("GetStatefulSets failed: error listing statefulsets", "namespace", ns, "error", err)
		return make([]StatefulSetSummary, 0), apiError(err, fmt.Sprintf("Failed to list statefulsets in namespace %q", namespace))
	}

	res := make([]StatefulSetSummary, 0, len(list.Items))
	for i := range list.Items {
		res = append(res, MapStatefulSetToSummary(&list.Items[i]))
	}
	b.workloadCache.IfCurrent(cacheGen, func() { b.workloadCache.SetStatefulSets(ns, res) })
	slog.Info("GetStatefulSets returned", "namespace", ns, "count", len(res))
	return res, nil
}

// GetJobs returns all jobs in the specified namespace.
func (b *KubeBridge) GetJobs(namespace string) ([]JobSummary, error) {
	ns := namespace
	if ns == "all" || ns == "*" {
		ns = metav1.NamespaceAll
	}

	slog.Info("GetJobs called", "namespace", ns)

	if b.workloadCache != nil {
		if cached, ok := b.workloadCache.GetJobs(ns); ok {
			slog.Info("GetJobs returned", "namespace", ns, "count", len(cached), "cached", true)
			return cached, nil
		}
	}

	cacheGen := b.workloadCache.Generation()
	ctx := b.getContext()
	clientset, err := b.clientsetForInspect()
	if err != nil {
		slog.Error("GetJobs failed: unable to acquire clientset", "namespace", ns, "error", err)
		return make([]JobSummary, 0), err
	}

	timeoutCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	list, err := clientset.BatchV1().Jobs(ns).List(timeoutCtx, metav1.ListOptions{})
	if err != nil {
		slog.Error("GetJobs failed: error listing jobs", "namespace", ns, "error", err)
		return make([]JobSummary, 0), apiError(err, fmt.Sprintf("Failed to list jobs in namespace %q", namespace))
	}

	res := make([]JobSummary, 0, len(list.Items))
	for i := range list.Items {
		res = append(res, MapJobToSummary(&list.Items[i]))
	}
	b.workloadCache.IfCurrent(cacheGen, func() { b.workloadCache.SetJobs(ns, res) })
	slog.Info("GetJobs returned", "namespace", ns, "count", len(res))
	return res, nil
}

// GetCronJobs returns all cronjobs in the specified namespace.
func (b *KubeBridge) GetCronJobs(namespace string) ([]CronJobSummary, error) {
	ns := namespace
	if ns == "all" || ns == "*" {
		ns = metav1.NamespaceAll
	}

	slog.Info("GetCronJobs called", "namespace", ns)

	if b.workloadCache != nil {
		if cached, ok := b.workloadCache.GetCronJobs(ns); ok {
			slog.Info("GetCronJobs returned", "namespace", ns, "count", len(cached), "cached", true)
			return cached, nil
		}
	}

	cacheGen := b.workloadCache.Generation()
	ctx := b.getContext()
	clientset, err := b.clientsetForInspect()
	if err != nil {
		slog.Error("GetCronJobs failed: unable to acquire clientset", "namespace", ns, "error", err)
		return make([]CronJobSummary, 0), err
	}

	timeoutCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	list, err := clientset.BatchV1().CronJobs(ns).List(timeoutCtx, metav1.ListOptions{})
	if err != nil {
		slog.Error("GetCronJobs failed: error listing cronjobs", "namespace", ns, "error", err)
		return make([]CronJobSummary, 0), apiError(err, fmt.Sprintf("Failed to list cronjobs in namespace %q", namespace))
	}

	res := make([]CronJobSummary, 0, len(list.Items))
	for i := range list.Items {
		res = append(res, MapCronJobToSummary(&list.Items[i]))
	}
	b.workloadCache.IfCurrent(cacheGen, func() { b.workloadCache.SetCronJobs(ns, res) })
	slog.Info("GetCronJobs returned", "namespace", ns, "count", len(res))
	return res, nil
}

// TriggerCronJob creates and triggers an immediate execution of a new Job from a CronJob.
func (b *KubeBridge) TriggerCronJob(contextName, namespace, cronJobName string) (*JobSummary, error) {
	return b.createJob(contextName, "trigger", "CronJob", namespace, cronJobName, kube.TriggerCronJob)
}

// RerunJob clones and triggers re-execution of an existing Job.
func (b *KubeBridge) RerunJob(contextName, namespace, jobName string) (*JobSummary, error) {
	return b.createJob(contextName, "rerun", "Job", namespace, jobName, kube.RerunJob)
}

// createJob runs a mutation that starts a new Job from an existing resource and returns that Job.
func (b *KubeBridge) createJob(
	contextName, action, kind, namespace, name string,
	create func(ctx context.Context, cs kubernetes.Interface, namespace, name string) (*batchv1.Job, error),
) (*JobSummary, error) {
	var created *batchv1.Job
	err := b.mutateWorkload(contextName, action, kind, namespace, name, func(ctx context.Context, cs kubernetes.Interface) (err error) {
		created, err = create(ctx, cs, namespace, name)
		return err
	})
	if err != nil {
		return nil, err
	}
	summary := MapJobToSummary(created)
	return &summary, nil
}
