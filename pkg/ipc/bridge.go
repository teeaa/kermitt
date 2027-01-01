package ipc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/teeaa/kermitt/pkg/kube"
	"github.com/teeaa/kermitt/pkg/logger"
	"github.com/teeaa/kermitt/pkg/settings"
	"github.com/teeaa/wails-shared/dialogs"
	"github.com/teeaa/wails-shared/files"
	"github.com/wailsapp/wails/v3/pkg/application"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// KubeBridge connects the interface to Kubernetes via client-go.
type KubeBridge struct {
	ctx    context.Context // ends with Close
	cancel context.CancelFunc

	// scope is held while the context or namespace changes, so that all parts agree on them. It is taken
	// before mu, and events are sent while holding it: what gets them must not change the scope itself.
	scope sync.Mutex

	mu              sync.RWMutex
	clientManager   *kube.ClientManager
	logManager      *kube.LogStreamManager
	execManager     *kube.ExecSessionManager
	informerManager *kube.InformerManager
	bootstrapper    *Bootstrapper
	workloadCache   *WorkloadCache
	settingsStore   *settings.Store
	activeContext   string
	activeNamespace string
	emitter         EventEmitter
	streamSequence  uint64
	logBatcher      *logBatcher
	forwards        portForwards
}

// Compile-time interface verification.
var _ KubeBridgeContract = (*KubeBridge)(nil)

// NewKubeBridge initializes a new KubeBridge backed by the live ClientManager.
func NewKubeBridge(cm *kube.ClientManager, emitter ...EventEmitter) *KubeBridge {
	var em EventEmitter = NoopEventEmitter{}
	if len(emitter) > 0 && emitter[0] != nil {
		em = emitter[0]
	}

	activeCtx := ""
	if cm != nil {
		activeCtx = cm.GetCurrentContext()
	}

	cache := NewWorkloadCache()

	ctx, cancel := context.WithCancel(context.Background())
	b := &KubeBridge{
		ctx:             ctx,
		cancel:          cancel,
		clientManager:   cm,
		logManager:      kube.NewLogStreamManager(),
		execManager:     kube.NewExecSessionManager(),
		workloadCache:   cache,
		activeContext:   activeCtx,
		activeNamespace: "all",
		emitter:         em,
	}
	b.logBatcher = &logBatcher{send: func(lines []LogPayload) { b.emit(EventLogStreamData, lines) }}

	var cs kubernetes.Interface
	if cm != nil {
		if c, err := cm.GetStreamingClientsetForContext(activeCtx); err == nil {
			cs = c
		}
	}
	b.informerManager = kube.NewInformerManager(cs, activeCtx, func(eventName string, optionalData ...interface{}) {
		if b.workloadCache != nil {
			if eventName == EventClusterRefresh {
				b.workloadCache.ClearNamespaces()
			} else if eventName == EventResourceChanged && len(optionalData) > 0 {
				if ev, ok := optionalData[0].(ResourceChangeEvent); ok && ev.ResourceType == "namespace" {
					b.workloadCache.ClearNamespaces()
				}
			}
		}
		if eventName == EventClusterRefresh {
			b.emit(eventName, RefreshFromWatch)
			return
		}
		b.emit(eventName, optionalData...)
	})
	b.bootstrapper = NewBootstrapper(cm, func(eventName string, optionalData ...interface{}) {
		b.emit(eventName, optionalData...)
	}, b.informerManager, cache)

	if cm != nil && cm.AuthGate() != nil {
		cm.AuthGate().SetCallbacks(
			func(paused bool) {
				if b.informerManager == nil {
					return
				}
				if paused {
					slog.Info("[AUTH] Pausing background cluster informers")
					b.informerManager.Pause()
				} else {
					slog.Info("[AUTH] Resuming background cluster informers")
					b.informerManager.Resume()
				}
			},
			func() {
				slog.Info("[AUTH] App regained focus/woke after paused auth; triggering single refresh")
				b.emit(EventClusterRefresh, nil)
			},
			func() {
				slog.Info("[AUTH] Authentication completed; refreshing cluster state")
				b.emit(EventClusterRefresh, nil)
			},
		)
	}

	return b
}

// Close gracefully stops informers, active streams, exec sessions, and any in-flight auth commands.
func (b *KubeBridge) Close() {
	b.cancel()
	b.scope.Lock()
	defer b.scope.Unlock()
	b.bootstrapper.StopWarmUp() // before the informers, which it starts
	if b.informerManager != nil {
		b.informerManager.Stop()
	}
	if b.logManager != nil {
		b.logManager.StopAll()
	}
	b.logBatcher.flush()
	if b.execManager != nil {
		b.execManager.StopAll()
	}
	b.stopAllForwards()
	if b.clientManager != nil {
		b.clientManager.Close()
	}
}

// GetWorkloadCache returns the attached WorkloadCache.
func (b *KubeBridge) GetWorkloadCache() *WorkloadCache {
	return b.workloadCache
}

// SetSettingsStore attaches a persistent settings store to the bridge and bootstrapper.
func (b *KubeBridge) SetSettingsStore(store *settings.Store) {
	b.scope.Lock()
	defer b.scope.Unlock()
	b.mu.Lock()
	b.settingsStore = store
	b.mu.Unlock()
	if b.bootstrapper != nil {
		b.bootstrapper.SetSettingsStore(store)
	}
}

// SetCustomEmitter sets what gets the events: the interface, or a mock in tests.
func (b *KubeBridge) SetCustomEmitter(emitter EventEmitter) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if emitter == nil {
		b.emitter = NoopEventEmitter{}
	} else {
		b.emitter = emitter
	}
}

// getContext returns the context for requests, which ends when the bridge is closed.
func (b *KubeBridge) getContext() context.Context { return b.ctx }

// emit dispatches an event to the emitter, if there is one.
func (b *KubeBridge) emit(eventName string, optionalData ...interface{}) {
	b.mu.RLock()
	em := b.emitter
	b.mu.RUnlock()

	if em != nil {
		em.Emit(eventName, optionalData...)
	}
}

// ============================================================================
// Real Kubernetes Client Implementation
// ============================================================================

