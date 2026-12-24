package ipc

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"
	"unicode/utf8"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
)

// ============================================================================
// Nodes API
// ============================================================================

// GetNodes returns all cluster nodes.
// GetNodes queries CoreV1().Nodes().List().
func (b *KubeBridge) GetNodes() ([]NodeSummary, error) {
	slog.Info("GetNodes called")

	if b.workloadCache != nil {
		if cached, ok := b.workloadCache.GetNodes(); ok && len(cached) > 0 {
			slog.Info("GetNodes returned", "count", len(cached), "cached", true)
			return cached, nil
		}
	}

	cacheGen := b.workloadCache.Generation()
	ctx := b.getContext()
	clientset, err := b.clientsetForInspect()
	if err != nil {
		slog.Error("GetNodes failed: unable to acquire clientset", "error", err)
		return make([]NodeSummary, 0), err
	}

	timeoutCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	list, err := clientset.CoreV1().Nodes().List(timeoutCtx, metav1.ListOptions{})
	if err != nil {
		slog.Error("GetNodes failed: error listing nodes", "error", err)
		if apierrors.IsForbidden(err) {
			return make([]NodeSummary, 0), NewAppError(ErrCodeForbidden, "Access forbidden listing nodes", err.Error(), false)
		}
		return make([]NodeSummary, 0), NewAppError(ErrCodeInternalError, "Failed to list nodes", err.Error(), true)
	}

	res := make([]NodeSummary, 0, len(list.Items))
	for _, n := range list.Items {
		res = append(res, MapNodeToSummary(n))
	}
	b.workloadCache.IfCurrent(cacheGen, func() { b.workloadCache.SetNodes(res) })
	slog.Info("GetNodes returned", "count", len(res))
	return res, nil
}

// ============================================================================
// Services & Ingresses API
// ============================================================================

// GetServices returns all services in the specified namespace (or all namespaces if "all" or "").
// GetServices queries CoreV1().Services().List().
func (b *KubeBridge) GetServices(namespace string) ([]ServiceSummary, error) {
	ns := namespace
	if ns == "all" || ns == "*" {
		ns = metav1.NamespaceAll
	}

	slog.Info("GetServices called", "namespace", ns)

	if b.workloadCache != nil {
		if cached, ok := b.workloadCache.GetServices(ns); ok && len(cached) > 0 {
			slog.Info("GetServices returned", "namespace", ns, "count", len(cached), "cached", true)
			return cached, nil
		}
	}

	cacheGen := b.workloadCache.Generation()
	ctx := b.getContext()
	clientset, err := b.clientsetForInspect()
	if err != nil {
		slog.Error("GetServices failed: unable to acquire clientset", "namespace", ns, "error", err)
		return make([]ServiceSummary, 0), err
	}

	timeoutCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	list, err := clientset.CoreV1().Services(ns).List(timeoutCtx, metav1.ListOptions{})
	if err != nil {
		slog.Error("GetServices failed: error listing services", "namespace", ns, "error", err)
		if apierrors.IsForbidden(err) {
			return make([]ServiceSummary, 0), NewAppError(ErrCodeForbidden, fmt.Sprintf("Access forbidden listing services in namespace %q", namespace), err.Error(), false)
		}
		return make([]ServiceSummary, 0), NewAppError(ErrCodeInternalError, fmt.Sprintf("Failed to list services in namespace %q", namespace), err.Error(), true)
	}

	res := make([]ServiceSummary, 0, len(list.Items))
	for _, s := range list.Items {
		res = append(res, MapServiceToSummary(s))
	}
	b.workloadCache.IfCurrent(cacheGen, func() { b.workloadCache.SetServices(ns, res) })
	slog.Info("GetServices returned", "namespace", ns, "count", len(res))
	return res, nil
}

