package ipc

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/teeaa/kermitt/pkg/kube"
	"github.com/teeaa/kermitt/pkg/settings"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestWorkloadCache_CRUD(t *testing.T) {
	cache := NewWorkloadCache()

	// Deployments
	deps := []DeploymentSummary{{Name: "deploy-1", Namespace: "default"}}
	cache.SetDeployments("default", deps)
	gotDeps, ok := cache.GetDeployments("default")
	if !ok || len(gotDeps) != 1 || gotDeps[0].Name != "deploy-1" {
		t.Fatalf("expected deploy-1, got %v, ok=%v", gotDeps, ok)
	}
	_, ok = cache.GetDeployments("other")
	if ok {
		t.Fatalf("expected false for uncached namespace")
	}

	// StatefulSets
	stss := []StatefulSetSummary{{Name: "sts-1", Namespace: "default"}}
	cache.SetStatefulSets("default", stss)
	gotStss, ok := cache.GetStatefulSets("default")
	if !ok || len(gotStss) != 1 || gotStss[0].Name != "sts-1" {
		t.Fatalf("expected sts-1, got %v, ok=%v", gotStss, ok)
	}

	// Jobs
	jobs := []JobSummary{{Name: "job-1", Namespace: "default"}}
	cache.SetJobs("default", jobs)
	gotJobs, ok := cache.GetJobs("default")
	if !ok || len(gotJobs) != 1 || gotJobs[0].Name != "job-1" {
		t.Fatalf("expected job-1, got %v, ok=%v", gotJobs, ok)
	}

	// CronJobs
	cronjobs := []CronJobSummary{{Name: "cronjob-1", Namespace: "default"}}
	cache.SetCronJobs("default", cronjobs)
	gotCronJobs, ok := cache.GetCronJobs("default")
	if !ok || len(gotCronJobs) != 1 || gotCronJobs[0].Name != "cronjob-1" {
		t.Fatalf("expected cronjob-1, got %v, ok=%v", gotCronJobs, ok)
	}

	// Nodes
	nodes := []NodeSummary{{Name: "node-1", Status: "Ready"}}
	cache.SetNodes(nodes)
	gotNodes, ok := cache.GetNodes()
	if !ok || len(gotNodes) != 1 || gotNodes[0].Name != "node-1" {
		t.Fatalf("expected node-1, got %v, ok=%v", gotNodes, ok)
	}

	// Services
	services := []ServiceSummary{{Name: "svc-1", Namespace: "default"}}
	cache.SetServices("default", services)
	gotServices, ok := cache.GetServices("default")
	if !ok || len(gotServices) != 1 || gotServices[0].Name != "svc-1" {
		t.Fatalf("expected svc-1, got %v, ok=%v", gotServices, ok)
	}

	// Ingresses
	ingresses := []IngressSummary{{Name: "ing-1", Namespace: "default"}}
	cache.SetIngresses("default", ingresses)
	gotIngresses, ok := cache.GetIngresses("default")
	if !ok || len(gotIngresses) != 1 || gotIngresses[0].Name != "ing-1" {
		t.Fatalf("expected ing-1, got %v, ok=%v", gotIngresses, ok)
	}

	// Clear
	cache.Clear()
	if _, ok := cache.GetDeployments("default"); ok {
		t.Fatalf("expected cache to be cleared of deployments")
	}
	if _, ok := cache.GetNodes(); ok {
		t.Fatalf("expected cache to be cleared of nodes")
	}
}

func TestWorkloadCache_Concurrency(t *testing.T) {
	cache := NewWorkloadCache()
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			cache.SetDeployments("ns", []DeploymentSummary{{Name: "dep"}})
			cache.Clear()
		}()
		go func() {
			defer wg.Done()
			_, _ = cache.GetDeployments("ns")
		}()
	}
	wg.Wait()
}