// GetInitialState executes the Phase 1 Critical Path to resolve active context,
// active namespace, and active pods, while kicking off Phase 2 background warm-up goroutines.
func (b *KubeBridge) GetInitialState() (*InitialBootstrapState, error) {
	slog.Info("GetInitialState called")
	b.scope.Lock()
	defer b.scope.Unlock()
	ctx := b.getContext()

	if b.bootstrapper == nil {
		b.mu.RLock()
		actCtx := b.activeContext
		actNs := b.activeNamespace
		b.mu.RUnlock()
		slog.Info("GetInitialState returned", "context", actCtx, "namespace", actNs, "count", 0)
		return &InitialBootstrapState{
			ActiveContext:   actCtx,
			ActiveNamespace: actNs,
			Pods:            make([]PodSummary, 0),
		}, nil
	}

	state, err := b.bootstrapper.GetInitialState(ctx)
	if err != nil {
		slog.Error("GetInitialState failed", "error", err)
		return nil, NewAppError(ErrCodeInternalError, "Failed to bootstrap initial state", err.Error(), true)
	}

	b.mu.Lock()
	if state.ActiveContext != "" {
		b.activeContext = state.ActiveContext
	}
	if state.ActiveNamespace != "" {
		b.activeNamespace = state.ActiveNamespace
	}
	b.mu.Unlock()
	slog.Info("GetInitialState returned", "context", state.ActiveContext, "namespace", state.ActiveNamespace, "count", len(state.Pods))
	return state, nil
}

// GetContexts returns all available Kubernetes contexts discovered from kubeconfig.
func (b *KubeBridge) GetContexts() ([]KubeContext, error) {
	slog.Info("GetContexts called")

	if b.clientManager == nil {
		slog.Warn("GetContexts: client manager is nil, returning empty context list")
		slog.Info("GetContexts returned", "count", 0, "contexts", []string{})
		return make([]KubeContext, 0), nil
	}

	rawConfig, err := b.clientManager.GetRawConfig()
	if err != nil {
		slog.Error("GetContexts failed: error reading raw kubeconfig", "error", err)
		return nil, NewAppError(ErrCodeInternalError, "Failed to read kubeconfig", err.Error(), true)
	}

	activeCtx := b.clientManager.GetCurrentContext()

	contexts := make([]KubeContext, 0, len(rawConfig.Contexts))
	for name, ctxEntry := range rawConfig.Contexts {
		if ctxEntry == nil {
			continue
		}
		ns := ctxEntry.Namespace
		if ns == "" {
			ns = "default"
		}
		contexts = append(contexts, KubeContext{
			Name:        name,
			ClusterName: ctxEntry.Cluster,
			UserName:    ctxEntry.AuthInfo,
			IsActive:    name == activeCtx,
			Namespace:   ns,
		})
	}

	// Deterministic sorting: active context first, then alphabetically by name
	sort.Slice(contexts, func(i, j int) bool {
		if contexts[i].IsActive != contexts[j].IsActive {
			return contexts[i].IsActive
		}
		return contexts[i].Name < contexts[j].Name
	})

	names := make([]string, 0, len(contexts))
	for _, c := range contexts {
		names = append(names, c.Name)
	}

	if len(contexts) == 0 {
		slog.Warn("GetContexts: no contexts found in kubeconfig; returning empty context list")
	}

	slog.Info("GetContexts returned", "count", len(contexts), "contexts", names)
	return contexts, nil
}

// SwitchContext switches the active Kubernetes context.
func (b *KubeBridge) SwitchContext(contextName string) error {
	b.scope.Lock()
	defer b.scope.Unlock()
	if err := b.getContext().Err(); err != nil { // it would start the informers again
		return NewAppError(ErrCodeInternalError, "Kermitt is closing", err.Error(), false)
	}
	b.mu.RLock()
	oldContext := b.activeContext
	b.mu.RUnlock()

	slog.Info("SwitchContext called", "from", oldContext, "to", contextName)

	if contextName == "" {
		slog.Error("SwitchContext failed: context name cannot be empty")
		return NewAppError(ErrCodeInvalidRequest, "Context name cannot be empty", "", false)
	}

	if b.clientManager == nil {
		if b.workloadCache != nil {
			b.workloadCache.Clear()
		}
		b.mu.Lock()
		b.activeContext = contextName
		b.mu.Unlock()
		b.emit(EventContextChanged, KubeContext{Name: contextName, IsActive: true})
		slog.Info("SwitchContext returned", "context", contextName)
		return nil
	}

	if err := b.clientManager.SwitchContext(contextName); err != nil {
		slog.Error("SwitchContext failed", "context", contextName, "error", err)
		return NewAppError(ErrCodeContextNotFound, fmt.Sprintf("Failed to switch context to %q", contextName), err.Error(), false)
	}

	b.bootstrapper.StopWarmUp() // so that nothing from the previous cluster is reported or cached after this
	// Flush only once the new clientset is live. Requests still in flight against the previous
	// cluster hold an older cache generation, so their results are discarded rather than cached.
	if b.workloadCache != nil {
		b.workloadCache.Clear()
	}

	// Notice: Log streams are preserved across context switches so dedicated
	// streaming log windows continue updating even if main context changes.
	if b.execManager != nil {
		b.execManager.StopAll()
	}
	b.stopAllForwards()

	nextNamespace := "all"
	if b.settingsStore != nil {
		savedNs, err := b.settingsStore.SetLastContext(contextName)
		if err != nil {
			slog.Warn("SwitchContext: failed persisting context", "error", err)
		}
		if savedNs != "" {
			nextNamespace = savedNs
		}
	}

	// Update informers with newly built clientset
	if b.informerManager != nil {
		var streaming kubernetes.Interface // nil stops the informers, which still watch the previous cluster
		if cs, err := b.clientManager.GetStreamingClientsetForContext(contextName); err == nil {
			streaming = cs
		} else {
			slog.Error("SwitchContext: no live updates, as there is no client for them", "context", contextName, "error", err)
		}
		b.informerManager.UpdateClientset(streaming, contextName, toK8sNamespace(nextNamespace))
		b.informerManager.Start() // if the switch came before the warm-up did
	}

	b.mu.Lock()
	b.activeContext = contextName
	b.activeNamespace = nextNamespace
	b.mu.Unlock()

	if b.clientManager != nil {
		b.clientManager.SetActiveNamespace(nextNamespace)
	}

	// Tell the interface about the context change
	b.emit(EventContextChanged, KubeContext{
		Name:      contextName,
		IsActive:  true,
		Namespace: nextNamespace,
	})
	b.emit(EventClusterRefresh, nil)

	slog.Info("SwitchContext returned", "from", oldContext, "to", contextName, "namespace", nextNamespace)
	return nil
}

// toK8sNamespace translates the UI's "all" to the way Kubernetes says all namespaces.
func toK8sNamespace(namespace string) string {
	if namespace == "all" || namespace == "*" {
		return metav1.NamespaceAll
	}
	return namespace
}

