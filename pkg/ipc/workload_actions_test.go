package ipc

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/teeaa/kermitt/pkg/kube"
	"github.com/teeaa/kermitt/pkg/settings"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
)

type recordedRequest struct {
	Method string
	Path   string
	Query  string
	Body   []byte
}

// fakeAPI is a minimal Kubernetes API server that records every request it receives.
type fakeAPI struct {
	URL string

	mu       sync.Mutex
	requests []recordedRequest
}

func newFakeAPI(t *testing.T, handler http.HandlerFunc) *fakeAPI {
	t.Helper()
	api := &fakeAPI{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		api.mu.Lock()
		api.requests = append(api.requests, recordedRequest{r.Method, r.URL.Path, r.URL.RawQuery, body})
		api.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		handler(w, r)
	}))
	t.Cleanup(srv.Close)
	api.URL = srv.URL
	return api
}

func (a *fakeAPI) find(method, path string) *recordedRequest {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := range a.requests {
		if a.requests[i].Method == method && a.requests[i].Path == path {
			return &a.requests[i]
		}
	}
	return nil
}

func (a *fakeAPI) count(method, path string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	n := 0
	for _, r := range a.requests {
		if r.Method == method && r.Path == path {
			n++
		}
	}
	return n
}

// newBridgeFor builds a bridge whose kubeconfig has one context per named fake API server.
// The first context is active.
func newBridgeFor(t *testing.T, contexts ...struct {
	name string
	api  *fakeAPI
}) *KubeBridge {
	t.Helper()
	var clusters, ctxs strings.Builder
	for _, c := range contexts {
		fmt.Fprintf(&clusters, "- {name: %s, cluster: {server: %q}}\n", c.name, c.api.URL)
		fmt.Fprintf(&ctxs, "- {name: %s, context: {cluster: %s, user: u}}\n", c.name, c.name)
	}
	cfg := fmt.Sprintf("apiVersion: v1\nkind: Config\ncurrent-context: %s\nusers: [{name: u, user: {}}]\nclusters:\n%scontexts:\n%s",
		contexts[0].name, clusters.String(), ctxs.String())
	path := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBECONFIG", path)
	cm := kube.NewClientManager()
	b := NewKubeBridge(cm)
	t.Cleanup(b.Close)
	return b
}

type apiContext = struct {
	name string
	api  *fakeAPI
}

func TestScaleWorkload_UpdatesScaleSubresource(t *testing.T) {
	for kind, plural := range map[string]string{"Deployment": "deployments", "StatefulSet": "statefulsets"} {
		t.Run(kind, func(t *testing.T) {
			path := "/apis/apps/v1/namespaces/shop/" + plural + "/api/scale"
			api := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
				io.WriteString(w, `{"kind":"Scale","apiVersion":"autoscaling/v1","metadata":{"name":"api","namespace":"shop","resourceVersion":"7"},"spec":{"replicas":1}}`)
			})
			b := newBridgeFor(t, apiContext{"a", api})

			if err := b.ScaleWorkload("a", "shop", kind, "api", 4); err != nil {
				t.Fatal(err)
			}
			put := api.find(http.MethodPut, path)
			if put == nil {
				t.Fatalf("expected PUT %s, got %+v", path, api.requests)
			}
			if !strings.Contains(string(put.Body), "\x08\x04") && !strings.Contains(string(put.Body), `"replicas":4`) {
				t.Errorf("expected replicas=4 in request body, got %q", put.Body)
			}
		})
	}
}