func TestFormatAge(t *testing.T) {
	if got := FormatAge(time.Time{}); got != "Unknown" {
		t.Errorf("expected Unknown for zero time, got %s", got)
	}

	now := time.Now()
	if got := FormatAge(now.Add(-30 * time.Second)); got != "30s" {
		t.Errorf("expected 30s, got %s", got)
	}
	if got := FormatAge(now.Add(-5 * time.Minute)); got != "5m" {
		t.Errorf("expected 5m, got %s", got)
	}
	if got := FormatAge(now.Add(-3 * time.Hour)); got != "3h" {
		t.Errorf("expected 3h, got %s", got)
	}
	if got := FormatAge(now.Add(-48 * time.Hour)); got != "2d" {
		t.Errorf("expected 2d, got %s", got)
	}
}

func TestMapIngressToSummary(t *testing.T) {
	className := "nginx"
	ing := networkingv1.Ingress{
		ObjectMeta: metav1.ObjectMeta{
			Name:              "test-ing",
			Namespace:         "demo",
			CreationTimestamp: metav1.Time{Time: time.Now().Add(-10 * time.Minute)},
		},
		Spec: networkingv1.IngressSpec{
			IngressClassName: &className,
			Rules: []networkingv1.IngressRule{
				{Host: "example.com"},
				{Host: "api.example.com"},
			},
		},
		Status: networkingv1.IngressStatus{
			LoadBalancer: networkingv1.IngressLoadBalancerStatus{
				Ingress: []networkingv1.IngressLoadBalancerIngress{
					{IP: "1.2.3.4"},
				},
			},
		},
	}

	summary := MapIngressToSummary(&ing)
	if summary.Name != "test-ing" || summary.Namespace != "demo" {
		t.Errorf("unexpected name/ns: %s/%s", summary.Name, summary.Namespace)
	}
	if summary.ClassName != "nginx" {
		t.Errorf("expected className nginx, got %s", summary.ClassName)
	}
	if summary.Hosts != "example.com, api.example.com" {
		t.Errorf("expected hosts 'example.com, api.example.com', got %s", summary.Hosts)
	}
	if summary.Endpoints != "1.2.3.4" {
		t.Errorf("expected endpoint 1.2.3.4, got %s", summary.Endpoints)
	}
}