// GetIngresses returns all ingresses in the specified namespace (or all namespaces if "all" or "").
// GetIngresses queries NetworkingV1().Ingresses().List().
func (b *KubeBridge) GetIngresses(namespace string) ([]IngressSummary, error) {
	ns := namespace
	if ns == "all" || ns == "*" {
		ns = metav1.NamespaceAll
	}

	slog.Info("GetIngresses called", "namespace", ns)

	if b.workloadCache != nil {
		if cached, ok := b.workloadCache.GetIngresses(ns); ok && len(cached) > 0 {
			slog.Info("GetIngresses returned", "namespace", ns, "count", len(cached), "cached", true)
			return cached, nil
		}
	}

	cacheGen := b.workloadCache.Generation()
	ctx := b.getContext()
	clientset, err := b.clientsetForInspect()
	if err != nil {
		slog.Error("GetIngresses failed: unable to acquire clientset", "namespace", ns, "error", err)
		return make([]IngressSummary, 0), err
	}

	timeoutCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	list, err := clientset.NetworkingV1().Ingresses(ns).List(timeoutCtx, metav1.ListOptions{})
	if err != nil {
		slog.Error("GetIngresses failed: error listing ingresses", "namespace", ns, "error", err)
		if apierrors.IsForbidden(err) {
			return make([]IngressSummary, 0), NewAppError(ErrCodeForbidden, fmt.Sprintf("Access forbidden listing ingresses in namespace %q", namespace), err.Error(), false)
		}
		return make([]IngressSummary, 0), NewAppError(ErrCodeInternalError, fmt.Sprintf("Failed to list ingresses in namespace %q", namespace), err.Error(), true)
	}

	res := make([]IngressSummary, 0, len(list.Items))
	for _, ing := range list.Items {
		res = append(res, MapIngressToSummary(ing))
	}
	b.workloadCache.IfCurrent(cacheGen, func() { b.workloadCache.SetIngresses(ns, res) })
	slog.Info("GetIngresses returned", "namespace", ns, "count", len(res))
	return res, nil
}

// ============================================================================
// ConfigMaps & Secrets API
// ============================================================================

// listWithoutValues lists the "configmaps" or "secrets" of a namespace in the Table format, which kubectl get
// uses too. A normal list has all their values, and those can be many megabytes. ConfigMaps have no Type.
func listWithoutValues(ctx context.Context, cs kubernetes.Interface, resource, ns string) ([]SecretSummary, error) {
	res := cs.CoreV1().RESTClient().Get().
		Resource(resource).
		Namespace(ns).
		SetHeader("Accept", "application/json;as=Table;v=v1;g=meta.k8s.io").
		Do(ctx)
	if err := res.Error(); err != nil {
		return nil, err
	}
	body, err := res.Raw()
	if err != nil {
		return nil, err
	}
	var table struct {
		ColumnDefinitions []struct{ Name string }
		Rows              []struct {
			Cells  []any
			Object struct {
				Metadata struct {
					Name, Namespace   string
					CreationTimestamp metav1.Time
				}
			}
		}
	}
	if err := json.Unmarshal(body, &table); err != nil {
		return nil, err
	}
	keysCol, typeCol := -1, -1
	for i, col := range table.ColumnDefinitions {
		switch col.Name {
		case "Data":
			keysCol = i
		case "Type":
			typeCol = i
		}
	}
	if keysCol < 0 {
		return nil, fmt.Errorf("the server did not send %s as a table", resource)
	}

	out := make([]SecretSummary, 0, len(table.Rows))
	for _, row := range table.Rows {
		item := SecretSummary{
			Name:      row.Object.Metadata.Name,
			Namespace: row.Object.Metadata.Namespace,
			Age:       FormatAge(row.Object.Metadata.CreationTimestamp.Time),
		}
		if keysCol < len(row.Cells) {
			keys, _ := row.Cells[keysCol].(float64)
			item.KeysCount = int(keys)
		}
		if typeCol >= 0 && typeCol < len(row.Cells) {
			item.Type, _ = row.Cells[typeCol].(string)
		}
		out = append(out, item)
	}
	return out, nil
}

