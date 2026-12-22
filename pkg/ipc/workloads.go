package ipc

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/teeaa/kermitt/pkg/kube"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// GetDeployments returns all deployments in the specified namespace.
// GetDeployments queries clientset.AppsV1().Deployments(ns).List().
func (b *KubeBridge) GetDeployments(namespace string) ([]DeploymentSummary, error) {
	ns := namespace
	if ns == "all" || ns == "*" {
		ns = metav1.NamespaceAll
	}

	slog.Info("GetDeployments called", "namespace", ns)

	if b.workloadCache != nil {
		if cached, ok := b.workloadCache.GetDeployments(ns); ok && len(cached) > 0 {
			names := make([]string, 0, len(cached))
			for _, d := range cached {
				names = append(names, d.Name)
			}
			slog.Info("GetDeployments returned", "namespace", ns, "count", len(cached), "deployments", names, "cached", true)
			return cached, nil
		}
	}

	cacheGen := b.workloadCache.Generation()
	ctx := b.getContext()
	if b.clientManager == nil {
		slog.Warn("GetDeployments: client manager is nil")
		slog.Info("GetDeployments returned", "namespace", ns, "count", 0, "deployments", []string{})
		return make([]DeploymentSummary, 0), nil
	}
	clientset, err := b.clientManager.GetClientset()
	if err != nil {
		slog.Error("GetDeployments failed: unable to acquire clientset", "namespace", ns, "error", err)
		return make([]DeploymentSummary, 0), nil
	}

	timeoutCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	list, err := clientset.AppsV1().Deployments(ns).List(timeoutCtx, metav1.ListOptions{})
	if err != nil {
		slog.Error("GetDeployments failed: error listing deployments", "namespace", ns, "error", err)
		if apierrors.IsForbidden(err) {
			return make([]DeploymentSummary, 0), NewAppError(ErrCodeForbidden, fmt.Sprintf("Access forbidden listing deployments in namespace %q", namespace), err.Error(), false)
		}
		return make([]DeploymentSummary, 0), NewAppError(ErrCodeInternalError, fmt.Sprintf("Failed to list deployments in namespace %q", namespace), err.Error(), true)
	}

	res := make([]DeploymentSummary, 0, len(list.Items))
	for _, d := range list.Items {
		res = append(res, MapDeploymentToSummary(d))
	}
	b.workloadCache.IfCurrent(cacheGen, func() { b.workloadCache.SetDeployments(ns, res) })

	names := make([]string, 0, len(res))
	for _, d := range res {
		names = append(names, d.Name)
	}
	slog.Info("GetDeployments returned", "namespace", ns, "count", len(res), "deployments", names)
	return res, nil
}

// GetStatefulSets returns all statefulsets in the specified namespace.
// GetStatefulSets queries clientset.AppsV1().StatefulSets(ns).List().
func (b *KubeBridge) GetStatefulSets(namespace string) ([]StatefulSetSummary, error) {
	ns := namespace
	if ns == "all" || ns == "*" {
		ns = metav1.NamespaceAll
	}

	slog.Info("GetStatefulSets called", "namespace", ns)

	if b.workloadCache != nil {
		if cached, ok := b.workloadCache.GetStatefulSets(ns); ok && len(cached) > 0 {
			names := make([]string, 0, len(cached))
			for _, s := range cached {
				names = append(names, s.Name)
			}
			slog.Info("GetStatefulSets returned", "namespace", ns, "count", len(cached), "statefulsets", names, "cached", true)
			return cached, nil
		}
	}

	cacheGen := b.workloadCache.Generation()
	ctx := b.getContext()
	if b.clientManager == nil {
		slog.Warn("GetStatefulSets: client manager is nil")
		slog.Info("GetStatefulSets returned", "namespace", ns, "count", 0, "statefulsets", []string{})
		return make([]StatefulSetSummary, 0), nil
	}
	clientset, err := b.clientManager.GetClientset()
	if err != nil {
		slog.Error("GetStatefulSets failed: unable to acquire clientset", "namespace", ns, "error", err)
		return make([]StatefulSetSummary, 0), nil
	}

	timeoutCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	list, err := clientset.AppsV1().StatefulSets(ns).List(timeoutCtx, metav1.ListOptions{})
	if err != nil {
		slog.Error("GetStatefulSets failed: error listing statefulsets", "namespace", ns, "error", err)
		if apierrors.IsForbidden(err) {
			return make([]StatefulSetSummary, 0), NewAppError(ErrCodeForbidden, fmt.Sprintf("Access forbidden listing statefulsets in namespace %q", namespace), err.Error(), false)
		}
		return make([]StatefulSetSummary, 0), NewAppError(ErrCodeInternalError, fmt.Sprintf("Failed to list statefulsets in namespace %q", namespace), err.Error(), true)
	}

	res := make([]StatefulSetSummary, 0, len(list.Items))
	for _, s := range list.Items {
		res = append(res, MapStatefulSetToSummary(s))
	}
	b.workloadCache.IfCurrent(cacheGen, func() { b.workloadCache.SetStatefulSets(ns, res) })

	names := make([]string, 0, len(res))
	for _, s := range res {
		names = append(names, s.Name)
	}
	slog.Info("GetStatefulSets returned", "namespace", ns, "count", len(res), "statefulsets", names)
	return res, nil
}

