package ipc

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/teeaa/kermitt/pkg/kube"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/yaml"
)

const inspectTimeout = 10 * time.Second

// canonicalKind maps user-facing kind aliases to the Kubernetes kind name.
func canonicalKind(kind string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "pod", "pods":
		return "Pod", nil
	case "deployment", "deployments", "deploy":
		return "Deployment", nil
	case "statefulset", "statefulsets", "sts":
		return "StatefulSet", nil
	case "job", "jobs":
		return "Job", nil
	case "cronjob", "cronjobs", "cj":
		return "CronJob", nil
	case "node", "nodes":
		return "Node", nil
	case "service", "services", "svc":
		return "Service", nil
	case "ingress", "ingresses", "ing":
		return "Ingress", nil
	case "configmap", "configmaps", "cm":
		return "ConfigMap", nil
	case "secret", "secrets":
		return "Secret", nil
	default:
		return "", NewAppError(ErrCodeInvalidRequest, fmt.Sprintf("unsupported resource kind: %q", kind), "", false)
	}
}

// fetchResource retrieves one live resource and restores its apiVersion/kind, which client-go
// strips from typed responses.
func fetchResource(ctx context.Context, cs kubernetes.Interface, kind, namespace, name string) (runtime.Object, error) {
	canonical, err := canonicalKind(kind)
	if err != nil {
		return nil, err
	}

	var obj runtime.Object
	opts := metav1.GetOptions{}
	switch canonical {
	case "Pod":
		obj, err = cs.CoreV1().Pods(namespace).Get(ctx, name, opts)
	case "Deployment":
		obj, err = cs.AppsV1().Deployments(namespace).Get(ctx, name, opts)
	case "StatefulSet":
		obj, err = cs.AppsV1().StatefulSets(namespace).Get(ctx, name, opts)
	case "Job":
		obj, err = cs.BatchV1().Jobs(namespace).Get(ctx, name, opts)
	case "CronJob":
		obj, err = cs.BatchV1().CronJobs(namespace).Get(ctx, name, opts)
	case "Node":
		obj, err = cs.CoreV1().Nodes().Get(ctx, name, opts)
	case "Service":
		obj, err = cs.CoreV1().Services(namespace).Get(ctx, name, opts)
	case "Ingress":
		obj, err = cs.NetworkingV1().Ingresses(namespace).Get(ctx, name, opts)
	case "ConfigMap":
		obj, err = cs.CoreV1().ConfigMaps(namespace).Get(ctx, name, opts)
	case "Secret":
		obj, err = cs.CoreV1().Secrets(namespace).Get(ctx, name, opts)
	}
	if err != nil {
		return nil, err
	}

	if gvks, _, gvkErr := scheme.Scheme.ObjectKinds(obj); gvkErr == nil && len(gvks) > 0 {
		obj.GetObjectKind().SetGroupVersionKind(gvks[0])
	}
	return obj, nil
}

// clientsetForInspect returns the active clientset or a UI-friendly error.
func (b *KubeBridge) clientsetForInspect() (kubernetes.Interface, error) {
	if b.clientManager == nil {
		return nil, NewAppError(ErrCodeConnectionRefused, "no active Kubernetes client manager", "", false)
	}
	cs, err := b.clientManager.GetClientset()
	if err != nil {
		return nil, clientError(err)
	}
	return cs, nil
}

// upgradeForbiddenRe finds a missing permission for shells, file copies and port forwards. For those, client-go
// passes on only the text of the server's answer.
var upgradeForbiddenRe = regexp.MustCompile(`unable to upgrade connection: .* is forbidden: `)

// apiError makes an AppError of whatever a request to the cluster failed with, so that the interface can tell the
// causes apart. One that is an AppError already stays as it is.
func apiError(err error, message string) *AppError {
	if appErr, ok := errors.AsType[*AppError](err); ok {
		return appErr
	}
	code, retryable := ErrCodeInternalError, true
	switch {
	case errors.Is(err, kube.ErrContextChanged):
		code, retryable, message = ErrCodeInvalidRequest, false, "The active context changed, so nothing was done."
	case errors.Is(err, kube.ErrAuthInProgress):
		code, message = ErrCodeAuthFailed, "Authentication in progress — finish signing in via your browser"
	case errors.Is(err, kube.ErrAuthPaused):
		code, message = ErrCodeAuthFailed, "Authentication paused — focus Kermitt to retry signing in"
	case apierrors.IsUnauthorized(err):
		code = ErrCodeAuthFailed
	case apierrors.IsForbidden(err) || upgradeForbiddenRe.MatchString(err.Error()):
		code, retryable = ErrCodeForbidden, false
	case apierrors.IsNotFound(err):
		retryable = false
	case apierrors.IsTimeout(err) || errors.Is(err, context.DeadlineExceeded):
		code = ErrCodeClusterTimeout
	}
	return NewAppError(code, message, err.Error(), retryable)
}

// resourceError is apiError for an action on one resource.
func resourceError(err error, action, kind, namespace, name string) *AppError {
	target := name
	if namespace != "" {
		target = namespace + "/" + name
	}
	return apiError(err, fmt.Sprintf("Failed to %s %s %s", action, kind, target))
}