// SetNamespace updates the active namespace in session memory and triggers change notifications.
func (b *KubeBridge) SetNamespace(namespace string) error {
	slog.Info("SetNamespace called", "namespace", namespace)
	b.mu.RLock()
	chosenIn := b.activeContext
	b.mu.RUnlock()
	b.scope.Lock()
	defer b.scope.Unlock()
	b.mu.Lock()
	activeCtx := b.activeContext
	if activeCtx != chosenIn {
		b.mu.Unlock()
		slog.Info("SetNamespace ignored: the context was switched meanwhile", "namespace", namespace, "context", chosenIn)
		return nil
	}
	b.activeNamespace = namespace
	store := b.settingsStore
	b.mu.Unlock()

	if b.clientManager != nil {
		b.clientManager.SetActiveNamespace(namespace)
		if activeCtx == "" {
			activeCtx = b.clientManager.GetCurrentContext()
		}
	}
	if store != nil {
		if err := store.SetLastNamespace(activeCtx, namespace); err != nil {
			slog.Warn("SetNamespace: failed persisting namespace", "error", err)
		}
	}

	if b.informerManager != nil {
		b.informerManager.SetNamespace(toK8sNamespace(namespace))
	}

	b.emit(EventNamespaceChanged, map[string]string{"namespace": namespace})
	slog.Info("SetNamespace returned", "namespace", namespace)
	return nil
}

// GetNamespaces returns all namespaces in the currently active cluster context.
// If the user lacks cluster-wide RBAC list permissions for namespaces, it falls back gracefully
// to returning the namespace defined in the active context (or "default") rather than failing.
func (b *KubeBridge) GetNamespaces() ([]Namespace, error) {
	ctx := b.getContext()
	activeCtx := ""
	if b.clientManager != nil {
		activeCtx = b.clientManager.GetCurrentContext()
	}

	slog.Info("GetNamespaces called", "context", activeCtx)

	// Clear namespace cache on manual/explicit GetNamespaces? Keep a short TTL cache
	// only when populated by live cluster responses, and bypass if informer invalidated it.
	if b.workloadCache != nil {
		if cached, ok := b.workloadCache.GetNamespaces(); ok && len(cached) > 0 {
			slog.Info("GetNamespaces returned", "count", len(cached), "cached", true)
			return cached, nil
		}
	}

	if b.clientManager == nil {
		slog.Warn("GetNamespaces: client manager is nil; returning empty namespace list")
		slog.Info("GetNamespaces returned", "count", 0)
		return make([]Namespace, 0), nil
	}
	cacheGen, requested := b.workloadCache.Generation(), time.Now()
	clientset, err := b.clientManager.GetClientset()
	if err != nil {
		slog.Warn("GetNamespaces: unable to acquire Clientset; falling back to context namespace", "context", activeCtx, "error", err)
		fallback := b.fallbackNamespaceList()
		slog.Info("GetNamespaces returned", "count", len(fallback), "fallback", true)
		return fallback, nil
	}

	// 5-second timeout for the cluster request
	listCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	nsList, err := clientset.CoreV1().Namespaces().List(listCtx, metav1.ListOptions{})
	if err != nil {
		if apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) {
			slog.Warn("GetNamespaces: RBAC restriction: cluster-wide namespace list forbidden; falling back to active namespace", "context", activeCtx, "error", err)
		} else {
			slog.Warn("GetNamespaces: error querying namespaces from cluster; falling back to active namespace", "context", activeCtx, "error", err)
		}
		fallback := b.fallbackNamespaceList()
		slog.Info("GetNamespaces returned", "count", len(fallback), "fallback", true)
		return fallback, nil
	}

	namespaces := make([]Namespace, 0, len(nsList.Items))
	for _, ns := range nsList.Items {
		status := NamespaceActive
		if ns.Status.Phase == "Terminating" {
			status = NamespaceTerminating
		}
		createdAt := ns.CreationTimestamp.Time
		namespaces = append(namespaces, Namespace{
			Name:      ns.Name,
			Status:    status,
			Age:       FormatAge(createdAt),
			CreatedAt: createdAt,
		})
	}

	sort.Slice(namespaces, func(i, j int) bool {
		return namespaces[i].Name < namespaces[j].Name
	})

	b.workloadCache.IfCurrent(cacheGen, func() { b.workloadCache.SetNamespaces(namespaces, requested) })
	slog.Info("GetNamespaces returned", "count", len(namespaces))
	return namespaces, nil
}

// fallbackNamespaceList returns the active context namespace as a safe fallback when RBAC blocks List.
func (b *KubeBridge) fallbackNamespaceList() []Namespace {
	activeNs := "default"
	if b.clientManager != nil {
		activeNs = b.clientManager.GetCurrentNamespace()
	}
	if activeNs == "" {
		activeNs = "default"
	}

	now := time.Now().UTC()
	list := []Namespace{
		{
			Name:      activeNs,
			Status:    NamespaceActive,
			Age:       "active",
			CreatedAt: now,
		},
	}
	if activeNs != "default" {
		list = append(list, Namespace{
			Name:      "default",
			Status:    NamespaceActive,
			Age:       "default",
			CreatedAt: now,
		})
	}
	return list
}