// GetJobs returns all jobs in the specified namespace.
// GetJobs queries clientset.BatchV1().Jobs(ns).List().
func (b *KubeBridge) GetJobs(namespace string) ([]JobSummary, error) {
	ns := namespace
	if ns == "all" || ns == "*" {
		ns = metav1.NamespaceAll
	}

	slog.Info("GetJobs called", "namespace", ns)

	if b.workloadCache != nil {
		if cached, ok := b.workloadCache.GetJobs(ns); ok && len(cached) > 0 {
			names := make([]string, 0, len(cached))
			for _, j := range cached {
				names = append(names, j.Name)
			}
			slog.Info("GetJobs returned", "namespace", ns, "count", len(cached), "jobs", names, "cached", true)
			return cached, nil
		}
	}

	cacheGen := b.workloadCache.Generation()
	ctx := b.getContext()
	if b.clientManager == nil {
		slog.Warn("GetJobs: client manager is nil")
		slog.Info("GetJobs returned", "namespace", ns, "count", 0, "jobs", []string{})
		return make([]JobSummary, 0), nil
	}
	clientset, err := b.clientManager.GetClientset()
	if err != nil {
		slog.Error("GetJobs failed: unable to acquire clientset", "namespace", ns, "error", err)
		return make([]JobSummary, 0), nil
	}

	timeoutCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	list, err := clientset.BatchV1().Jobs(ns).List(timeoutCtx, metav1.ListOptions{})
	if err != nil {
		slog.Error("GetJobs failed: error listing jobs", "namespace", ns, "error", err)
		if apierrors.IsForbidden(err) {
			return make([]JobSummary, 0), NewAppError(ErrCodeForbidden, fmt.Sprintf("Access forbidden listing jobs in namespace %q", namespace), err.Error(), false)
		}
		return make([]JobSummary, 0), NewAppError(ErrCodeInternalError, fmt.Sprintf("Failed to list jobs in namespace %q", namespace), err.Error(), true)
	}

	res := make([]JobSummary, 0, len(list.Items))
	for _, j := range list.Items {
		res = append(res, MapJobToSummary(j))
	}
	b.workloadCache.IfCurrent(cacheGen, func() { b.workloadCache.SetJobs(ns, res) })

	names := make([]string, 0, len(res))
	for _, j := range res {
		names = append(names, j.Name)
	}
	slog.Info("GetJobs returned", "namespace", ns, "count", len(res), "jobs", names)
	return res, nil
}