// GetConfigMaps returns all configmaps in the specified namespace.
func (b *KubeBridge) GetConfigMaps(namespace string) ([]ConfigMapSummary, error) {
	ns := namespace
	if ns == "all" || ns == "*" {
		ns = metav1.NamespaceAll
	}

	slog.Info("GetConfigMaps called", "namespace", ns)

	ctx := b.getContext()
	clientset, err := b.clientsetForInspect()
	if err != nil {
		slog.Error("GetConfigMaps failed: unable to acquire clientset", "namespace", ns, "error", err)
		return make([]ConfigMapSummary, 0), err
	}

	timeoutCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	list, err := listWithoutValues(timeoutCtx, clientset, "configmaps", ns)
	if err != nil {
		slog.Error("GetConfigMaps failed: error listing configmaps", "namespace", ns, "error", err)
		if apierrors.IsForbidden(err) {
			return make([]ConfigMapSummary, 0), NewAppError(ErrCodeForbidden, fmt.Sprintf("Access forbidden listing configmaps in namespace %q", namespace), err.Error(), false)
		}
		return make([]ConfigMapSummary, 0), NewAppError(ErrCodeInternalError, fmt.Sprintf("Failed to list configmaps in namespace %q", namespace), err.Error(), true)
	}

	res := make([]ConfigMapSummary, 0, len(list))
	for _, cm := range list {
		res = append(res, ConfigMapSummary{Name: cm.Name, Namespace: cm.Namespace, KeysCount: cm.KeysCount, Age: cm.Age})
	}
	slog.Info("GetConfigMaps returned", "namespace", ns, "count", len(res))
	return res, nil
}

// GetSecrets returns all secrets in the specified namespace.
func (b *KubeBridge) GetSecrets(namespace string) ([]SecretSummary, error) {
	ns := namespace
	if ns == "all" || ns == "*" {
		ns = metav1.NamespaceAll
	}

	slog.Info("GetSecrets called", "namespace", ns)

	ctx := b.getContext()
	clientset, err := b.clientsetForInspect()
	if err != nil {
		slog.Error("GetSecrets failed: unable to acquire clientset", "namespace", ns, "error", err)
		return make([]SecretSummary, 0), err
	}

	timeoutCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	res, err := listWithoutValues(timeoutCtx, clientset, "secrets", ns)
	if err != nil {
		slog.Error("GetSecrets failed: error listing secrets", "namespace", ns, "error", err)
		if apierrors.IsForbidden(err) {
			return make([]SecretSummary, 0), NewAppError(ErrCodeForbidden, fmt.Sprintf("Access forbidden listing secrets in namespace %q", namespace), err.Error(), false)
		}
		return make([]SecretSummary, 0), NewAppError(ErrCodeInternalError, fmt.Sprintf("Failed to list secrets in namespace %q", namespace), err.Error(), true)
	}

	slog.Info("GetSecrets returned", "namespace", ns, "count", len(res))
	return res, nil
}

// GetClusterConfigCounts returns the totals for the sidebar. What can't be counted, for example without the
// right to list it, is 0.
func (b *KubeBridge) GetClusterConfigCounts(namespace string) (ClusterConfigCounts, error) {
	ns := namespace
	if ns == "all" || ns == "*" {
		ns = metav1.NamespaceAll
	}

	slog.Info("GetClusterConfigCounts called", "namespace", ns)

	ctx := b.getContext()
	var counts ClusterConfigCounts
	if b.clientManager == nil {
		slog.Warn("GetClusterConfigCounts: client manager is nil")
		slog.Info("GetClusterConfigCounts returned", "namespace", ns, "counts", counts)
		return counts, nil
	}
	clientset, err := b.clientManager.GetClientset()
	if err != nil {
		slog.Error("GetClusterConfigCounts failed: unable to acquire clientset", "namespace", ns, "error", err)
		return counts, nil
	}

	timeoutCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	var wg sync.WaitGroup
	apps, batch, core := clientset.AppsV1(), clientset.BatchV1(), clientset.CoreV1()
	countItems(timeoutCtx, &wg, &counts.DeploymentCount, apps.Deployments(ns).List)
	countItems(timeoutCtx, &wg, &counts.StatefulSetCount, apps.StatefulSets(ns).List)
	countItems(timeoutCtx, &wg, &counts.JobCount, batch.Jobs(ns).List)
	countItems(timeoutCtx, &wg, &counts.CronJobCount, batch.CronJobs(ns).List)
	countItems(timeoutCtx, &wg, &counts.NodeCount, core.Nodes().List)
	countItems(timeoutCtx, &wg, &counts.ServiceCount, core.Services(ns).List)
	countItems(timeoutCtx, &wg, &counts.IngressCount, clientset.NetworkingV1().Ingresses(ns).List)
	countItems(timeoutCtx, &wg, &counts.ConfigMapCount, core.ConfigMaps(ns).List)
	countItems(timeoutCtx, &wg, &counts.SecretCount, core.Secrets(ns).List)
	wg.Wait()
	slog.Info("GetClusterConfigCounts returned", "namespace", ns, "counts", counts)
	return counts, nil
}