func TestRestartRollout_StampsPodTemplate(t *testing.T) {
	api := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"kind":"Deployment","apiVersion":"apps/v1","metadata":{"name":"api","namespace":"shop"}}`)
	})
	b := newBridgeFor(t, apiContext{"a", api})

	if err := b.RestartRollout("a", "shop", "Deployment", "api"); err != nil {
		t.Fatal(err)
	}
	patch := api.find(http.MethodPatch, "/apis/apps/v1/namespaces/shop/deployments/api")
	if patch == nil {
		t.Fatalf("expected a PATCH request, got %+v", api.requests)
	}
	if !strings.Contains(string(patch.Body), "kubectl.kubernetes.io/restartedAt") {
		t.Errorf("expected restartedAt annotation in patch, got %s", patch.Body)
	}
}

func TestRestartRollout_RefusesPausedDeployment(t *testing.T) {
	api := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"kind":"Deployment","apiVersion":"apps/v1","metadata":{"name":"api","namespace":"shop"},"spec":{"paused":true}}`)
	})
	b := newBridgeFor(t, apiContext{"a", api})

	if err := b.RestartRollout("a", "shop", "Deployment", "api"); err == nil {
		t.Fatal("expected an error for a paused deployment")
	}
	if api.count(http.MethodPatch, "/apis/apps/v1/namespaces/shop/deployments/api") != 0 {
		t.Error("a paused deployment must not be patched")
	}
}

func TestDeleteWorkload_DeletesWithBackgroundPropagation(t *testing.T) {
	for kind, path := range map[string]string{
		"Deployment":  "/apis/apps/v1/namespaces/shop/deployments/x",
		"StatefulSet": "/apis/apps/v1/namespaces/shop/statefulsets/x",
		"Job":         "/apis/batch/v1/namespaces/shop/jobs/x",
		"CronJob":     "/apis/batch/v1/namespaces/shop/cronjobs/x",
	} {
		t.Run(kind, func(t *testing.T) {
			api := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
				io.WriteString(w, `{"kind":"Status","apiVersion":"v1","status":"Success"}`)
			})
			b := newBridgeFor(t, apiContext{"a", api})
			if err := b.DeleteWorkload("a", "shop", kind, "x"); err != nil {
				t.Fatal(err)
			}
			del := api.find(http.MethodDelete, path)
			if del == nil {
				t.Fatalf("expected DELETE %s, got %+v", path, api.requests)
			}
			if !strings.Contains(string(del.Body), "Background") {
				t.Errorf("expected background propagation, got %q", del.Body)
			}
		})
	}
}

func TestSetCronJobSuspend_PatchesSpec(t *testing.T) {
	for _, suspend := range []bool{true, false} {
		api := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, `{"kind":"CronJob","apiVersion":"batch/v1","metadata":{"name":"nightly","namespace":"shop"}}`)
		})
		b := newBridgeFor(t, apiContext{"a", api})
		if err := b.SetCronJobSuspend("a", "shop", "nightly", suspend); err != nil {
			t.Fatal(err)
		}
		patch := api.find(http.MethodPatch, "/apis/batch/v1/namespaces/shop/cronjobs/nightly")
		if patch == nil {
			t.Fatalf("expected a PATCH request, got %+v", api.requests)
		}
		var got batchv1.CronJob
		if err := json.Unmarshal(patch.Body, &got); err != nil || got.Spec.Suspend == nil || *got.Spec.Suspend != suspend {
			t.Errorf("expected suspend=%t in patch, got %s (err=%v)", suspend, patch.Body, err)
		}
	}
}

func TestWorkloadMutation_ReportsAPIFailure(t *testing.T) {
	api := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		io.WriteString(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Forbidden","code":403,"message":"nope"}`)
	})
	b := newBridgeFor(t, apiContext{"a", api})
	err := b.DeleteWorkload("a", "shop", "Deployment", "api")
	var appErr *AppError
	if !errors.As(err, &appErr) || appErr.Code != ErrCodeForbidden {
		t.Fatalf("expected a FORBIDDEN AppError, got %v", err)
	}
}