// GetCronJobs returns all cronjobs in the specified namespace.
// GetCronJobs queries clientset.BatchV1().CronJobs(ns).List().
func (b *KubeBridge) GetCronJobs(namespace string) ([]CronJobSummary, error) {
	ns := namespace
	if ns == "all" || ns == "*" {
		ns = metav1.NamespaceAll
	}

	slog.Info("GetCronJobs called", "namespace", ns)

	if b.workloadCache != nil {
		if cached, ok := b.workloadCache.GetCronJobs(ns); ok && len(cached) > 0 {
			names := make([]string, 0, len(cached))
			for _, cj := range cached {
				names = append(names, cj.Name)
			}
			slog.Info("GetCronJobs returned", "namespace", ns, "count", len(cached), "cronjobs", names, "cached", true)
			return cached, nil
		}
	}

	cacheGen := b.workloadCache.Generation()
	ctx := b.getContext()
	if b.clientManager == nil {
		slog.Warn("GetCronJobs: client manager is nil")
		slog.Info("GetCronJobs returned", "namespace", ns, "count", 0, "cronjobs", []string{})
		return make([]CronJobSummary, 0), nil
	}
	clientset, err := b.clientManager.GetClientset()
	if err != nil {
		slog.Error("GetCronJobs failed: unable to acquire clientset", "namespace", ns, "error", err)
		return make([]CronJobSummary, 0), nil
	}

	timeoutCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	list, err := clientset.BatchV1().CronJobs(ns).List(timeoutCtx, metav1.ListOptions{})
	if err != nil {
		slog.Error("GetCronJobs failed: error listing cronjobs", "namespace", ns, "error", err)
		if apierrors.IsForbidden(err) {
			return make([]CronJobSummary, 0), NewAppError(ErrCodeForbidden, fmt.Sprintf("Access forbidden listing cronjobs in namespace %q", namespace), err.Error(), false)
		}
		return make([]CronJobSummary, 0), NewAppError(ErrCodeInternalError, fmt.Sprintf("Failed to list cronjobs in namespace %q", namespace), err.Error(), true)
	}

	res := make([]CronJobSummary, 0, len(list.Items))
	for _, cj := range list.Items {
		res = append(res, MapCronJobToSummary(cj))
	}
	b.workloadCache.IfCurrent(cacheGen, func() { b.workloadCache.SetCronJobs(ns, res) })

	names := make([]string, 0, len(res))
	for _, cj := range res {
		names = append(names, cj.Name)
	}
	slog.Info("GetCronJobs returned", "namespace", ns, "count", len(res), "cronjobs", names)
	return res, nil
}

// TriggerCronJob creates and triggers an immediate execution of a new Job from a CronJob.
func (b *KubeBridge) TriggerCronJob(contextName, namespace, cronJobName string) (*JobSummary, error) {
	slog.Info("TriggerCronJob called", "context", contextName, "cronjob", cronJobName, "namespace", namespace)
	ctx := b.getContext()
	clientset, err := b.clientsetForMutation(contextName)
	if err != nil {
		slog.Error("TriggerCronJob failed: unable to acquire clientset", "cronjob", cronJobName, "namespace", namespace, "error", err)
		return nil, err
	}

	timeoutCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	createdJob, err := kube.TriggerCronJob(timeoutCtx, clientset, namespace, cronJobName)
	if err != nil {
		slog.Error("TriggerCronJob failed", "cronjob", cronJobName, "namespace", namespace, "error", err)
		if apierrors.IsForbidden(err) {
			return nil, NewAppError(ErrCodeForbidden, fmt.Sprintf("Access forbidden triggering cronjob %q in namespace %q", cronJobName, namespace), err.Error(), false)
		}
		return nil, NewAppError(ErrCodeInternalError, fmt.Sprintf("failed to trigger cronjob %s/%s", namespace, cronJobName), err.Error(), false)
	}

	summary := MapJobToSummary(*createdJob)
	slog.Info("TriggerCronJob returned", "cronjob", cronJobName, "namespace", namespace, "triggeredJob", summary.Name)
	return &summary, nil
}

// RerunJob clones and triggers re-execution of an existing Job.
func (b *KubeBridge) RerunJob(contextName, namespace, jobName string) (*JobSummary, error) {
	slog.Info("RerunJob called", "context", contextName, "job", jobName, "namespace", namespace)
	ctx := b.getContext()
	clientset, err := b.clientsetForMutation(contextName)
	if err != nil {
		slog.Error("RerunJob failed: unable to acquire clientset", "job", jobName, "namespace", namespace, "error", err)
		return nil, err
	}

	timeoutCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	createdJob, err := kube.RerunJob(timeoutCtx, clientset, namespace, jobName)
	if err != nil {
		slog.Error("RerunJob failed", "job", jobName, "namespace", namespace, "error", err)
		if apierrors.IsForbidden(err) {
			return nil, NewAppError(ErrCodeForbidden, fmt.Sprintf("Access forbidden rerunning job %q in namespace %q", jobName, namespace), err.Error(), false)
		}
		return nil, NewAppError(ErrCodeInternalError, fmt.Sprintf("failed to rerun job %s/%s", namespace, jobName), err.Error(), false)
	}

	summary := MapJobToSummary(*createdJob)
	slog.Info("RerunJob returned", "job", jobName, "namespace", namespace, "newJob", summary.Name)
	return &summary, nil
}
