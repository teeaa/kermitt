package kube

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/portforward"
	"k8s.io/client-go/transport/spdy"
)

const forwardTimeout = 15 * time.Second

var (
	// ErrLocalPort is returned when nothing can listen on the chosen port of this computer.
	ErrLocalPort = errors.New("cannot listen on the local port")
	// ErrNotForwardable is returned when a service has no pod or port to forward to.
	ErrNotForwardable = errors.New("cannot forward to the service")
)

// ForwardPort makes a port of a pod available on 127.0.0.1 until ctx is cancelled. A localPort of 0 is any
// free one; the one in use is returned. done gets a value when forwarding has ended.
func ForwardPort(ctx context.Context, clientset kubernetes.Interface, config *rest.Config, namespace, pod string, localPort, podPort int) (port int, done <-chan error, err error) {
	if clientset == nil || config == nil {
		return 0, nil, fmt.Errorf("kubernetes client is not initialized")
	}
	if namespace == "" || pod == "" {
		return 0, nil, fmt.Errorf("namespace and pod must not be empty")
	}
	transport, upgrader, err := spdy.RoundTripperFor(config)
	if err != nil {
		return 0, nil, fmt.Errorf("failed to create SPDY transport: %w", err)
	}
	url := clientset.CoreV1().RESTClient().Post().Resource("pods").Namespace(namespace).Name(pod).SubResource("portforward").URL()
	dialer := spdy.NewDialer(upgrader, &http.Client{Transport: transport}, http.MethodPost, url)

	forwarding, cancel := context.WithCancel(ctx)
	ready := make(chan struct{})
	var problems bytes.Buffer // why it could not listen, which the error itself does not say
	forwarder, err := portforward.NewOnAddressesWithContext(forwarding, dialer, []string{"127.0.0.1"}, []string{fmt.Sprintf("%d:%d", localPort, podPort)}, ready, nil, &problems)
	if err != nil {
		cancel()
		return 0, nil, err
	}
	ended := make(chan error, 1)
	go func() {
		defer cancel()
		err := forwarder.ForwardPorts()
		if err != nil && problems.Len() > 0 {
			err = fmt.Errorf("%w: %s", ErrLocalPort, bytes.TrimSpace(problems.Bytes()))
		}
		ended <- err
	}()
	select {
	case <-ready:
	case err := <-ended:
		if err == nil {
			err = context.Canceled
		}
		return 0, nil, err
	case <-ctx.Done(): // connecting does not stop by itself
		return 0, nil, ctx.Err()
	case <-time.After(forwardTimeout):
		cancel()
		return 0, nil, fmt.Errorf("connecting to pod %s/%s: %w", namespace, pod, context.DeadlineExceeded)
	}
	ports, err := forwarder.GetPorts()
	if err != nil {
		cancel()
		return 0, nil, err
	}
	return int(ports[0].Local), ended, nil
}

// ServicePod finds a ready pod behind a port of a service, and which port of the pod it leads to.
func ServicePod(ctx context.Context, clientset kubernetes.Interface, namespace, name string, port int) (pod string, podPort int, err error) {
	if clientset == nil {
		return "", 0, fmt.Errorf("kubernetes clientset is nil")
	}
	if namespace == "" || name == "" {
		return "", 0, fmt.Errorf("namespace and name must not be empty")
	}
	service, err := clientset.CoreV1().Services(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return "", 0, err
	}
	at := slices.IndexFunc(service.Spec.Ports, func(p corev1.ServicePort) bool {
		return int(p.Port) == port && (p.Protocol == corev1.ProtocolTCP || p.Protocol == "")
	})
	if at < 0 {
		return "", 0, fmt.Errorf("%w: it has no TCP port %d", ErrNotForwardable, port)
	}
	if len(service.Spec.Selector) == 0 {
		return "", 0, fmt.Errorf("%w: it does not select any pods", ErrNotForwardable)
	}
	pods, err := clientset.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: labels.SelectorFromSet(service.Spec.Selector).String()})
	if err != nil {
		return "", 0, err
	}
	for i := range pods.Items {
		p := &pods.Items[i]
		if p.DeletionTimestamp != nil || !slices.ContainsFunc(p.Status.Conditions, func(c corev1.PodCondition) bool {
			return c.Type == corev1.PodReady && c.Status == corev1.ConditionTrue
		}) {
			continue
		}
		podPort, ok := targetPort(service, service.Spec.Ports[at], p)
		if !ok {
			return "", 0, fmt.Errorf("%w: pod %s has no port named %q", ErrNotForwardable, p.Name, service.Spec.Ports[at].TargetPort.StrVal)
		}
		return p.Name, podPort, nil
	}
	return "", 0, fmt.Errorf("%w: none of its pods is ready", ErrNotForwardable)
}

// targetPort is the port of a pod that a port of a service leads to.
func targetPort(service *corev1.Service, port corev1.ServicePort, pod *corev1.Pod) (int, bool) {
	target := port.TargetPort
	if service.Spec.ClusterIP == corev1.ClusterIPNone { // connections go to the pod itself, on the same port
		return int(port.Port), true
	}
	if target.Type == intstr.Int {
		if target.IntVal == 0 {
			return int(port.Port), true
		}
		return int(target.IntVal), true
	}
	for _, c := range slices.Concat(pod.Spec.Containers, pod.Spec.InitContainers) { // a sidecar is an init container
		for _, p := range c.Ports {
			if p.Name == target.StrVal && (p.Protocol == corev1.ProtocolTCP || p.Protocol == "") {
				return int(p.ContainerPort), true
			}
		}
	}
	return 0, false
}