func TestWorkloadMutation_NextListIsLive(t *testing.T) {
	api := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			io.WriteString(w, `{"kind":"Status","apiVersion":"v1","status":"Success"}`)
			return
		}
		io.WriteString(w, `{"kind":"DeploymentList","apiVersion":"apps/v1","items":[{"metadata":{"name":"api","namespace":"shop"}}]}`)
	})
	b := newBridgeFor(t, apiContext{"a", api})
	list := "/apis/apps/v1/namespaces/shop/deployments"

	_, _ = b.GetDeployments("shop")
	_, _ = b.GetDeployments("shop")
	if n := api.count(http.MethodGet, list); n != 1 {
		t.Fatalf("expected the second read to be cached, got %d list calls", n)
	}
	if err := b.DeleteWorkload("a", "shop", "Deployment", "other"); err != nil {
		t.Fatal(err)
	}
	_, _ = b.GetDeployments("shop")
	if n := api.count(http.MethodGet, list); n != 2 {
		t.Fatalf("expected a live read after a mutation, got %d list calls", n)
	}
}

func TestWorkloadCache_Expires(t *testing.T) {
	c := NewWorkloadCache()
	c.SetDeployments("shop", []DeploymentSummary{{Name: "api"}})
	if _, ok := c.GetDeployments("shop"); !ok {
		t.Fatal("expected a fresh entry to be served")
	}
	c.workloadsUpdatedAt["deployments/shop"] = time.Now().Add(-workloadCacheTTL - time.Second)
	if _, ok := c.GetDeployments("shop"); ok {
		t.Fatal("expected an expired entry to be ignored")
	}
}

// A list that started against cluster A must not be cached as cluster B's data when the user
// switches context before it returns.
func TestSwitchContext_DiscardsInFlightResponses(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	list := func(name string) string {
		return `{"kind":"DeploymentList","apiVersion":"apps/v1","items":[{"metadata":{"name":"` + name + `","namespace":"shop"}}]}`
	}
	staging := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/deployments") {
			once.Do(func() { close(started) })
			<-release
		}
		io.WriteString(w, list("from-staging"))
	})
	prod := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, list("from-prod")) })
	b := newBridgeFor(t, apiContext{"staging", staging}, apiContext{"prod", prod})

	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = b.GetDeployments("shop")
	}()
	<-started
	if err := b.SwitchContext("prod"); err != nil {
		t.Fatal(err)
	}
	close(release)
	<-done

	got, err := b.GetDeployments("shop")
	if err != nil || len(got) != 1 || got[0].Name != "from-prod" {
		t.Fatalf("expected prod's deployments after switching, got %+v (err=%v)", got, err)
	}
}

type execExits chan ExecExitPayload

func (e execExits) Emit(_ string, data ...any) {
	if exit, ok := data[0].(ExecExitPayload); ok {
		e <- exit
	}
}

func TestStartPodExec_LeavesNoShellBehind(t *testing.T) {
	for name, leave := range map[string]func(b *KubeBridge){
		"context switch": func(b *KubeBridge) { _ = b.SwitchContext("prod") },
		"close":          func(b *KubeBridge) { b.Close() },
	} {
		t.Run(name, func(t *testing.T) {
			var b *KubeBridge
			over := make(chan struct{})
			defer close(over)
			staging := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/exec") {
					select {
					case <-r.Context().Done():
					case <-over:
					}
					return
				}
				if r.URL.Path == "/api/v1/namespaces/shop/pods/api" { // read to find the container, before the shell starts
					leave(b)
				}
				io.WriteString(w, `{"kind":"Pod","apiVersion":"v1","spec":{"containers":[{"name":"app"}]}}`)
			})
			prod := newFakeAPI(t, func(w http.ResponseWriter, _ *http.Request) {
				io.WriteString(w, `{"kind":"List","apiVersion":"v1","items":[]}`)
			})
			b = newBridgeFor(t, apiContext{"staging", staging}, apiContext{"prod", prod})
			exits := make(execExits, 1)
			b.SetCustomEmitter(exits)

			_, err := b.StartPodExec(ExecRequest{ContextName: "staging", Namespace: "shop", PodName: "api"})
			var appErr *AppError
			if !errors.As(err, &appErr) || appErr.Code != ErrCodeInvalidRequest {
				t.Errorf("got %v", err)
			}
			select {
			case <-exits:
			case <-time.After(5 * time.Second):
				t.Error("the shell is still running")
			}
		})
	}
}

