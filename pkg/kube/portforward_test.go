package kube

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"

	"github.com/teeaa/kermitt/internal/testkube"
)

func TestForwardPort(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { testkube.ServePortForward(w, r, nil) }))
	defer srv.Close()
	cfg := &rest.Config{Host: srv.URL}
	clientset, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	port, done, err := ForwardPort(ctx, clientset, cfg, "ns", "api", 0, 8080)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(conn, "hello")
	_ = conn.(*net.TCPConn).CloseWrite()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if got, err := io.ReadAll(conn); string(got) != "8080:hello" {
		t.Errorf("got %q, %v", got, err)
	}

	if _, _, err := ForwardPort(ctx, clientset, cfg, "ns", "api", port, 8080); !errors.Is(err, ErrLocalPort) {
		t.Errorf("a port that is in use gives %v", err)
	}

	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("it did not end")
	}
	if conn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port)); err == nil {
		_ = conn.Close()
		t.Error("the port is still open")
	}
}

func TestForwardPortCancelledWhileConnecting(t *testing.T) {
	connecting, release := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		close(connecting)
		<-release
	}))
	defer srv.Close()
	defer close(release)
	cfg := &rest.Config{Host: srv.URL}
	clientset, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-connecting
		cancel()
	}()
	began := time.Now()
	if _, _, err := ForwardPort(ctx, clientset, cfg, "ns", "api", 0, 8080); !errors.Is(err, context.Canceled) {
		t.Errorf("a cancelled start gives %v", err)
	}
	if took := time.Since(began); took > forwardTimeout/2 {
		t.Errorf("a cancelled start took %v", took)
	}
}

func TestServicePod(t *testing.T) {
	pod := func(name, app string, ready corev1.ConditionStatus) *corev1.Pod {
		return &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "ns", Labels: map[string]string{"app": app}},
			Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "c", Ports: []corev1.ContainerPort{{Name: "web", ContainerPort: 8080}}}}},
			Status:     corev1.PodStatus{Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: ready}}},
		}
	}
	service := func(name, app, clusterIP string) *corev1.Service {
		s := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "ns"}, Spec: corev1.ServiceSpec{ClusterIP: clusterIP, Ports: []corev1.ServicePort{
			{Port: 80, TargetPort: intstr.FromString("web")}, {Port: 81, TargetPort: intstr.FromInt32(9000)}, {Port: 82}, {Port: 83, TargetPort: intstr.FromString("gone")}, {Port: 53, Protocol: corev1.ProtocolUDP},
		}}}
		if app != "" {
			s.Spec.Selector = map[string]string{"app": app}
		}
		return s
	}
	clientset := fake.NewClientset(
		pod("api-1", "api", corev1.ConditionFalse), pod("api-2", "api", corev1.ConditionTrue), pod("down-1", "down", corev1.ConditionFalse),
		service("api", "api", "10.0.0.1"), service("headless", "api", corev1.ClusterIPNone), service("down", "down", "10.0.0.2"), service("external", "", "10.0.0.3"),
	)
	for _, tt := range []struct {
		service string
		port    int
		want    int // 0 when it can't
	}{
		{"api", 80, 8080}, {"api", 81, 9000}, {"api", 82, 82}, {"api", 83, 0}, {"api", 53, 0}, {"api", 8080, 0},
		{"headless", 81, 81}, {"down", 80, 0}, {"external", 80, 0},
	} {
		name, port, err := ServicePod(context.Background(), clientset, "ns", tt.service, tt.port)
		if tt.want == 0 {
			if !errors.Is(err, ErrNotForwardable) {
				t.Errorf("%s:%d gives %q %d %v", tt.service, tt.port, name, port, err)
			}
		} else if name != "api-2" || port != tt.want || err != nil {
			t.Errorf("%s:%d = %q %d %v, want port %d of api-2", tt.service, tt.port, name, port, err, tt.want)
		}
	}
}
