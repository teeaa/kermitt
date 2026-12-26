package ipc

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/teeaa/kermitt/pkg/kube"
)

// forbiddenAPI has no right to anything but to list deployments, of which there are none.
func forbiddenAPI(t *testing.T) *fakeAPI {
	return newFakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/deployments") {
			io.WriteString(w, `{"kind":"DeploymentList","apiVersion":"apps/v1","items":[]}`)
			return
		}
		w.WriteHeader(http.StatusForbidden)
		io.WriteString(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Forbidden","code":403,"message":"pods \"p\" is forbidden: User \"u\" cannot do this"}`)
	})
}

func TestForbiddenIsForbiddenEverywhere(t *testing.T) {
	b := newBridgeFor(t, apiContext{"a", forbiddenAPI(t)})
	for name, call := range map[string]func() error{
		"pods":     func() error { _, err := b.GetPods("shop", false); return err },
		"jobs":     func() error { _, err := b.GetJobs("shop"); return err },
		"nodes":    func() error { _, err := b.GetNodes(); return err },
		"overview": func() error { _, err := b.GetClusterOverview(); return err },
		"logs": func() error {
			_, err := b.StartLogStream(LogStreamRequest{ContextName: "a", Namespace: "shop", PodName: "p", ContainerName: "c"})
			return err
		},
		"download": func() error {
			_, err := b.CopyFileFromPod(CopyFromPodRequest{ContextName: "a", Namespace: "shop", PodName: "p", ContainerName: "c", RemotePath: "/x", LocalPath: filepath.Join(t.TempDir(), "x")})
			return err
		},
		"upload": func() error {
			_, err := b.CopyFileToPod(CopyToPodRequest{ContextName: "a", Namespace: "shop", PodName: "p", ContainerName: "c", RemotePath: "/x", LocalPath: t.TempDir()})
			return err
		},
	} {
		if appErr, ok := errors.AsType[*AppError](call()); !ok || appErr.Code != ErrCodeForbidden {
			t.Errorf("%s: expected FORBIDDEN, got %v", name, appErr)
		}
	}
}

func TestCountsTellUnknownFromNone(t *testing.T) {
	b := newBridgeFor(t, apiContext{"a", forbiddenAPI(t)})
	got, err := b.GetClusterConfigCounts("shop")
	if want := (ClusterConfigCounts{0, -1, -1, -1, -1, -1, -1, -1, -1}); err != nil || got != want {
		t.Errorf("counts %+v, %v; want %+v", got, err, want)
	}
}

// The window asks for the namespaces itself, and gets the one of the context when it may not list them.
func TestWarmUpDoesNotGuessTheNamespaces(t *testing.T) {
	b := newBridgeFor(t, apiContext{"a", forbiddenAPI(t)})
	events := &mockEmitter{}
	b.SetCustomEmitter(events)
	clientset, err := b.clientManager.GetClientset()
	if err != nil {
		t.Fatal(err)
	}
	b.bootstrapper.loadAllNamespaces(t.Context(), clientset)
	if len(events.events) != 0 {
		t.Errorf("sent %v without the right to list the namespaces", events.events)
	}
}

func TestGetInitialState_ReportsABrokenKubeconfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(path, []byte("contexts: {{{"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBECONFIG", path)
	cm := kube.NewClientManager()
	b := NewKubeBridge(cm)
	t.Cleanup(b.Close)
	_, err := b.GetInitialState()
	if _, ok := errors.AsType[*AppError](err); !ok || !strings.Contains(err.Error(), path) {
		t.Errorf("a kubeconfig that can't be read gives %v", err)
	}
}

func TestStopLogStream_EndsAStreamOnce(t *testing.T) {
	b := newBridgeFor(t, apiContext{"a", newFakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})})
	ends := make(chan StreamEndPayload, 10)
	b.SetCustomEmitter(emitterFunc(func(name string, data ...any) {
		if name == EventLogStreamEnd {
			ends <- data[0].(StreamEndPayload)
		}
	}))
	id, err := b.StartLogStream(LogStreamRequest{ContextName: "a", Namespace: "shop", PodName: "p", ContainerName: "c"})
	if err != nil {
		t.Fatal(err)
	}
	for _, stop := range []string{id, id, "never-started"} {
		if err := b.StopLogStream(stop); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case end := <-ends:
		if end != (StreamEndPayload{StreamID: id, Reason: "stopped"}) {
			t.Errorf("ended with %+v", end)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the end of the stream was not told")
	}
	select {
	case end := <-ends:
		t.Errorf("another end: %+v", end)
	case <-time.After(200 * time.Millisecond):
	}
}

func TestStartLogStream_GivesUpConnecting(t *testing.T) {
	normal := logConnectTimeout
	logConnectTimeout = 50 * time.Millisecond
	t.Cleanup(func() { logConnectTimeout = normal })
	b := newBridgeFor(t, apiContext{"a", newFakeAPI(t, func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })})
	failed := make(chan error, 1)
	go func() {
		_, err := b.StartLogStream(LogStreamRequest{ContextName: "a", Namespace: "shop", PodName: "p", ContainerName: "c"})
		failed <- err
	}()
	select {
	case err := <-failed:
		if appErr, ok := errors.AsType[*AppError](err); !ok || appErr.Code != ErrCodeClusterTimeout {
			t.Errorf("got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("still connecting")
	}
}

func TestRequestsAreValidated(t *testing.T) {
	b := newBridgeFor(t, apiContext{"a", forbiddenAPI(t)})
	forward := func(kind string) error {
		_, err := b.StartPortForward(PortForwardRequest{ContextName: "a", Namespace: "shop", Kind: kind, Name: "api", Port: 80})
		return err
	}
	for name, err := range map[string]error{
		"logs without a namespace":  func() error { _, err := b.StartLogStream(LogStreamRequest{ContextName: "a", PodName: "p"}); return err }(),
		"forwarding a deployment":   forward("Deployment"),
		"forwarding something else": forward("teapot"),
	} {
		if appErr, ok := errors.AsType[*AppError](err); !ok || appErr.Code != ErrCodeInvalidRequest {
			t.Errorf("%s: expected INVALID_REQUEST, got %v", name, err)
		}
	}
	if err := forward("svc"); err == nil || !strings.Contains(err.Error(), "Service shop/api") {
		t.Errorf("svc is not seen as a service: %v", err)
	}
}

func TestWorkloadCache_GivesCopies(t *testing.T) {
	c := NewWorkloadCache()
	stored := []JobSummary{{Name: "a"}, {Name: "b"}}
	c.SetJobs("shop", stored)
	stored[0].Name = "changed"
	got, _ := c.GetJobs("shop")
	got[1].Name = "changed"
	if again, ok := c.GetJobs("shop"); !ok || again[0].Name != "a" || again[1].Name != "b" {
		t.Errorf("the cached list was changed from outside: %+v", again)
	}
}