// Rows from staging can still be on screen when the backend is already on prod.
func TestMutationsAndInspection_RefuseOtherContext(t *testing.T) {
	ok := func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"kind":"Status","apiVersion":"v1","status":"Success"}`)
	}
	staging, prod := newFakeAPI(t, ok), newFakeAPI(t, ok)
	b := newBridgeFor(t, apiContext{"staging", staging}, apiContext{"prod", prod})
	if err := b.SwitchContext("prod"); err != nil {
		t.Fatal(err)
	}

	for name, mutate := range map[string]func() error{
		"ScaleWorkload":     func() error { return b.ScaleWorkload("staging", "shop", "Deployment", "api", 0) },
		"RestartRollout":    func() error { return b.RestartRollout("staging", "shop", "Deployment", "api") },
		"DeleteWorkload":    func() error { return b.DeleteWorkload("staging", "shop", "Deployment", "api") },
		"SetCronJobSuspend": func() error { return b.SetCronJobSuspend("staging", "shop", "api", true) },
		"DeletePod":         func() error { return b.DeletePod("staging", "shop", "api", nil) },
		"RestartPod":        func() error { return b.RestartPod("staging", "shop", "api") },
		"TriggerCronJob":    func() error { _, err := b.TriggerCronJob("staging", "shop", "api"); return err },
		"RerunJob":          func() error { _, err := b.RerunJob("staging", "shop", "api"); return err },
		"DeleteConfigMap":   func() error { return b.DeleteConfigMap("staging", "shop", "api") },
		"DeleteSecret":      func() error { return b.DeleteSecret("staging", "shop", "api") },
		"StartPodExec": func() error {
			_, err := b.StartPodExec(ExecRequest{ContextName: "staging", Namespace: "shop", PodName: "api"})
			return err
		},
		"CopyFileToPod": func() error {
			_, err := b.CopyFileToPod(CopyToPodRequest{ContextName: "staging", Namespace: "shop", PodName: "api", LocalPath: t.TempDir(), RemotePath: "/tmp"})
			return err
		},
		"CopyFileFromPod": func() error {
			_, err := b.CopyFileFromPod(CopyFromPodRequest{ContextName: "staging", Namespace: "shop", PodName: "api", LocalPath: t.TempDir(), RemotePath: "/tmp"})
			return err
		},
		"ListPodFiles": func() error {
			_, err := b.ListPodFiles(ListPodFilesRequest{ContextName: "staging", Namespace: "shop", PodName: "api", ContainerName: "app", Path: "/tmp"})
			return err
		},
		"GetLogWindow": func() error {
			_, err := b.GetLogWindow(LogWindowRequest{ContextName: "staging", Namespace: "shop", PodName: "api", MaxLines: 1})
			return err
		},
		"GetContainerDetails": func() error { _, err := b.GetContainerDetails("staging", "shop", "api"); return err },
		"GetJobLatestPod":     func() error { _, err := b.GetJobLatestPod("staging", "Job", "shop", "api"); return err },
		"GetResourceYAML":     func() error { _, err := b.GetResourceYAML("staging", "Secret", "shop", "api"); return err },
		"GetResourceMetadata": func() error { _, err := b.GetResourceMetadata("staging", "Pod", "shop", "api"); return err },
		"GetResourceEvents":   func() error { _, err := b.GetResourceEvents("staging", "Pod", "shop", "api"); return err },
		"GetConfigMapData":    func() error { _, err := b.GetConfigMapData("staging", "shop", "api"); return err },
		"GetSecretData":       func() error { _, err := b.GetSecretData("staging", "shop", "api"); return err },
	} {
		var appErr *AppError
		if err := mutate(); !errors.As(err, &appErr) || appErr.Code != ErrCodeInvalidRequest {
			t.Errorf("%s: expected an INVALID_REQUEST AppError, got %v", name, err)
		}
	}
	for _, api := range []*fakeAPI{staging, prod} {
		api.mu.Lock()
		for _, r := range api.requests {
			if strings.Contains(r.Path, "/namespaces/shop/") {
				t.Errorf("a refused mutation reached a cluster: %s %s", r.Method, r.Path)
			}
		}
		api.mu.Unlock()
	}
	if err := b.DeletePod("prod", "shop", "api", nil); err != nil {
		t.Errorf("a mutation for the active context must work: %v", err)
	}
}

func TestGetResourceYAML_ReturnsLiveManifest(t *testing.T) {
	for kind, want := range map[string]string{
		"pod": "kind: Pod", "deployment": "kind: Deployment", "statefulset": "kind: StatefulSet",
		"job": "kind: Job", "cronjob": "kind: CronJob",
	} {
		t.Run(kind, func(t *testing.T) {
			api := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
				canonical, _ := canonicalKind(kind)
				gvk := ""
				for candidate := range scheme.Scheme.AllKnownTypes() {
					if candidate.Kind == canonical && candidate.Version == "v1" {
						gvk = candidate.GroupVersion().String()
					}
				}
				fmt.Fprintf(w, `{"kind":%q,"apiVersion":%q,"metadata":{"name":"x","namespace":"shop","labels":{"team":"payments"},"managedFields":[{"manager":"kubectl"}]}}`, canonical, gvk)
			})
			b := newBridgeFor(t, apiContext{"a", api})
			got, err := b.GetResourceYAML("a", kind, "shop", "x")
			if err != nil {
				t.Fatal(err)
			}
			for _, fragment := range []string{want, "apiVersion: ", "team: payments"} {
				if !strings.Contains(got, fragment) {
					t.Errorf("expected %q in manifest:\n%s", fragment, got)
				}
			}
			if strings.Contains(got, "managedFields") {
				t.Error("managedFields should be stripped")
			}
		})
	}
}

func TestGetResourceMetadata_ReturnsRealSelector(t *testing.T) {
	api := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"kind":"Deployment","apiVersion":"apps/v1","metadata":{"name":"api","labels":{"team":"payments"}},"spec":{"selector":{"matchLabels":{"run":"checkout"}}}}`)
	})
	b := newBridgeFor(t, apiContext{"a", api})
	got, err := b.GetResourceMetadata("a", "Deployment", "shop", "api")
	if err != nil {
		t.Fatal(err)
	}
	if got.Selector != "run=checkout" || got.Labels["team"] != "payments" || got.Annotations == nil {
		t.Errorf("unexpected metadata: %+v", got)
	}
}