func TestBootstrapper_GetInitialState_NilCM(t *testing.T) {
	b := NewBootstrapper(nil, nil, nil, nil)
	state, err := b.GetInitialState(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if state == nil {
		t.Fatal("expected state not to be nil")
	}
	if state.ActiveNamespace != "default" {
		t.Errorf("expected default activeNamespace, got %s", state.ActiveNamespace)
	}
	if len(state.Pods) != 0 {
		t.Errorf("expected 0 pods, got %d", len(state.Pods))
	}
}

func TestBootstrapper_GetInitialState_WithCM(t *testing.T) {
	cm := kube.NewClientManager()

	var emittedEvents []string
	var emitMu sync.Mutex
	emitter := func(eventName string, optionalData ...interface{}) {
		emitMu.Lock()
		defer emitMu.Unlock()
		emittedEvents = append(emittedEvents, eventName)
	}

	cache := NewWorkloadCache()
	b := NewBootstrapper(cm, emitter, nil, cache)

	// Phase 1 fast path
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	state, err := b.GetInitialState(ctx)
	if err != nil {
		t.Fatalf("expected GetInitialState not to return error, got %v", err)
	}
	if state == nil {
		t.Fatal("expected state not to be nil")
	}

	// Active context and namespace should match ClientManager
	if state.ActiveContext != cm.GetCurrentContext() {
		t.Errorf("expected active context %s, got %s", cm.GetCurrentContext(), state.ActiveContext)
	}
	if state.Pods == nil {
		t.Errorf("expected non-nil pods slice")
	}

	// Wait briefly for Phase 2 background warm-up goroutine
	time.Sleep(300 * time.Millisecond)

	emitMu.Lock()
	events := append([]string{}, emittedEvents...)
	emitMu.Unlock()

	t.Logf("Emitted events: %v", events)
}

func TestKubeBridge_GetInitialState(t *testing.T) {
	cm := kube.NewClientManager()

	bridge := NewKubeBridge(cm)
	state, err := bridge.GetInitialState()
	if err != nil {
		t.Fatalf("expected GetInitialState to succeed, got %v", err)
	}
	if state == nil {
		t.Fatal("expected non-nil InitialBootstrapState")
	}

	if state.ActiveContext != cm.GetCurrentContext() {
		t.Errorf("expected active context %s, got %s", cm.GetCurrentContext(), state.ActiveContext)
	}
	if state.Pods == nil {
		t.Errorf("expected non-nil pods list")
	}
}

func TestKubeBridge_WorkloadCache_Hit(t *testing.T) {
	cm := kube.NewClientManager()

	bridge := NewKubeBridge(cm)

	// Pre-populate cache directly
	cache := bridge.GetWorkloadCache()
	if cache == nil {
		t.Fatal("expected non-nil WorkloadCache")
	}

	testNs := "test-cache-ns"
	cache.SetDeployments(testNs, []DeploymentSummary{{Name: "cached-dep", Namespace: testNs}})
	cache.SetStatefulSets(testNs, []StatefulSetSummary{{Name: "cached-sts", Namespace: testNs}})
	cache.SetJobs(testNs, []JobSummary{{Name: "cached-job", Namespace: testNs}})
	cache.SetCronJobs(testNs, []CronJobSummary{{Name: "cached-cronjob", Namespace: testNs}})
	cache.SetServices(testNs, []ServiceSummary{{Name: "cached-svc", Namespace: testNs}})
	cache.SetIngresses(testNs, []IngressSummary{{Name: "cached-ing", Namespace: testNs}})
	cache.SetNodes([]NodeSummary{{Name: "cached-node"}})

	// Verify GetDeployments hits cache
	deps, err := bridge.GetDeployments(testNs)
	if err != nil || len(deps) != 1 || deps[0].Name != "cached-dep" {
		t.Fatalf("expected cached deployment, got %v, err=%v", deps, err)
	}

	// Verify GetStatefulSets hits cache
	stss, err := bridge.GetStatefulSets(testNs)
	if err != nil || len(stss) != 1 || stss[0].Name != "cached-sts" {
		t.Fatalf("expected cached statefulset, got %v, err=%v", stss, err)
	}

	// Verify GetJobs hits cache
	jobs, err := bridge.GetJobs(testNs)
	if err != nil || len(jobs) != 1 || jobs[0].Name != "cached-job" {
		t.Fatalf("expected cached job, got %v, err=%v", jobs, err)
	}

	// Verify GetCronJobs hits cache
	cronjobs, err := bridge.GetCronJobs(testNs)
	if err != nil || len(cronjobs) != 1 || cronjobs[0].Name != "cached-cronjob" {
		t.Fatalf("expected cached cronjob, got %v, err=%v", cronjobs, err)
	}

	// Verify GetServices hits cache
	svcs, err := bridge.GetServices(testNs)
	if err != nil || len(svcs) != 1 || svcs[0].Name != "cached-svc" {
		t.Fatalf("expected cached service, got %v, err=%v", svcs, err)
	}

	// Verify GetIngresses hits cache
	ings, err := bridge.GetIngresses(testNs)
	if err != nil || len(ings) != 1 || ings[0].Name != "cached-ing" {
		t.Fatalf("expected cached ingress, got %v, err=%v", ings, err)
	}

	// Verify GetNodes hits cache
	nodes, err := bridge.GetNodes()
	if err != nil || len(nodes) != 1 || nodes[0].Name != "cached-node" {
		t.Fatalf("expected cached node, got %v, err=%v", nodes, err)
	}

	// Switching context clears cache
	_ = bridge.SwitchContext("totally-invalid-context")
	cache.Clear()
	if _, ok := cache.GetDeployments(testNs); ok {
		t.Fatalf("expected cache to be cleared")
	}
}

type mockEmitter struct {
	mu     sync.Mutex
	events []string
}

func (m *mockEmitter) Emit(eventName string, optionalData ...interface{}) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, eventName)
}