// FormatAge converts a timestamp into a concise, human-readable age string.
func FormatAge(t time.Time) string {
	if t.IsZero() {
		return "Unknown"
	}
	d := time.Since(t)
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	if d < 24*time.Hour {
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

// ============================================================================
// Workload & Telemetry Methods (Maintained for Pod Table & Log Drawer)
// ============================================================================

// GetPods returns PodSummary items filtered by namespace, or an empty slice (never nil) if there are none.
// With fromWatch it may answer from the informer's live copy instead of listing all pods again. Only pass
// it in response to a watch event: that event proves the copy is current, while at other times a lost
// connection could make it silently out of date.
func (b *KubeBridge) GetPods(namespace string, fromWatch bool) ([]PodSummary, error) {
	ctx := b.getContext()
	start := time.Now()
	activeCtx := ""
	if b.clientManager != nil {
		activeCtx = b.clientManager.GetCurrentContext()
	}

	slog.Info("GetPods called", "namespace", namespace, "context", activeCtx, "fromWatch", fromWatch)

	if b.clientManager == nil {
		slog.Warn("GetPods: client manager is nil; returning empty pod list")
		slog.Info("GetPods returned", "count", 0)
		return make([]PodSummary, 0), nil
	}

	targetNs := namespace
	if targetNs == "all" || targetNs == "" || targetNs == "*" {
		targetNs = metav1.NamespaceAll
	}

	if fromWatch {
		if watched, ok := b.informerManager.ListPods(targetNs); ok {
			pods := make([]PodSummary, 0, len(watched))
			for _, p := range watched {
				pods = append(pods, MapPodToSummary(p))
			}
			b.addPodMetrics(ctx, pods, targetNs, true)
			sortPods(pods)
			slog.Info("GetPods returned", "count", len(pods), "namespace", namespace, "duration", time.Since(start).String(), "source", "watch")
			return pods, nil
		}
	}

	clientset, err := b.clientsetForInspect()
	if err != nil {
		slog.Error("GetPods failed: unable to acquire clientset", "namespace", namespace, "context", activeCtx, "error", err)
		return make([]PodSummary, 0), err
	}

	listCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	podList, err := clientset.CoreV1().Pods(targetNs).List(listCtx, metav1.ListOptions{})
	if err != nil {
		if errors.Is(err, kube.ErrAuthInProgress) || errors.Is(err, kube.ErrAuthPaused) {
			slog.Info("GetPods skipped: not signed in", "namespace", targetNs, "context", activeCtx, "error", err)
		} else {
			slog.Error("GetPods failed: kubernetes API error during Pods.List", "namespace", targetNs, "context", activeCtx, "error", err)
		}
		return make([]PodSummary, 0), apiError(err, fmt.Sprintf("Failed to list pods in namespace %q", namespace))
	}

	pods := make([]PodSummary, 0, len(podList.Items))
	for i := range podList.Items {
		pods = append(pods, MapPodToSummary(&podList.Items[i]))
	}

	b.addPodMetrics(ctx, pods, targetNs, false)
	sortPods(pods)
	slog.Info("GetPods returned", "count", len(pods), "namespace", namespace, "duration", time.Since(start).String())
	return pods, nil
}

// addPodMetrics fills in CPU and memory usage from the metrics server, if there is one.
func (b *KubeBridge) addPodMetrics(ctx context.Context, pods []PodSummary, namespace string, allowCached bool) {
	usage, ok := map[string]kube.PodMetricsUsage(nil), false
	if allowCached {
		usage, ok = b.workloadCache.GetPodMetrics(namespace)
	}
	if !ok {
		cacheGen := b.workloadCache.Generation()
		metricsClient, err := b.clientManager.GetMetricsClientset()
		if err != nil || metricsClient == nil {
			return
		}
		usage = kube.FetchPodMetrics(ctx, metricsClient, namespace)
		b.workloadCache.IfCurrent(cacheGen, func() { b.workloadCache.SetPodMetrics(namespace, usage) })
	}
	for i := range pods {
		if u, exists := usage[pods[i].Namespace+"/"+pods[i].Name]; exists {
			pods[i].CPUUsage = u.CPUUsage
			pods[i].MemoryUsage = u.MemoryUsage
		}
	}
}

// sortPods orders by name, then namespace, so same-named pods keep their place between refreshes.
func sortPods(pods []PodSummary) {
	sort.Slice(pods, func(i, j int) bool {
		if pods[i].Name != pods[j].Name {
			return pods[i].Name < pods[j].Name
		}
		return pods[i].Namespace < pods[j].Namespace
	})
}

// GetContainerDetails returns detailed container statuses for a specific pod.
func (b *KubeBridge) GetContainerDetails(contextName, namespace, podName string) ([]ContainerDetail, error) {
	slog.Info("GetContainerDetails called", "context", contextName, "namespace", namespace, "pod", podName)
	ctx := b.getContext()
	clientset, err := b.clientsetForMutation(contextName)
	if err != nil {
		slog.Error("GetContainerDetails failed: unable to acquire clientset", "namespace", namespace, "pod", podName, "error", err)
		return make([]ContainerDetail, 0), err
	}

	timeoutCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	pod, err := clientset.CoreV1().Pods(namespace).Get(timeoutCtx, podName, metav1.GetOptions{})
	if err != nil {
		slog.Error("GetContainerDetails failed", "namespace", namespace, "pod", podName, "error", err)
		if apierrors.IsNotFound(err) {
			return make([]ContainerDetail, 0), NewAppError(ErrCodePodNotFound, fmt.Sprintf("pod %s/%s not found", namespace, podName), err.Error(), false)
		}
		return make([]ContainerDetail, 0), resourceError(err, "load", "Pod", namespace, podName)
	}

	statusMap := make(map[string]corev1.ContainerStatus)
	for _, cs := range pod.Status.ContainerStatuses {
		statusMap[cs.Name] = cs
	}
	for _, ics := range pod.Status.InitContainerStatuses {
		statusMap[ics.Name] = ics
	}

	total := len(pod.Spec.Containers) + len(pod.Spec.InitContainers)
	details := make([]ContainerDetail, 0, total)

	mapContainer := func(c corev1.Container) ContainerDetail {
		name := c.Name
		detail := ContainerDetail{
			Name:  name,
			Image: c.Image,
			Ports: formatContainerPorts(c.Ports),
		}
		if cs, ok := statusMap[name]; ok {
			detail.Ready = cs.Ready
			detail.RestartCount = cs.RestartCount
			detail.LastTermination = mapTerminated(cs.LastTerminationState.Terminated)

			if cs.State.Running != nil {
				detail.State = ContainerState{
					Status: "running",
					Running: &ContainerStateRunning{
						StartedAt: cs.State.Running.StartedAt.Time,
					},
				}
			} else if cs.State.Waiting != nil {
				detail.State = ContainerState{
					Status: "waiting",
					Waiting: &ContainerStateWaiting{
						Reason:  cs.State.Waiting.Reason,
						Message: cs.State.Waiting.Message,
					},
				}
			} else if cs.State.Terminated != nil {
				detail.State = ContainerState{Status: "terminated", Terminated: mapTerminated(cs.State.Terminated)}
			} else {
				detail.State = ContainerState{Status: "waiting"}
			}
		} else {
			detail.State = ContainerState{Status: "waiting"}
		}
		return detail
	}

	for _, c := range pod.Spec.Containers {
		details = append(details, mapContainer(c))
	}
	for _, ic := range pod.Spec.InitContainers {
		details = append(details, mapContainer(ic))
	}

	containerNames := make([]string, 0, len(details))
	for _, c := range details {
		containerNames = append(containerNames, c.Name)
	}
	slog.Info("GetContainerDetails returned", "namespace", namespace, "pod", podName, "count", len(details), "containers", containerNames)
	return details, nil
}

func mapTerminated(ended *corev1.ContainerStateTerminated) *ContainerStateTerminated {
	if ended == nil {
		return nil
	}
	at := func(t metav1.Time) *time.Time {
		if t.IsZero() {
			return nil
		}
		return &t.Time
	}
	return &ContainerStateTerminated{
		ExitCode: ended.ExitCode, Signal: ended.Signal, Reason: ended.Reason, Message: ended.Message,
		StartedAt: at(ended.StartedAt), FinishedAt: at(ended.FinishedAt), ContainerID: ended.ContainerID,
	}
}

// logConnectTimeout is enough for a container that logs nothing too, as the kubelet answers before its first line.
var logConnectTimeout = 15 * time.Second

// StartLogStream initiates an asynchronous log stream and returns a unique stream session ID.
func (b *KubeBridge) StartLogStream(req LogStreamRequest) (string, error) {
	slog.Info("StartLogStream called", "namespace", req.Namespace, "pod", req.PodName, "container", req.ContainerName)
	ctx := b.getContext()
	if req.PodName == "" {
		slog.Error("StartLogStream failed: podName is required")
		return "", NewAppError(ErrCodeInvalidRequest, "podName is required", "", false)
	}
	if req.Namespace == "" {
		slog.Error("StartLogStream failed: namespace is required")
		return "", NewAppError(ErrCodeInvalidRequest, "namespace is required", "", false)
	}

	streamID := fmt.Sprintf("stream-%d-%s", atomic.AddUint64(&b.streamSequence, 1), req.PodName)

	if b.clientManager == nil {
		slog.Error("StartLogStream failed: no active Kubernetes client manager")
		return "", NewAppError(ErrCodeConnectionRefused, "no active Kubernetes client manager", "", false)
	}

	// Log windows stay open after a switch, and the new cluster can have a pod with the same name
	clientset, err := b.clientManager.GetStreamingClientsetForContext(req.ContextName)
	if errors.Is(err, kube.ErrContextChanged) {
		slog.Warn("StartLogStream refused", "error", err)
		return "", NewAppError(ErrCodeInvalidRequest, fmt.Sprintf("These logs are in the context %q. Switch to it in the main window, then try again.", req.ContextName), "", false)
	}
	if err != nil {
		slog.Error("StartLogStream failed: unable to acquire clientset", "error", err)
		return "", clientError(err)
	}

	targetContainer := req.ContainerName
	if targetContainer == "" {
		timeoutCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		if p, err := clientset.CoreV1().Pods(req.Namespace).Get(timeoutCtx, req.PodName, metav1.GetOptions{}); err == nil && len(p.Spec.Containers) > 0 {
			targetContainer = kube.DefaultContainer(p)
			slog.Info("[LOGS] Auto-resolved default container for pod log stream", "pod", req.PodName, "container", targetContainer)
		}
		cancel()
	}

	opts := kube.LogStreamOptions{
		Namespace:     req.Namespace,
		PodName:       req.PodName,
		ContainerName: targetContainer,
		TailLines:     req.TailLines,
		Follow:        !req.Previous,
		Timestamps:    true, // lines are told apart by them after a reconnect
		Previous:      req.Previous,
		SinceSeconds:  req.SinceSeconds,
		AllLines:      req.AllLines,
		Reconnect: func() (kubernetes.Interface, error) {
			cs, err := b.clientManager.GetStreamingClientsetForContext(req.ContextName)
			if err != nil {
				return nil, err
			}
			return cs, nil
		},
		OnStatus: func(status string) {
			b.logBatcher.flush() // the lines from before must arrive first
			b.emit(EventLogStreamStatus, StreamStatusPayload{StreamID: streamID, Status: status})
		},
	}

	connectCtx, cancel := context.WithTimeout(ctx, logConnectTimeout)
	defer cancel()
	err = b.logManager.StartStream(
		connectCtx,
		clientset,
		streamID,
		opts,
		func(rawLine string) {
			timestamp, line, _ := kube.SplitLogTime(rawLine)
			payload := LogPayload{
				StreamID:      streamID,
				Line:          line,
				Timestamp:     timestamp,
				PodName:       req.PodName,
				ContainerName: targetContainer,
				IsStderr:      false,
			}
			b.logBatcher.add(payload)
		},
		func(reason string) {
			b.logBatcher.flush() // the last lines must arrive before the end
			b.emit(EventLogStreamEnd, StreamEndPayload{StreamID: streamID, Reason: reason})
		},
		func(streamErr error) {
			slog.Warn("[LOGS] Log stream reader encountered error", "streamId", streamID, "pod", req.PodName, "error", streamErr)
			b.logBatcher.flush()
			b.emit(EventLogStreamError, StreamErrorPayload{
				StreamID: streamID,
				Error:    apiError(streamErr, "log stream error"),
			})
		},
	)
	if err != nil {
		slog.Error("StartLogStream failed", "streamId", streamID, "pod", req.PodName, "error", err)
		return "", apiError(err, "failed to open log stream")
	}

	slog.Info("StartLogStream returned", "streamId", streamID, "pod", req.PodName)
	return streamID, nil
}

// logWindowTimeout is long, as the server reads through the whole log to find a moment in it.
const logWindowTimeout = time.Minute

// GetLogWindow reads the lines around a moment, also from before the container's last restart.
func (b *KubeBridge) GetLogWindow(req LogWindowRequest) (*LogWindow, error) {
	slog.Info("GetLogWindow called", "context", req.ContextName, "namespace", req.Namespace, "pod", req.PodName, "container", req.ContainerName, "at", req.At)
	if req.PodName == "" || req.Namespace == "" || req.MaxLines <= 0 {
		return nil, NewAppError(ErrCodeInvalidRequest, "podName, namespace and maxLines are required", "", false)
	}
	if b.clientManager == nil {
		return nil, NewAppError(ErrCodeConnectionRefused, "no active Kubernetes client manager", "", false)
	}
	clientset, err := b.clientManager.GetStreamingClientsetForContext(req.ContextName)
	if err != nil {
		slog.Error("GetLogWindow failed: unable to acquire clientset", "error", err)
		return nil, clientError(err)
	}
	ctx, cancel := context.WithTimeout(b.getContext(), logWindowTimeout)
	defer cancel()
	read, err := kube.ReadLogWindow(ctx, clientset, kube.LogWindowOptions{
		Namespace: req.Namespace, PodName: req.PodName, ContainerName: req.ContainerName,
		At: req.At, Around: req.Around, MaxLines: req.MaxLines,
	})
	if err != nil {
		slog.Error("GetLogWindow failed", "pod", req.PodName, "error", err)
		return nil, resourceError(err, "read the logs of", "Pod", req.Namespace, req.PodName)
	}
	window := &LogWindow{Lines: make([]LogPayload, len(read.Lines)), EarlierLeft: read.EarlierLeft, LaterLeft: read.LaterLeft, Note: read.Note}
	for i, raw := range read.Lines {
		stamp, line, _ := kube.SplitLogTime(raw)
		window.Lines[i] = LogPayload{PodName: req.PodName, ContainerName: read.Container, Timestamp: stamp, Line: line}
	}
	slog.Info("GetLogWindow returned", "pod", req.PodName, "count", len(window.Lines))
	return window, nil
}

// StopLogStream terminates an active log stream by its session ID.
// It is idempotent: if the stream has already finished, concluded, or does not exist, it returns nil.
func (b *KubeBridge) StopLogStream(streamID string) error {
	slog.Info("StopLogStream called", "streamId", streamID)
	b.logManager.StopStream(streamID) // which ends the stream, and that sends EventLogStreamEnd
	return nil
}

// StartPodExec initiates an interactive PTY exec session and returns a unique session ID.
func (b *KubeBridge) StartPodExec(req ExecRequest) (string, error) {
	slog.Info("StartPodExec called", "namespace", req.Namespace, "pod", req.PodName, "container", req.ContainerName)
	if req.PodName == "" {
		slog.Error("StartPodExec failed: podName is required")
		return "", NewAppError(ErrCodeInvalidRequest, "podName is required", "", false)
	}
	if req.Namespace == "" {
		slog.Error("StartPodExec failed: namespace is required")
		return "", NewAppError(ErrCodeInvalidRequest, "namespace is required", "", false)
	}
	if b.execManager == nil {
		slog.Error("StartPodExec failed: exec manager is nil")
		return "", NewAppError(ErrCodeInternalError, "exec manager is nil", "", false)
	}

	clientset, restConfig, err := b.execClientFor(req.ContextName)
	if err != nil {
		slog.Error("StartPodExec failed: unable to connect", "error", err)
		return "", err
	}

	var cmd []string
	if req.Command != "" {
		cmd = strings.Fields(req.Command)
	}

	sessionID, err := b.execManager.StartSession(
		b.getContext(),
		req.Namespace,
		req.PodName,
		req.ContainerName,
		cmd,
		req.Cols,
		req.Rows,
		clientset,
		restConfig,
		func(sessionID string, chunk string) {
			b.emit(EventExecStdoutPrefix+sessionID, chunk)
		},
		func(sessionID string, exitCode int, exitErr error) {
			errStr := ""
			if exitErr != nil {
				errStr = exitErr.Error()
			}
			b.emit(EventExecExitPrefix+sessionID, ExecExitPayload{
				SessionID: sessionID,
				ExitCode:  exitCode,
				Error:     errStr,
			})
		},
	)
	if err != nil {
		slog.Error("StartPodExec failed", "pod", req.PodName, "namespace", req.Namespace, "error", err)
		return "", apiError(err, "failed to start pod exec session")
	}
	// A context switch or Close from before the session was registered did not stop it
	if b.getContext().Err() != nil || b.clientManager.GetCurrentContext() != req.ContextName {
		_ = b.execManager.StopSession(sessionID)
		return "", clientError(kube.ErrContextChanged)
	}

	slog.Info("StartPodExec returned", "sessionId", sessionID, "pod", req.PodName)
	return sessionID, nil
}

// ExecWrite transmits keystrokes or data from the UI directly into the remote stdin pipe.
func (b *KubeBridge) ExecWrite(sessionID, data string) error {
	if b.execManager == nil {
		return NewAppError(ErrCodeInternalError, "exec manager is nil", "", false)
	}
	if err := b.execManager.Write(sessionID, data); err != nil {
		return apiError(err, "failed to write to the shell")
	}
	return nil
}

// ExecResize pushes new columns and rows dimensions to the active terminal size queue.
func (b *KubeBridge) ExecResize(sessionID string, cols, rows uint16) error {
	if b.execManager == nil {
		return NewAppError(ErrCodeInternalError, "exec manager is nil", "", false)
	}
	if err := b.execManager.Resize(sessionID, cols, rows); err != nil {
		return apiError(err, "failed to resize the shell")
	}
	return nil
}

// StopPodExec gracefully terminates an active pod exec session.
func (b *KubeBridge) StopPodExec(sessionID string) error {
	slog.Info("StopPodExec called", "sessionId", sessionID)
	if b.execManager == nil {
		slog.Info("StopPodExec returned", "sessionId", sessionID)
		return nil
	}
	if err := b.execManager.StopSession(sessionID); err != nil {
		return apiError(err, "failed to stop the shell")
	}
	slog.Info("StopPodExec returned", "sessionId", sessionID)
	return nil
}

// GetApplicationLogs returns all log lines currently stored in the in-memory ring buffer.
func (b *KubeBridge) GetApplicationLogs() ([]string, error) {
	return logger.GetLogs(), nil
}

// ClearApplicationLogs clears the in-memory ring buffer.
func (b *KubeBridge) ClearApplicationLogs() error {
	logger.ClearLogs()
	return nil
}

// GetClusterOverview counts the pods of the whole cluster by state. It counts the informer's copy when there
// is one: listing every pod again is slow on a big cluster, and this runs with every read of the pods.
func (b *KubeBridge) GetClusterOverview() (ClusterOverview, error) {
	b.mu.RLock()
	current := b.activeContext
	b.mu.RUnlock()

	slog.Info("GetClusterOverview called", "context", current)
	ctx := b.getContext()

	overview := ClusterOverview{
		ContextName: current,
	}

	if b.clientManager == nil {
		slog.Info("GetClusterOverview returned", "context", current, "podCount", 0)
		return overview, nil
	}

	pods, ok := b.informerManager.ListPods(metav1.NamespaceAll)
	if !ok {
		clientset, err := b.clientsetForInspect()
		if err != nil {
			slog.Error("GetClusterOverview failed: unable to acquire clientset", "context", current, "error", err)
			return overview, err
		}
		timeoutCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		podList, err := clientset.CoreV1().Pods(metav1.NamespaceAll).List(timeoutCtx, metav1.ListOptions{})
		if err != nil {
			slog.Error("GetClusterOverview failed: pods list failed", "context", current, "error", err)
			return overview, apiError(err, "Failed to count the pods")
		}
		for i := range podList.Items {
			pods = append(pods, &podList.Items[i])
		}
	}

	overview.PodCount = len(pods)
	for _, p := range pods {
		status := DeterminePodStatus(p)
		if PodPhase(status).Failing() {
			overview.FailedPods++
			continue
		}
		switch strings.TrimPrefix(status, "Init:") {
		case "Running":
			overview.RunningPods++
		case "Pending", "ContainerCreating", "PodInitializing":
			overview.PendingPods++
		}
	}

	slog.Info("GetClusterOverview returned", "context", current, "podCount", overview.PodCount, "fromWatch", ok)
	return overview, nil
}

// GetClusterHealthInfo returns detailed cluster connectivity, endpoint, latency, and auth identity.
func (b *KubeBridge) GetClusterHealthInfo() (ClusterHealthInfo, error) {
	slog.Info("GetClusterHealthInfo called")
	ctx := b.getContext()
	if b.clientManager == nil {
		slog.Info("GetClusterHealthInfo returned", "status", "disconnected")
		return ClusterHealthInfo{
			Status: "disconnected",
			Error:  "Client manager is not initialized",
		}, nil
	}

	endpoint, version, latency, identity, err := b.clientManager.GetHealthDetails(ctx)
	status := "connected"
	errMsg := ""
	if err != nil {
		status = "disconnected"
		if errors.Is(err, kube.ErrAuthInProgress) {
			errMsg = "Authentication in progress — finish signing in via your browser"
			slog.Info("GetClusterHealthInfo: authentication already in progress")
		} else if errors.Is(err, kube.ErrAuthPaused) {
			errMsg = "Authentication paused until Kermitt regains focus"
			slog.Info("GetClusterHealthInfo: authentication paused")
		} else {
			errMsg = err.Error()
			slog.Warn("GetClusterHealthInfo: cluster health check not available or failed", "error", err)
		}
	}

	slog.Info("GetClusterHealthInfo returned", "status", status, "endpoint", endpoint)
	return ClusterHealthInfo{
		Endpoint:      endpoint,
		ServerVersion: version,
		LatencyMs:     latency,
		AuthIdentity:  identity,
		Status:        status,
		Error:         errMsg,
	}, nil
}

// DeletePod deletes a pod by name in the given namespace with an optional grace period.
func (b *KubeBridge) DeletePod(contextName, namespace, podName string, gracePeriodSeconds *int64) error {
	return b.mutateWorkload(contextName, "delete", "Pod", namespace, podName, func(ctx context.Context, cs kubernetes.Interface) error {
		return kube.DeletePod(ctx, cs, namespace, podName, gracePeriodSeconds)
	})
}

// RestartPod gracefully deletes a controller-managed pod so that its controller recreates it.
// Pods without a controller are refused, because nothing would recreate them.
func (b *KubeBridge) RestartPod(contextName, namespace, podName string) error {
	return b.mutateWorkload(contextName, "restart", "Pod", namespace, podName, func(ctx context.Context, cs kubernetes.Interface) error {
		err := kube.RestartPod(ctx, cs, namespace, podName)
		if errors.Is(err, kube.ErrPodNotManaged) {
			return NewAppError(ErrCodeInvalidRequest, fmt.Sprintf("pod %s/%s has no controller to recreate it; use Delete Pod if you want to remove it", namespace, podName), err.Error(), false)
		}
		return err
	})
}

// GetJobLatestPod returns the newest pod of a Job, or of the newest run of a CronJob.
func (b *KubeBridge) GetJobLatestPod(contextName, kind, namespace, name string) (*PodSummary, error) {
	slog.Info("GetJobLatestPod called", "context", contextName, "kind", kind, "namespace", namespace, "name", name)
	clientset, err := b.clientsetForMutation(contextName)
	if err != nil {
		slog.Error("GetJobLatestPod failed: unable to acquire clientset", "kind", kind, "namespace", namespace, "name", name, "error", err)
		return nil, err
	}

	timeoutCtx, cancel := context.WithTimeout(b.getContext(), 10*time.Second)
	defer cancel()

	jobName := name
	if kind == "CronJob" {
		jobName, err = kube.GetCronJobLatestJob(timeoutCtx, clientset, namespace, name)
	}
	var pod *corev1.Pod
	if err == nil {
		pod, err = kube.GetJobLatestPod(timeoutCtx, clientset, namespace, jobName)
	}
	if err != nil {
		slog.Error("GetJobLatestPod failed", "kind", kind, "namespace", namespace, "name", name, "error", err)
		if errors.Is(err, kube.ErrNoJobPods) {
			return nil, NewAppError(ErrCodePodNotFound, fmt.Sprintf("no pods found for %s %s/%s", kind, namespace, name), err.Error(), false)
		}
		return nil, resourceError(err, "load pods of", kind, namespace, name)
	}

	summary := MapPodToSummary(pod)
	slog.Info("GetJobLatestPod returned", "kind", kind, "namespace", namespace, "name", name, "pod", summary.Name)
	return &summary, nil
}

// GetControllerPods returns all active matching pods belonging to a controller workload (Deployment, StatefulSet, DaemonSet, Job, or Pod) or to a Service.
func (b *KubeBridge) GetControllerPods(contextName, namespace, kind, name string) ([]PodSummary, error) {
	slog.Info("GetControllerPods called", "context", contextName, "kind", kind, "namespace", namespace, "name", name)
	ctx := b.getContext()
	// Log windows stay open after a switch, and the new cluster can have a workload with the same name
	clientset, err := b.clientsetForMutation(contextName)
	if err != nil {
		slog.Error("GetControllerPods failed: unable to acquire clientset", "kind", kind, "namespace", namespace, "name", name, "error", err)
		return make([]PodSummary, 0), err
	}

	timeoutCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	pods, err := kube.GetControllerPods(timeoutCtx, clientset, namespace, kind, name)
	if err != nil {
		slog.Error("GetControllerPods failed", "kind", kind, "namespace", namespace, "name", name, "error", err)
		return make([]PodSummary, 0), resourceError(err, "load pods of", kind, namespace, name)
	}

	summaries := make([]PodSummary, 0, len(pods))
	for i := range pods {
		summaries = append(summaries, MapPodToSummary(&pods[i]))
	}

	sort.Slice(summaries, func(i, j int) bool {
		return summaries[i].Name < summaries[j].Name
	})
	slog.Info("GetControllerPods returned", "kind", kind, "namespace", namespace, "name", name, "count", len(summaries))
	return summaries, nil
}

// ============================================================================
// Persistent Settings, Log Export, Native File Pickers & Pod File Copy (cp)
// ============================================================================

// GetAppSettings returns persisted context, namespace, and UI preferences.
func (b *KubeBridge) GetAppSettings() (AppSettingsDTO, error) {
	b.mu.RLock()
	store := b.settingsStore
	b.mu.RUnlock()

	if store == nil {
		return AppSettingsDTO{
			ContextNamespaces: make(map[string]string),
			Preferences:       make(map[string]string),
		}, nil
	}
	s := store.Get()
	return AppSettingsDTO{
		LastContext:       s.LastContext,
		LastNamespace:     s.LastNamespace,
		ContextNamespaces: s.ContextNamespaces,
		Preferences:       s.Preferences,
	}, nil
}

// ExportLogsToFile opens a native OS save dialog and writes the exported log content to disk.
// Returns the chosen file path, or "" if the user cancelled.
func (b *KubeBridge) ExportLogsToFile(defaultFilename, format, content string) (string, error) {
	ext := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(format)), ".")
	if ext != "log" && ext != "json" && ext != "txt" {
		ext = "log"
	}
	if defaultFilename == "" {
		defaultFilename = fmt.Sprintf("kermitt-logs-%s.%s", time.Now().Format("20060102-150405"), ext)
	} else if !strings.HasSuffix(strings.ToLower(defaultFilename), "."+ext) {
		defaultFilename = defaultFilename + "." + ext
	}

	filter := application.FileFilter{DisplayName: "Log File (*.log)", Pattern: "*.log"}
	switch ext {
	case "json":
		filter = application.FileFilter{DisplayName: "JSON Log Export (*.json)", Pattern: "*.json"}
	case "txt":
		filter = application.FileFilter{DisplayName: "Plain Text (*.txt)", Pattern: "*.txt"}
	}

	chosenPath, err := dialogs.SaveFile(application.SaveFileDialogOptions{
		Message: "Export Logs", Filename: defaultFilename, CanCreateDirectories: true,
		Filters: []application.FileFilter{filter, {DisplayName: "All Files (*.*)", Pattern: "*.*"}},
	})
	if err != nil {
		return "", NewAppError(ErrCodeInternalError, "failed to open save dialog", err.Error(), false)
	}
	if strings.TrimSpace(chosenPath) == "" {
		return "", nil // User cancelled
	}

	if err := os.MkdirAll(filepath.Dir(chosenPath), 0o755); err != nil {
		return "", NewAppError(ErrCodeInternalError, "failed to create destination directory", err.Error(), false)
	}
	if err := files.Write(chosenPath, 0o644, func(w io.Writer) error {
		_, err := io.WriteString(w, content)
		return err
	}); err != nil {
		return "", NewAppError(ErrCodeInternalError, "failed to write exported log file", err.Error(), false)
	}

	slog.Info("ExportLogsToFile completed", "path", chosenPath, "bytes", len(content), "format", ext)
	return chosenPath, nil
}