func TestGetResourceEvents_FiltersAndSortsNewestFirst(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	event := func(reason string, age time.Duration) string {
		return fmt.Sprintf(`{"metadata":{"name":%q},"type":"Warning","reason":%q,"message":"m","count":3,"lastTimestamp":%q,"source":{"component":"kubelet"}}`,
			reason, reason, metav1.NewTime(now.Add(-age)).Format(time.RFC3339))
	}
	api := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"kind":"EventList","apiVersion":"v1","items":[%s,%s]}`, event("Older", time.Hour), event("Newer", time.Minute))
	})
	b := newBridgeFor(t, apiContext{"a", api})

	got, err := b.GetResourceEvents("a", "pods", "shop", "api-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Reason != "Newer" || got[0].Count != 3 || got[0].Source != "kubelet" {
		t.Fatalf("unexpected events: %+v", got)
	}
	req := api.find(http.MethodGet, "/api/v1/namespaces/shop/events")
	if req == nil || !strings.Contains(req.Query, "involvedObject.name%3Dapi-1") || !strings.Contains(req.Query, "involvedObject.kind%3DPod") {
		t.Errorf("expected events filtered to the pod, got %+v", req)
	}
}

func TestRerunJob_NewJobShowsUpAtOnce(t *testing.T) {
	job := `{"kind":"Job","apiVersion":"batch/v1","metadata":{"name":"backup","namespace":"shop"},"spec":{"template":{"spec":{"containers":[]}}}}`
	api := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/jobs") && r.Method == http.MethodGet {
			io.WriteString(w, `{"kind":"JobList","apiVersion":"batch/v1","items":[`+job+`]}`)
			return
		}
		io.WriteString(w, job)
	})
	b := newBridgeFor(t, apiContext{"a", api})
	_, _ = b.GetJobs("shop")
	created, err := b.RerunJob("a", "shop", "backup")
	if err != nil || created == nil {
		t.Fatalf("rerun failed: %v", err)
	}
	_, _ = b.GetJobs("shop")
	if n := api.count(http.MethodGet, "/apis/batch/v1/namespaces/shop/jobs"); n != 2 {
		t.Fatalf("expected a live read after starting a job, got %d list calls", n)
	}
}

func TestRestartPod_ExplainsMissingController(t *testing.T) {
	api := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"kind":"Pod","apiVersion":"v1","metadata":{"name":"solo","namespace":"shop"}}`)
	})
	err := newBridgeFor(t, apiContext{"a", api}).RestartPod("a", "shop", "solo")
	var appErr *AppError
	if !errors.As(err, &appErr) || appErr.Code != ErrCodeInvalidRequest || !strings.Contains(appErr.Message, "no controller") {
		t.Fatalf("expected an explanation, got %v", err)
	}
}