// countItems writes the number of items to total in the background. It fetches one item and lets the server
// count the rest.
func countItems[L interface {
	runtime.Object
	metav1.ListInterface
}](ctx context.Context, wg *sync.WaitGroup, total *int, list func(context.Context, metav1.ListOptions) (L, error)) {
	wg.Go(func() {
		first, err := list(ctx, metav1.ListOptions{Limit: 1})
		if err != nil {
			return
		}
		*total = meta.LenList(first)
		if remaining := first.GetRemainingItemCount(); remaining != nil {
			*total += int(*remaining)
		}
	})
}

// ============================================================================
// Data Inspection & Deletion API
// ============================================================================

// newConfigData returns text values as they are and binary ones as base64, since JSON can't carry raw bytes.
func newConfigData(data map[string][]byte) *ConfigData {
	res := &ConfigData{Values: make(map[string]string, len(data)), BinaryKeys: []string{}}
	for k, v := range data {
		if utf8.Valid(v) {
			res.Values[k] = string(v)
		} else {
			res.Values[k] = base64.StdEncoding.EncodeToString(v)
			res.BinaryKeys = append(res.BinaryKeys, k)
		}
	}
	return res
}

// GetConfigMapData returns all key-value entries for a configmap.
// GetConfigMapData queries CoreV1().ConfigMaps().Get().
func (b *KubeBridge) GetConfigMapData(namespace, name string) (*ConfigData, error) {
	slog.Info("GetConfigMapData called", "namespace", namespace, "name", name)
	ctx := b.getContext()
	clientset, err := b.clientsetForInspect()
	if err != nil {
		slog.Error("GetConfigMapData failed: unable to acquire clientset", "namespace", namespace, "name", name, "error", err)
		return nil, err
	}

	timeoutCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	cm, err := clientset.CoreV1().ConfigMaps(namespace).Get(timeoutCtx, name, metav1.GetOptions{})
	if err != nil {
		slog.Error("GetConfigMapData failed: get configmap failed", "namespace", namespace, "name", name, "error", err)
		return nil, resourceError(err, "load", "ConfigMap", namespace, name)
	}

	res := newConfigData(cm.BinaryData)
	for k, v := range cm.Data {
		res.Values[k] = v
	}
	slog.Info("GetConfigMapData returned", "namespace", namespace, "name", name, "keysCount", len(res.Values))
	return res, nil
}

// GetSecretData returns all decoded key-value entries for a secret.
// GetSecretData queries CoreV1().Secrets().Get().
func (b *KubeBridge) GetSecretData(namespace, name string) (*ConfigData, error) {
	slog.Info("GetSecretData called", "namespace", namespace, "name", name)
	ctx := b.getContext()
	clientset, err := b.clientsetForInspect()
	if err != nil {
		slog.Error("GetSecretData failed: unable to acquire clientset", "namespace", namespace, "name", name, "error", err)
		return nil, err
	}

	timeoutCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	sec, err := clientset.CoreV1().Secrets(namespace).Get(timeoutCtx, name, metav1.GetOptions{})
	if err != nil {
		slog.Error("GetSecretData failed: get secret failed", "namespace", namespace, "name", name, "error", err)
		return nil, resourceError(err, "load", "Secret", namespace, name)
	}

	res := newConfigData(sec.Data)
	slog.Info("GetSecretData returned", "namespace", namespace, "name", name, "keysCount", len(res.Values))
	return res, nil
}

// DeleteConfigMap deletes a configmap by name.
// DeleteConfigMap executes CoreV1().ConfigMaps().Delete().
func (b *KubeBridge) DeleteConfigMap(contextName, namespace, name string) error {
	return b.mutateWorkload(contextName, "delete", "ConfigMap", namespace, name, func(ctx context.Context, cs kubernetes.Interface) error {
		return cs.CoreV1().ConfigMaps(namespace).Delete(ctx, name, metav1.DeleteOptions{})
	})
}

// DeleteSecret deletes a secret by name.
// DeleteSecret executes CoreV1().Secrets().Delete().
func (b *KubeBridge) DeleteSecret(contextName, namespace, name string) error {
	return b.mutateWorkload(contextName, "delete", "Secret", namespace, name, func(ctx context.Context, cs kubernetes.Interface) error {
		return cs.CoreV1().Secrets(namespace).Delete(ctx, name, metav1.DeleteOptions{})
	})
}