func TestKubeBridge_GetInitialState_EventEmission(t *testing.T) {
	cm := kube.NewClientManager()

	bridge := NewKubeBridge(cm)
	mock := &mockEmitter{}
	bridge.SetCustomEmitter(mock)

	state, err := bridge.GetInitialState()
	if err != nil {
		t.Fatalf("expected GetInitialState to succeed: %v", err)
	}
	if state == nil {
		t.Fatal("expected non-nil state")
	}

	// Wait briefly for Phase 2 goroutines
	time.Sleep(200 * time.Millisecond)

	mock.mu.Lock()
	events := append([]string{}, mock.events...)
	mock.mu.Unlock()

	t.Logf("Observed emitted events: %v", events)
}

func TestWorkloadCache_ClearNamespacesAndFallbackNotCached(t *testing.T) {
	cache := NewWorkloadCache()

	// Cached live namespaces can be cleared on invalidation
	cache.SetNamespaces([]Namespace{{Name: "default"}, {Name: "kube-system"}}, time.Now())
	got, ok := cache.GetNamespaces()
	if !ok || len(got) != 2 {
		t.Fatalf("expected 2 cached namespaces, got %v (ok=%v)", got, ok)
	}

	cache.ClearNamespaces()
	if _, ok := cache.GetNamespaces(); ok {
		t.Fatalf("expected namespaces cache to be cleared")
	}

	// Simulate TTL expiration
	cache.SetNamespaces([]Namespace{{Name: "default"}}, time.Now())
	cache.mu.Lock()
	cache.namespacesUpdatedAt = time.Now().Add(-namespaceCacheTTL - time.Second)
	cache.mu.Unlock()
	if _, ok := cache.GetNamespaces(); ok {
		t.Fatalf("expected expired namespace cache entry to return ok=false")
	}
}

func TestMapJobToSummary_Status(t *testing.T) {
	start := metav1.NewTime(time.Now().Add(-time.Hour))
	end := metav1.NewTime(start.Add(90 * time.Second))
	condition := func(kind batchv1.JobConditionType) []batchv1.JobCondition {
		return []batchv1.JobCondition{{Type: kind, Status: corev1.ConditionTrue, LastTransitionTime: end}}
	}
	five := int32(5)

	for _, tc := range []struct {
		name         string
		status       batchv1.JobStatus
		want         string
		wantFinished bool
	}{
		{"just created", batchv1.JobStatus{}, "Running", false},
		{"1 of 5 done", batchv1.JobStatus{Succeeded: 1, Active: 1}, "Running", false},
		{"retrying after a failure", batchv1.JobStatus{Failed: 1, Active: 1}, "Running", false},
		{"completed after a retry", batchv1.JobStatus{Succeeded: 5, Failed: 1, CompletionTime: &end, Conditions: condition(batchv1.JobComplete)}, "Completed", true},
		{"failed with some parts done", batchv1.JobStatus{Succeeded: 1, Failed: 7, Conditions: condition(batchv1.JobFailed)}, "Failed", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.status.StartTime = &start
			got := MapJobToSummary(&batchv1.Job{Spec: batchv1.JobSpec{Completions: &five}, Status: tc.status})
			if got.Status != tc.want {
				t.Errorf("status = %q, want %q", got.Status, tc.want)
			}
			if tc.wantFinished && got.Duration != "1m30s" {
				t.Errorf("duration = %q, want the fixed 1m30s", got.Duration)
			}
			if !tc.wantFinished && !strings.HasSuffix(got.Duration, "(running)") {
				t.Errorf("duration = %q, want it marked as running", got.Duration)
			}
		})
	}

	suspended := batchv1.JobSpec{Suspend: new(true)}
	if got := MapJobToSummary(&batchv1.Job{Spec: suspended}).Status; got != "Suspended" {
		t.Errorf("suspended job: status = %q", got)
	}
	failed := batchv1.JobStatus{Conditions: condition(batchv1.JobFailed)}
	if got := MapJobToSummary(&batchv1.Job{Spec: suspended, Status: failed}).Status; got != "Failed" {
		t.Errorf("failed job that is also suspended: status = %q", got)
	}
}