// PickLocalFile opens a native OS file (or directory) chooser dialog and returns the selected path.
func (b *KubeBridge) PickLocalFile(title string, allowDirectories bool) (string, error) {
	if title == "" {
		title = "Select File"
	}
	chosenPath, err := dialogs.OpenFile(application.OpenFileDialogOptions{
		Title: title, CanChooseFiles: true, CanChooseDirectories: allowDirectories, CanCreateDirectories: true, ShowHiddenFiles: true,
	})
	if err != nil {
		return "", NewAppError(ErrCodeInternalError, "failed to open file picker", err.Error(), false)
	}
	return strings.TrimSpace(chosenPath), nil
}

// PickSaveFile opens a native OS save dialog and returns the selected destination path.
func (b *KubeBridge) PickSaveFile(title, defaultFilename string) (string, error) {
	if title == "" {
		title = "Save Downloaded File"
	}
	chosenPath, err := dialogs.SaveFile(application.SaveFileDialogOptions{Message: title, Filename: defaultFilename, CanCreateDirectories: true})
	if err != nil {
		return "", NewAppError(ErrCodeInternalError, "failed to open save dialog", err.Error(), false)
	}
	return strings.TrimSpace(chosenPath), nil
}

// CopyFileToPod transfers a local file or directory into a running pod container (kubectl cp equivalent).
func (b *KubeBridge) CopyFileToPod(req CopyToPodRequest) (*CopyFileResult, error) {
	slog.Info("CopyFileToPod called", "namespace", req.Namespace, "pod", req.PodName, "container", req.ContainerName, "local", req.LocalPath, "remote", req.RemotePath)
	clientset, restConfig, err := b.execClientFor(req.ContextName)
	if err != nil {
		return nil, err
	}

	transferCtx, cancel := context.WithTimeout(b.getContext(), 5*time.Minute)
	defer cancel()

	res, err := kube.CopyToPod(transferCtx, clientset, restConfig, kube.CopyToPodOptions{
		Namespace:     req.Namespace,
		PodName:       req.PodName,
		ContainerName: req.ContainerName,
		LocalPath:     req.LocalPath,
		RemotePath:    req.RemotePath,
	})
	if err != nil {
		slog.Error("CopyFileToPod failed", "pod", req.PodName, "error", err)
		return nil, apiError(err, "Copy to pod failed")
	}

	slog.Info("CopyFileToPod completed", "pod", req.PodName, "bytes", res.BytesTransferred, "files", res.FilesCount, "skippedLinks", res.SkippedLinks, "ms", res.DurationMs)
	return &CopyFileResult{
		LocalPath:        res.LocalPath,
		RemotePath:       res.RemotePath,
		BytesTransferred: res.BytesTransferred,
		FilesCount:       res.FilesCount,
		SkippedLinks:     res.SkippedLinks,
		DurationMs:       res.DurationMs,
	}, nil
}