func waitForPods(t *testing.T, b *KubeBridge) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for _, ok := b.informerManager.ListPods(""); !ok; _, ok = b.informerManager.ListPods("") {
		if time.Now().After(deadline) {
			t.Fatal("informer did not sync")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestGetPods_AnswersWatchEventsWithoutListingAgain(t *testing.T) {
	api := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"kind":"PodList","apiVersion":"v1","items":[]}`)
	})
	b := newBridgeFor(t, apiContext{"a", api})
	list := "/api/v1/namespaces/shop/pods"

	if _, err := b.GetPods("shop", true); err != nil {
		t.Fatal(err)
	}
	if n := api.count(http.MethodGet, list); n != 1 {
		t.Fatalf("expected a live list while there is no watched copy, got %d list calls", n)
	}

	b.informerManager = kube.NewInformerManager(fake.NewSimpleClientset(&corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "shop"},
	}), "a", nil)
	b.informerManager.Start()
	waitForPods(t, b)
	pods, err := b.GetPods("shop", true)
	if err != nil || len(pods) != 1 || pods[0].Name != "web" {
		t.Fatalf("expected the watched pod, got %+v (%v)", pods, err)
	}
	if n := api.count(http.MethodGet, list); n != 1 {
		t.Fatalf("expected no new list call, got %d", n)
	}
	if _, err := b.GetPods("shop", false); err != nil {
		t.Fatal(err)
	}
	if n := api.count(http.MethodGet, list); n != 2 {
		t.Fatalf("expected a user refresh to list live, got %d list calls", n)
	}
}

// A log window that is still open after a switch asks for the cluster it was opened on.
func TestStartLogStream_RefusesOtherContext(t *testing.T) {
	logs := func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "hello\n") }
	staging, prod := newFakeAPI(t, logs), newFakeAPI(t, logs)
	b := newBridgeFor(t, apiContext{"staging", staging}, apiContext{"prod", prod})
	if err := b.SwitchContext("prod"); err != nil {
		t.Fatal(err)
	}
	const path = "/api/v1/namespaces/shop/pods/postgres-0/log"
	req := LogStreamRequest{ContextName: "staging", Namespace: "shop", PodName: "postgres-0", ContainerName: "db"}

	var appErr *AppError
	if _, err := b.StartLogStream(req); !errors.As(err, &appErr) || appErr.Code != ErrCodeInvalidRequest {
		t.Errorf("expected an INVALID_REQUEST AppError, got %v", err)
	}
	if staging.count(http.MethodGet, path)+prod.count(http.MethodGet, path) != 0 {
		t.Error("a refused request reached a cluster")
	}

	req.ContextName = "prod"
	if _, err := b.StartLogStream(req); err != nil || prod.count(http.MethodGet, path) != 1 {
		t.Errorf("logs of the active context must open: %v", err)
	}
}

// With a request timeout, every watch is cut off when it runs out and a slow first list never ends.
func TestInformers_UseClientWithoutTimeout(t *testing.T) {
	api := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	b := newBridgeFor(t, apiContext{"a", api}, apiContext{"b", api})
	check := func(when string) {
		t.Helper()
		streaming, err := b.clientManager.GetStreamingClientset()
		if err != nil {
			t.Fatal(err)
		}
		if timeout := streaming.CoreV1().RESTClient().(*rest.RESTClient).Client.Timeout; timeout != 0 {
			t.Errorf("%s: streaming client has a timeout of %v", when, timeout)
		}
		used := reflect.ValueOf(b.informerManager).Elem().FieldByName("clientset").Elem().Pointer()
		if used != reflect.ValueOf(streaming).Pointer() {
			t.Errorf("%s: the informers do not use the streaming client", when)
		}
	}
	check("at startup")
	if err := b.SwitchContext("b"); err != nil {
		t.Fatal(err)
	}
	check("after a switch")
	b.informerManager.Stop() // ends the requests the server is holding
}

// Someone with access to one namespace gets live pods for it at startup and after each switch.
func TestWatch_FollowsTheNamespaceOnScreen(t *testing.T) {
	restricted := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case !strings.Contains(r.URL.Path, "/namespaces/team-"):
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Forbidden","code":403}`)
		case q.Get("sendInitialEvents") != "": // the newer way to list, which not every server has
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"BadRequest","code":400}`)
		case q.Get("watch") != "":
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		default:
			io.WriteString(w, `{"kind":"List","apiVersion":"v1","metadata":{"resourceVersion":"1"},"items":[]}`)
		}
	})
	b := newBridgeFor(t, apiContext{"a", restricted}, apiContext{"b", restricted})
	store := settings.NewStoreAt(filepath.Join(t.TempDir(), "settings.json"))
	for _, last := range [][2]string{{"b", "team-3"}, {"a", "team-1"}} {
		if err := store.SetLastNamespace(last[0], last[1]); err != nil {
			t.Fatal(err)
		}
	}
	b.SetSettingsStore(store)
	waitFor := func(when, namespace string) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			if _, ok := b.informerManager.ListPods(namespace); ok {
				return
			}
		}
		t.Fatalf("%s: %s is not watched", when, namespace)
	}

	if _, err := b.GetInitialState(); err != nil {
		t.Fatal(err)
	}
	waitFor("at startup", "team-1")
	if err := b.SetNamespace("team-2"); err != nil {
		t.Fatal(err)
	}
	waitFor("after choosing a namespace", "team-2")
	if err := b.SwitchContext("b"); err != nil {
		t.Fatal(err)
	}
	waitFor("after a switch", "team-3")
}

func TestGetClusterOverview_CountsOnlyFailingPodsAsFailed(t *testing.T) {
	const pods = `{"kind":"PodList","apiVersion":"v1","items":[
{"metadata":{"name":"running"},"status":{"phase":"Running"}},
{"metadata":{"name":"finished"},"status":{"phase":"Succeeded"}},
{"metadata":{"name":"stopping","deletionTimestamp":"2026-01-01T00:00:00Z"},"status":{"phase":"Running"}},
{"metadata":{"name":"starting"},"status":{"phase":"Pending","containerStatuses":[{"state":{"waiting":{"reason":"PodInitializing"}}}]}},
{"metadata":{"name":"init-starting"},"status":{"phase":"Pending","initContainerStatuses":[{"state":{"waiting":{"reason":"ContainerCreating"}}}]}},
{"metadata":{"name":"init-crashing"},"status":{"phase":"Pending","initContainerStatuses":[{"state":{"waiting":{"reason":"CrashLoopBackOff"}}}]}},
{"metadata":{"name":"no-image"},"status":{"phase":"Pending","containerStatuses":[{"state":{"waiting":{"reason":"ImagePullBackOff"}}}]}}]}`
	api := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/pods") {
			io.WriteString(w, pods)
			return
		}
		t.Errorf("unexpected request for %s", r.URL.Path)
	})
	b := newBridgeFor(t, apiContext{"a", api})
	check := func(source string, wantLists int) {
		t.Helper()
		got, err := b.GetClusterOverview()
		if err != nil {
			t.Fatal(err)
		}
		if got.PodCount != 7 || got.RunningPods != 1 || got.PendingPods != 2 || got.FailedPods != 2 {
			t.Errorf("%s: got %+v, want 7 pods: 1 running, 2 pending and 2 failed", source, got)
		}
		if n := api.count(http.MethodGet, "/api/v1/pods"); n != wantLists {
			t.Errorf("%s: got %d list calls, want %d", source, n, wantLists)
		}
	}
	check("before there is a watched copy", 1)

	var list corev1.PodList
	if err := json.Unmarshal([]byte(pods), &list); err != nil {
		t.Fatal(err)
	}
	b.informerManager = kube.NewInformerManager(fake.NewSimpleClientset(&list), "a", nil)
	b.informerManager.Start()
	waitForPods(t, b)
	check("from the watched copy", 1)
}

func TestGetLogWindow_ReadsTheRunBeforeTheRestart(t *testing.T) {
	const pod = `{"kind":"Pod","apiVersion":"v1","metadata":{"name":"api","namespace":"shop","creationTimestamp":"2026-01-01T09:00:00Z"},
		"spec":{"containers":[{"name":"app"}]},"status":{"containerStatuses":[{"name":"app","restartCount":1,
		"state":{"running":{"startedAt":"2026-01-01T10:00:00Z"}},
		"lastState":{"terminated":{"exitCode":137,"reason":"OOMKilled","startedAt":"2026-01-01T09:00:00Z","finishedAt":"2026-01-01T09:59:59Z"}}}]}}`
	api := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case !strings.HasSuffix(r.URL.Path, "/log"):
			io.WriteString(w, pod)
		case r.URL.Query().Get("previous") == "true":
			io.WriteString(w, "2026-01-01T09:59:58Z out of memory\n")
		default:
			io.WriteString(w, "2026-01-01T10:00:01Z started\n")
		}
	})
	b := newBridgeFor(t, apiContext{"prod", api})
	window, err := b.GetLogWindow(LogWindowRequest{
		ContextName: "prod", Namespace: "shop", PodName: "api", MaxLines: 10,
		At: time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC), Around: time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(window.Lines) != 2 || window.Lines[0].Line != "out of memory" || window.Lines[1].Timestamp != "2026-01-01T10:00:01Z" || window.Lines[1].ContainerName != "app" {
		t.Errorf("got %+v", window)
	}
	details, err := b.GetContainerDetails("prod", "shop", "api")
	if err != nil {
		t.Fatal(err)
	}
	if last := details[0].LastTermination; last == nil || last.Reason != "OOMKilled" || last.ExitCode != 137 || last.FinishedAt == nil {
		t.Errorf("last run: %+v", last)
	}
}