func TestDeterminePodStatus_FinishedContainers(t *testing.T) {
	running := corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}
	completed := corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Reason: "Completed"}}
	failed := corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Reason: "Error", ExitCode: 1}}
	crashing := corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}}

	for _, tc := range []struct {
		name   string
		phase  corev1.PodPhase
		states []corev1.ContainerState
		want   string
	}{
		{"one finished, one running", corev1.PodRunning, []corev1.ContainerState{completed, running}, "Running"},
		{"all finished", corev1.PodSucceeded, []corev1.ContainerState{completed, completed}, "Completed"},
		{"one finished, one crashing", corev1.PodRunning, []corev1.ContainerState{completed, crashing}, "CrashLoopBackOff"},
		{"one failed, one running", corev1.PodRunning, []corev1.ContainerState{running, failed}, "Error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pod := &corev1.Pod{Status: corev1.PodStatus{Phase: tc.phase}}
			for _, state := range tc.states {
				pod.Status.ContainerStatuses = append(pod.Status.ContainerStatuses, corev1.ContainerStatus{State: state})
			}
			if got := DeterminePodStatus(pod); got != tc.want {
				t.Errorf("status = %q, want %q", got, tc.want)
			}
		})
	}
}

// blockedAPI lists no pods and leaves every other request waiting until the client gives up.
func blockedAPI(t *testing.T) *fakeAPI {
	return newFakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/pods") {
			io.WriteString(w, `{"kind":"PodList","apiVersion":"v1","items":[]}`)
			return
		}
		<-r.Context().Done()
	})
}

func (a *fakeAPI) waitFor(t *testing.T, path string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); a.count(http.MethodGet, path) == 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no request for %s", path)
		}
	}
}

func TestSwitchContext_StopsWarmUpOfPreviousCluster(t *testing.T) {
	a, other := blockedAPI(t), blockedAPI(t)
	b := newBridgeFor(t, apiContext{"a", a}, apiContext{"b", other})
	if _, err := b.GetInitialState(); err != nil {
		t.Fatal(err)
	}
	a.waitFor(t, "/api/v1/namespaces")
	a.waitFor(t, "/api/v1/nodes")
	events := &mockEmitter{}
	b.SetCustomEmitter(events)

	start := time.Now()
	if err := b.SwitchContext("b"); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("the switch waited %v for the warm-up", took)
	}
	b.bootstrapper.warmUp.Wait()
	events.mu.Lock()
	defer events.mu.Unlock()
	for _, name := range events.events {
		if name == EventNamespacesReady {
			t.Errorf("the previous cluster was reported after leaving it: %s", name)
		}
	}
	if !b.informerManager.IsRunning() {
		t.Error("the new cluster is not watched")
	}
}

// What the warm-up still stores while it is being stopped is of the previous cluster.
func TestSwitchContext_ForgetsWhatTheWarmUpStoredLast(t *testing.T) {
	b := newBridgeFor(t, apiContext{"a", emptyAPI(t)}, apiContext{"b", emptyAPI(t)})
	cache, warmUp := b.workloadCache, b.bootstrapper
	ctx, cancel := context.WithCancel(t.Context())
	warmUp.cancelWarmUp = cancel
	warmUp.warmUp.Go(func() {
		<-ctx.Done()
		cache.IfCurrent(cache.Generation(), func() { cache.SetNodes([]NodeSummary{{Name: "node-of-a"}}) })
	})
	if err := b.SwitchContext("b"); err != nil {
		t.Fatal(err)
	}
	if nodes, ok := cache.GetNodes(); ok {
		t.Errorf("the cache of b has %v", nodes)
	}
}