// CopyFileFromPod downloads a file or directory from a running pod container to local disk (kubectl cp equivalent).
func (b *KubeBridge) CopyFileFromPod(req CopyFromPodRequest) (*CopyFileResult, error) {
	slog.Info("CopyFileFromPod called", "namespace", req.Namespace, "pod", req.PodName, "container", req.ContainerName, "remote", req.RemotePath, "local", req.LocalPath)
	clientset, restConfig, err := b.execClientFor(req.ContextName)
	if err != nil {
		return nil, err
	}

	transferCtx, cancel := context.WithTimeout(b.getContext(), 5*time.Minute)
	defer cancel()

	res, err := kube.CopyFromPod(transferCtx, clientset, restConfig, kube.CopyFromPodOptions{
		Namespace:     req.Namespace,
		PodName:       req.PodName,
		ContainerName: req.ContainerName,
		RemotePath:    req.RemotePath,
		LocalPath:     req.LocalPath,
	})
	if err != nil {
		slog.Error("CopyFileFromPod failed", "pod", req.PodName, "error", err)
		return nil, apiError(err, "Download from pod failed")
	}

	slog.Info("CopyFileFromPod completed", "pod", req.PodName, "bytes", res.BytesTransferred, "files", res.FilesCount, "ms", res.DurationMs)
	return &CopyFileResult{
		LocalPath:        res.LocalPath,
		RemotePath:       res.RemotePath,
		BytesTransferred: res.BytesTransferred,
		FilesCount:       res.FilesCount,
		DurationMs:       res.DurationMs,
	}, nil
}

// ListPodFiles lists files and directories inside a running container path.
func (b *KubeBridge) ListPodFiles(req ListPodFilesRequest) ([]PodFileEntry, error) {
	clientset, restConfig, err := b.execClientFor(req.ContextName)
	if err != nil {
		return make([]PodFileEntry, 0), err
	}

	listCtx, cancel := context.WithTimeout(b.getContext(), 15*time.Second)
	defer cancel()

	entries, err := kube.ListContainerFiles(listCtx, clientset, restConfig, req.Namespace, req.PodName, req.ContainerName, req.Path)
	if err != nil {
		return make([]PodFileEntry, 0), apiError(err, "Failed to list container directory")
	}

	out := make([]PodFileEntry, 0, len(entries))
	for _, e := range entries {
		out = append(out, PodFileEntry{
			Name:        e.Name,
			Path:        e.Path,
			IsDir:       e.IsDir,
			Size:        e.Size,
			Permissions: e.Permissions,
			Modified:    e.Modified,
		})
	}
	return out, nil
}