// GetResourceYAML fetches the live Kubernetes resource and marshals it to YAML.
func (b *KubeBridge) GetResourceYAML(contextName, kind, namespace, name string) (string, error) {
	slog.Info("GetResourceYAML called", "context", contextName, "kind", kind, "namespace", namespace, "name", name)
	cs, err := b.clientsetForMutation(contextName)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(b.getContext(), inspectTimeout)
	defer cancel()

	obj, err := fetchResource(ctx, cs, kind, namespace, name)
	if err != nil {
		slog.Error("GetResourceYAML failed", "kind", kind, "namespace", namespace, "name", name, "error", err)
		return "", resourceError(err, "load", kind, namespace, name)
	}
	if accessor, accErr := meta.Accessor(obj); accErr == nil {
		accessor.SetManagedFields(nil)
	}

	yamlBytes, err := yaml.Marshal(obj)
	if err != nil {
		return "", NewAppError(ErrCodeInternalError, "Failed to write the resource as YAML", err.Error(), false)
	}
	return string(yamlBytes), nil
}

// GetResourceMetadata returns the live labels, annotations, and pod selector of a resource.
func (b *KubeBridge) GetResourceMetadata(contextName, kind, namespace, name string) (ResourceMetadata, error) {
	slog.Info("GetResourceMetadata called", "context", contextName, "kind", kind, "namespace", namespace, "name", name)
	out := ResourceMetadata{Labels: map[string]string{}, Annotations: map[string]string{}}
	cs, err := b.clientsetForMutation(contextName)
	if err != nil {
		return out, err
	}
	ctx, cancel := context.WithTimeout(b.getContext(), inspectTimeout)
	defer cancel()

	obj, err := fetchResource(ctx, cs, kind, namespace, name)
	if err != nil {
		slog.Error("GetResourceMetadata failed", "kind", kind, "namespace", namespace, "name", name, "error", err)
		return out, resourceError(err, "load", kind, namespace, name)
	}
	accessor, err := meta.Accessor(obj)
	if err != nil {
		return out, NewAppError(ErrCodeInternalError, "Failed to read the resource's metadata", err.Error(), false)
	}
	if labels := accessor.GetLabels(); labels != nil {
		out.Labels = labels
	}
	if annotations := accessor.GetAnnotations(); annotations != nil {
		out.Annotations = annotations
	}
	out.Selector = podSelector(obj)
	return out, nil
}

// GetResourceEvents returns the events recorded against a resource, newest first.
// An empty list is normal: the API server only retains events for a limited time (1 hour by default).
func (b *KubeBridge) GetResourceEvents(contextName, kind, namespace, name string) ([]ResourceEvent, error) {
	slog.Info("GetResourceEvents called", "context", contextName, "kind", kind, "namespace", namespace, "name", name)
	events := make([]ResourceEvent, 0)
	canonical, err := canonicalKind(kind)
	if err != nil {
		return events, err
	}
	cs, err := b.clientsetForMutation(contextName)
	if err != nil {
		return events, err
	}
	ctx, cancel := context.WithTimeout(b.getContext(), inspectTimeout)
	defer cancel()

	list, err := cs.CoreV1().Events(namespace).List(ctx, metav1.ListOptions{
		FieldSelector: fields.Set{
			"involvedObject.kind": canonical,
			"involvedObject.name": name,
		}.String(),
	})
	if err != nil {
		slog.Error("GetResourceEvents failed", "kind", kind, "namespace", namespace, "name", name, "error", err)
		return events, resourceError(err, "list events for", canonical, namespace, name)
	}

	for i := range list.Items {
		events = append(events, mapEvent(&list.Items[i]))
	}
	sort.SliceStable(events, func(i, j int) bool { return events[i].LastSeen.After(events[j].LastSeen) })
	return events, nil
}

// mapEvent flattens an event, covering both the legacy and the events.k8s.io timestamp fields.
func mapEvent(e *corev1.Event) ResourceEvent {
	lastSeen := e.LastTimestamp.Time
	count := e.Count
	if e.Series != nil {
		if e.Series.LastObservedTime.After(lastSeen) {
			lastSeen = e.Series.LastObservedTime.Time
		}
		count = max(count, e.Series.Count)
	}
	if lastSeen.IsZero() {
		lastSeen = e.EventTime.Time
	}
	if lastSeen.IsZero() {
		lastSeen = e.CreationTimestamp.Time
	}
	source := e.Source.Component
	if source == "" {
		source = e.ReportingController
	}
	return ResourceEvent{
		Type:     e.Type,
		Reason:   e.Reason,
		Message:  e.Message,
		Count:    max(count, 1),
		Source:   source,
		Age:      FormatAge(lastSeen),
		LastSeen: lastSeen,
	}
}

// formatContainerPorts renders declared container ports as "8080/TCP (http)".
func formatContainerPorts(ports []corev1.ContainerPort) []string {
	out := make([]string, 0, len(ports))
	for _, p := range ports {
		protocol := p.Protocol
		if protocol == "" {
			protocol = corev1.ProtocolTCP
		}
		formatted := fmt.Sprintf("%d/%s", p.ContainerPort, protocol)
		if p.Name != "" {
			formatted += " (" + p.Name + ")"
		}
		out = append(out, formatted)
	}
	return out
}