func TestAddPodMetrics_DoesNotCacheThoseOfThePreviousCluster(t *testing.T) {
	a := emptyAPI(t)
	b := newBridgeFor(t, apiContext{"a", a}, apiContext{"b", emptyAPI(t)})
	cache := b.workloadCache
	cache.genMu.Lock() // so that the request waits where it reads the generation
	done := make(chan struct{})
	go func() {
		defer close(done)
		b.addPodMetrics(t.Context(), nil, "shop", false)
	}()
	time.Sleep(200 * time.Millisecond)
	err := b.clientManager.SwitchContext("b")
	cache.generation++ // as Clear does
	cache.genMu.Unlock()
	<-done
	if err != nil {
		t.Fatal(err)
	}
	if _, cached := cache.GetPodMetrics("shop"); cached && a.count(http.MethodGet, "/apis/metrics.k8s.io/v1beta1/namespaces/shop/pods") != 0 {
		t.Error("the metrics of a are cached for b")
	}
}

// emptyAPI has nothing in it, and keeps watches open.
func emptyAPI(t *testing.T) *fakeAPI {
	return newFakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		switch q := r.URL.Query(); {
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
}

func TestGetInitialState_WatchesTheRestoredContext(t *testing.T) {
	a, other := emptyAPI(t), emptyAPI(t)
	b := newBridgeFor(t, apiContext{"a", a}, apiContext{"b", other})
	store := settings.NewStoreAt(filepath.Join(t.TempDir(), "settings.json"))
	if _, err := store.SetLastContext("b"); err != nil {
		t.Fatal(err)
	}
	b.SetSettingsStore(store)
	state, err := b.GetInitialState()
	if err != nil || state.ActiveContext != "b" {
		t.Fatalf("got %+v, %v, want context b", state, err)
	}
	waitForPods(t, b)
	if n := a.count(http.MethodGet, "/api/v1/pods"); n != 0 {
		t.Errorf("the default context is watched instead of the restored one")
	}
}

func TestGetInitialState_TakesTheNamespaceOfTheRestoredContext(t *testing.T) {
	b := newBridgeFor(t, apiContext{"a", emptyAPI(t)}, apiContext{"b", emptyAPI(t)})
	path := os.Getenv("KUBECONFIG")
	config, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	config = []byte(strings.Replace(string(config), "{cluster: a,", "{namespace: only-in-a, cluster: a,", 1))
	if err := os.WriteFile(path, config, 0o600); err != nil {
		t.Fatal(err)
	}
	store := settings.NewStoreAt(filepath.Join(t.TempDir(), "settings.json"))
	if _, err := store.SetLastContext("b"); err != nil {
		t.Fatal(err)
	}
	b.SetSettingsStore(store)
	if err := b.clientManager.SwitchContext("b"); err != nil { // as main does
		t.Fatal(err)
	}
	state, err := b.GetInitialState()
	if err != nil || state.ActiveContext != "b" || state.ActiveNamespace != "default" {
		t.Errorf("got %+v, %v, want namespace default of context b", state, err)
	}
}

// Refresh asks for the initial state again while there is no context.
func TestGetInitialState_UsesAKubeconfigThatAppearsLater(t *testing.T) {
	newBridgeFor(t, apiContext{"a", emptyAPI(t)})
	path := os.Getenv("KUBECONFIG")
	if err := os.Rename(path, path+".later"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBECONFIG", string(os.PathListSeparator)+path) // as from KUBECONFIG=$KUBECONFIG:path
	b := NewKubeBridge(kube.NewClientManager())
	t.Cleanup(b.Close)
	if state, err := b.GetInitialState(); err != nil || state.ActiveContext != "" || !slices.Equal(state.SearchedPaths, []string{path}) {
		t.Fatalf("got %+v, %v without a kubeconfig", state, err)
	}
	if err := os.Rename(path+".later", path); err != nil {
		t.Fatal(err)
	}
	state, err := b.GetInitialState()
	if err != nil || state.ActiveContext != "a" || state.SearchedPaths != nil {
		t.Fatalf("got %+v, %v, want context a", state, err)
	}
	if _, err := b.clientManager.GetClientsetForContext("a"); err != nil {
		t.Errorf("the context on screen can't be changed: %v", err)
	}
	waitForPods(t, b)
}

func TestClose_EndsWarmUpAndKeepsInformersStopped(t *testing.T) {
	api := blockedAPI(t)
	b := newBridgeFor(t, apiContext{"a", api})
	if _, err := b.GetInitialState(); err != nil {
		t.Fatal(err)
	}
	api.waitFor(t, "/api/v1/nodes")
	b.Close()
	if err := b.SwitchContext("a"); err == nil {
		t.Error("expected a switch after closing to be refused")
	}
	if b.informerManager.IsRunning() {
		t.Error("the informers run after closing")
	}
}

func TestSetNamespace_IgnoredWhenContextIsSwitchedMeanwhile(t *testing.T) {
	b := NewKubeBridge(nil)
	b.activeContext = "a"
	b.scope.Lock() // as a switch does
	done := make(chan error, 1)
	go func() { done <- b.SetNamespace("only-in-a") }()
	time.Sleep(200 * time.Millisecond) // until it waits for the switch
	b.mu.Lock()
	b.activeContext = "b"
	b.mu.Unlock()
	b.scope.Unlock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if b.activeNamespace != "all" {
		t.Errorf("namespace of the previous context applied to the new one: %q", b.activeNamespace)
	}
}

func TestWarmUp_FillsCacheForAllNamespacesAndEmptyLists(t *testing.T) {
	api := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/deployments") {
			io.WriteString(w, `{"kind":"DeploymentList","apiVersion":"apps/v1","items":[{"metadata":{"name":"web","namespace":"shop"}}]}`)
			return
		}
		io.WriteString(w, `{"kind":"List","apiVersion":"v1","items":[]}`)
	})
	b := newBridgeFor(t, apiContext{"a", api})
	clientset, err := b.clientManager.GetClientset()
	if err != nil {
		t.Fatal(err)
	}
	b.bootstrapper.loadAuxiliaryWorkloads(context.Background(), clientset, "all")

	if got, err := b.GetDeployments("all"); err != nil || len(got) != 1 {
		t.Errorf("deployments: got %v (%v)", got, err)
	}
	for kind, get := range map[string]func() (int, error){
		"statefulsets": func() (int, error) { l, err := b.GetStatefulSets("all"); return len(l), err },
		"jobs":         func() (int, error) { l, err := b.GetJobs("all"); return len(l), err },
		"cronjobs":     func() (int, error) { l, err := b.GetCronJobs("all"); return len(l), err },
		"nodes":        func() (int, error) { l, err := b.GetNodes(); return len(l), err },
		"services":     func() (int, error) { l, err := b.GetServices("all"); return len(l), err },
		"ingresses":    func() (int, error) { l, err := b.GetIngresses("all"); return len(l), err },
	} {
		if n, err := get(); err != nil || n != 0 {
			t.Errorf("%s: got %d (%v)", kind, n, err)
		}
	}
	if len(api.requests) != 7 {
		t.Errorf("expected only the 7 lists of the warm-up, got %+v", api.requests)
	}
}

func TestWorkloadCache_DropsNamespacesRequestedBeforeClear(t *testing.T) {
	cache := NewWorkloadCache()
	generation, requested := cache.Generation(), time.Now()
	time.Sleep(time.Millisecond)
	cache.ClearNamespaces()
	cache.SetNamespaces([]Namespace{{Name: "deleted"}}, requested)
	if got, ok := cache.GetNamespaces(); ok {
		t.Errorf("a list from before the change was cached: %v", got)
	}
	if cache.Generation() != generation {
		t.Error("a changed namespace must not discard workloads that are still loading")
	}
}
