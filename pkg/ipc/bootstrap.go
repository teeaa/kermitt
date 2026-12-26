package ipc

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/teeaa/kermitt/pkg/kube"
	"github.com/teeaa/kermitt/pkg/settings"
	"golang.org/x/sync/errgroup"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// ============================================================================
// WorkloadCache: In-Memory Cache for Instant Tab Switching
// ============================================================================

// WorkloadCache caches auxiliary workloads and counts in memory. It keeps and returns copies of the lists, so
// callers may change theirs.
type WorkloadCache struct {
	// genMu guards generation. It is held across IfCurrent stores so that a flush can never
	// interleave with a write that belongs to the previous generation.
	genMu      sync.RWMutex
	generation uint64

	mu                  sync.RWMutex
	workloadsUpdatedAt  map[string]time.Time
	deployments         map[string][]DeploymentSummary
	statefulSets        map[string][]StatefulSetSummary
	jobs                map[string][]JobSummary
	cronJobs            map[string][]CronJobSummary
	nodes               []NodeSummary
	services            map[string][]ServiceSummary
	ingresses           map[string][]IngressSummary
	namespaces          []Namespace
	namespacesUpdatedAt time.Time
	namespacesClearedAt time.Time
	podMetrics          map[string]podMetricsEntry
}

type podMetricsEntry struct {
	usage     map[string]kube.PodMetricsUsage
	updatedAt time.Time
}

// NewWorkloadCache initializes a clean WorkloadCache instance.
func NewWorkloadCache() *WorkloadCache {
	return &WorkloadCache{
		workloadsUpdatedAt: make(map[string]time.Time),

		deployments:  make(map[string][]DeploymentSummary),
		statefulSets: make(map[string][]StatefulSetSummary),
		jobs:         make(map[string][]JobSummary),
		cronJobs:     make(map[string][]CronJobSummary),
		services:     make(map[string][]ServiceSummary),
		ingresses:    make(map[string][]IngressSummary),
		podMetrics:   make(map[string]podMetricsEntry),
	}
}

// Clear flushes all cached workloads (e.g. upon context switch).
func (c *WorkloadCache) Clear() {
	c.genMu.Lock()
	defer c.genMu.Unlock()
	c.generation++

	c.mu.Lock()
	defer c.mu.Unlock()
	c.workloadsUpdatedAt = make(map[string]time.Time)
	c.deployments = make(map[string][]DeploymentSummary)
	c.statefulSets = make(map[string][]StatefulSetSummary)
	c.jobs = make(map[string][]JobSummary)
	c.cronJobs = make(map[string][]CronJobSummary)
	c.nodes = nil
	c.services = make(map[string][]ServiceSummary)
	c.ingresses = make(map[string][]IngressSummary)
	c.namespaces = nil
	c.namespacesUpdatedAt = time.Time{}
	c.podMetrics = make(map[string]podMetricsEntry)
}

// InvalidateWorkloads expires every cached list except namespaces after a mutation so the
// next read is live.
func (c *WorkloadCache) InvalidateWorkloads() {
	if c == nil {
		return
	}
	c.genMu.Lock()
	defer c.genMu.Unlock()
	c.generation++

	c.mu.Lock()
	defer c.mu.Unlock()
	c.workloadsUpdatedAt = make(map[string]time.Time)
	c.deployments = make(map[string][]DeploymentSummary)
	c.statefulSets = make(map[string][]StatefulSetSummary)
	c.jobs = make(map[string][]JobSummary)
	c.cronJobs = make(map[string][]CronJobSummary)
}

// Generation identifies the current cache epoch. Capture it before querying the cluster and pass
// it to IfCurrent when storing the result.
func (c *WorkloadCache) Generation() uint64 {
	if c == nil {
		return 0
	}
	c.genMu.RLock()
	defer c.genMu.RUnlock()
	return c.generation
}

// IfCurrent runs store only if the cache has not been flushed since generation was captured. This
// stops a slow response from a previous context (or from before a mutation) being cached as current.
// It reports whether store ran.
func (c *WorkloadCache) IfCurrent(generation uint64, store func()) bool {
	if c == nil {
		return false
	}
	c.genMu.RLock()
	defer c.genMu.RUnlock()
	if c.generation != generation {
		return false
	}
	store()
	return true
}

// isFreshLocked reports whether a workload entry was stored within workloadCacheTTL.
// Caller must hold c.mu.
func (c *WorkloadCache) isFreshLocked(key string) bool {
	return time.Since(c.workloadsUpdatedAt[key]) <= workloadCacheTTL
}

func (c *WorkloadCache) SetDeployments(ns string, items []DeploymentSummary) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.deployments[ns] = slices.Clone(items)
	c.workloadsUpdatedAt["deployments/"+ns] = time.Now()
}

func (c *WorkloadCache) GetDeployments(ns string) ([]DeploymentSummary, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	items, ok := c.deployments[ns]
	if !ok || !c.isFreshLocked("deployments/"+ns) {
		return nil, false
	}
	return slices.Clone(items), true
}

func (c *WorkloadCache) SetStatefulSets(ns string, items []StatefulSetSummary) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.statefulSets[ns] = slices.Clone(items)
	c.workloadsUpdatedAt["statefulSets/"+ns] = time.Now()
}

func (c *WorkloadCache) GetStatefulSets(ns string) ([]StatefulSetSummary, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	items, ok := c.statefulSets[ns]
	if !ok || !c.isFreshLocked("statefulSets/"+ns) {
		return nil, false
	}
	return slices.Clone(items), true
}

func (c *WorkloadCache) SetJobs(ns string, items []JobSummary) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.jobs[ns] = slices.Clone(items)
	c.workloadsUpdatedAt["jobs/"+ns] = time.Now()
}

func (c *WorkloadCache) GetJobs(ns string) ([]JobSummary, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	items, ok := c.jobs[ns]
	if !ok || !c.isFreshLocked("jobs/"+ns) {
		return nil, false
	}
	return slices.Clone(items), true
}

func (c *WorkloadCache) SetCronJobs(ns string, items []CronJobSummary) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cronJobs[ns] = slices.Clone(items)
	c.workloadsUpdatedAt["cronJobs/"+ns] = time.Now()
}

func (c *WorkloadCache) GetCronJobs(ns string) ([]CronJobSummary, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	items, ok := c.cronJobs[ns]
	if !ok || !c.isFreshLocked("cronJobs/"+ns) {
		return nil, false
	}
	return slices.Clone(items), true
}

func (c *WorkloadCache) SetNodes(items []NodeSummary) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.nodes = slices.Clone(items)
	c.workloadsUpdatedAt["nodes"] = time.Now()
}

func (c *WorkloadCache) GetNodes() ([]NodeSummary, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.nodes == nil || !c.isFreshLocked("nodes") {
		return nil, false
	}
	return slices.Clone(c.nodes), true
}

func (c *WorkloadCache) SetServices(ns string, items []ServiceSummary) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.services[ns] = slices.Clone(items)
	c.workloadsUpdatedAt["services/"+ns] = time.Now()
}

func (c *WorkloadCache) GetServices(ns string) ([]ServiceSummary, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	items, ok := c.services[ns]
	if !ok || !c.isFreshLocked("services/"+ns) {
		return nil, false
	}
	return slices.Clone(items), true
}

func (c *WorkloadCache) SetIngresses(ns string, items []IngressSummary) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ingresses[ns] = slices.Clone(items)
	c.workloadsUpdatedAt["ingresses/"+ns] = time.Now()
}

func (c *WorkloadCache) GetIngresses(ns string) ([]IngressSummary, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	items, ok := c.ingresses[ns]
	if !ok || !c.isFreshLocked("ingresses/"+ns) {
		return nil, false
	}
	return slices.Clone(items), true
}

const (
	namespaceCacheTTL = 3 * time.Second
	// workloadCacheTTL keeps repeated reads cheap while letting rollouts, scaling, and job
	// progress show up without a context switch.
	workloadCacheTTL = 3 * time.Second
	// podMetricsCacheTTL matches how often the metrics server collects new values by default.
	podMetricsCacheTTL = 15 * time.Second
)

func (c *WorkloadCache) SetPodMetrics(ns string, usage map[string]kube.PodMetricsUsage) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.podMetrics[ns] = podMetricsEntry{usage: usage, updatedAt: time.Now()}
}

func (c *WorkloadCache) GetPodMetrics(ns string) (map[string]kube.PodMetricsUsage, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	entry, ok := c.podMetrics[ns]
	return entry.usage, ok && time.Since(entry.updatedAt) <= podMetricsCacheTTL
}

// SetNamespaces stores the namespaces that were requested at the given time, unless ClearNamespaces was
// called since. That does not start a new generation, because it happens on every change of a pod.
func (c *WorkloadCache) SetNamespaces(items []Namespace, requested time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if requested.Before(c.namespacesClearedAt) {
		return
	}
	c.namespaces = slices.Clone(items)
	c.namespacesUpdatedAt = time.Now()
}

func (c *WorkloadCache) ClearNamespaces() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.namespaces = nil
	c.namespacesUpdatedAt = time.Time{}
	c.namespacesClearedAt = time.Now()
}

func (c *WorkloadCache) GetNamespaces() ([]Namespace, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.namespaces == nil {
		return nil, false
	}
	if !c.namespacesUpdatedAt.IsZero() && time.Since(c.namespacesUpdatedAt) > namespaceCacheTTL {
		return nil, false
	}
	return slices.Clone(c.namespaces), true
}

// ============================================================================
// Bootstrapper: Two-Phase Startup Engine
// ============================================================================

// Bootstrapper coordinates fast-path startup and asynchronous Phase 2 warm-up.
type Bootstrapper struct {
	cm            *kube.ClientManager
	emitter       func(eventName string, optionalData ...interface{})
	informers     *kube.InformerManager
	cache         *WorkloadCache
	settingsStore *settings.Store
	bgStarted     bool
	warmUp        sync.WaitGroup
	cancelWarmUp  context.CancelFunc
}

// SetSettingsStore attaches a persistent settings store to restore last context and namespace.
// Like GetInitialState and StopWarmUp, it is not safe for concurrent use: KubeBridge calls them one at a time.
func (b *Bootstrapper) SetSettingsStore(store *settings.Store) {
	b.settingsStore = store
}

// NewBootstrapper creates a new Bootstrapper.
func NewBootstrapper(
	cm *kube.ClientManager,
	emitter func(eventName string, optionalData ...interface{}),
	informers *kube.InformerManager,
	cache *WorkloadCache,
) *Bootstrapper {
	if cache == nil {
		cache = NewWorkloadCache()
	}
	return &Bootstrapper{
		cm:        cm,
		emitter:   emitter,
		informers: informers,
		cache:     cache,
	}
}

// GetInitialState executes the Phase 1 Critical Path and triggers Phase 2 warm-up.
func (b *Bootstrapper) GetInitialState(ctx context.Context) (*InitialBootstrapState, error) {
	start := time.Now()
	slog.Info("GetInitialState called")

	if b.cm == nil {
		slog.Info("GetInitialState returned", "context", "", "namespace", "default", "count", 0)
		return &InitialBootstrapState{
			ActiveContext:   "",
			ActiveNamespace: "default",
			Pods:            make([]PodSummary, 0),
		}, nil
	}

	// 1. Parse Minimal Kubeconfig
	rawConfig, err := b.cm.GetRawConfig()
	if err != nil {
		slog.Warn("GetInitialState: failed to read raw kubeconfig", "error", err)
		if len(rawConfig.Contexts) == 0 { // otherwise it is as it was before it could not be read
			return nil, fmt.Errorf("failed to read kubeconfig: %w", err)
		}
	}

	// The context on screen has to be the one of the client manager, or every change is refused
	currentContext := b.cm.GetCurrentContext()
	use := func(name string) {
		if _, exists := rawConfig.Contexts[name]; !exists || name == currentContext {
			return
		}
		if err := b.cm.SwitchContext(name); err != nil {
			slog.Warn("GetInitialState: failed to switch context; keeping the current one", "context", name, "current", currentContext, "error", err)
			return
		}
		currentContext = name
	}
	// Restore previously selected context and namespace if persisted and still valid
	if b.settingsStore != nil {
		use(b.settingsStore.Get().LastContext)
	}
	if _, exists := rawConfig.Contexts[currentContext]; !exists { // for example without a kubeconfig until now
		use(rawConfig.CurrentContext)
	}

	currentNamespace := "default"
	if ctxEntry := rawConfig.Contexts[currentContext]; ctxEntry != nil && ctxEntry.Namespace != "" {
		currentNamespace = ctxEntry.Namespace
	}
	if b.settingsStore != nil {
		if savedNs := b.settingsStore.GetNamespaceForContext(currentContext); savedNs != "" {
			currentNamespace = savedNs
		}
	}
	b.cm.SetActiveNamespace(currentNamespace)
	k8sNamespace := toK8sNamespace(currentNamespace)

	// 2. Initialize Scoped Clientset strictly for active context
	var clientset *kubernetes.Clientset
	var streaming kubernetes.Interface // nil without a client
	if currentContext != "" {
		cs, err := b.cm.GetClientset()
		if err != nil {
			slog.Warn("GetInitialState: failed to acquire clientset for context", "context", currentContext, "error", err)
		} else {
			clientset = cs
			if cs, err := b.cm.GetStreamingClientsetForContext(currentContext); err == nil {
				streaming = cs
			}
		}
	}
	if b.informers != nil {
		b.informers.UpdateClientset(streaming, currentContext, k8sNamespace) // the warm-up starts them
	}

	// 3. Fetch Active Pods Concurrently
	pods := make([]PodSummary, 0)
	if clientset != nil {
		podCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()

		podList, err := clientset.CoreV1().Pods(k8sNamespace).List(podCtx, metav1.ListOptions{})
		if err != nil {
			slog.Warn("GetInitialState: failed to list pods on critical path", "namespace", currentNamespace, "error", err)
		} else if podList != nil {
			pods = make([]PodSummary, 0, len(podList.Items))
			for i := range podList.Items {
				pods = append(pods, MapPodToSummary(&podList.Items[i]))
			}
			sortPods(pods)
		}
	}

	state := &InitialBootstrapState{
		ActiveContext:   currentContext,
		ActiveNamespace: currentNamespace,
		Pods:            pods,
	}
	slog.Info("GetInitialState returned",
		"duration", time.Since(start).String(),
		"context", currentContext,
		"namespace", currentNamespace,
		"count", len(pods),
	)

	// 4. Trigger Phase 2: Kick off background warm-up goroutines
	b.TriggerPhase2(ctx, currentContext, currentNamespace, clientset)

	return state, nil
}

// TriggerPhase2 spawns background warm-up routines, until it has done so once with a clientset. They end with
// ctx or StopWarmUp.
func (b *Bootstrapper) TriggerPhase2(ctx context.Context, activeContext, activeNamespace string, clientset *kubernetes.Clientset) {
	if b.bgStarted {
		return
	}
	b.StopWarmUp() // the one without a clientset
	b.bgStarted = clientset != nil
	ctx, b.cancelWarmUp = context.WithCancel(ctx)
	b.warmUp.Go(func() { b.runBackgroundWarmUp(ctx, activeContext, activeNamespace, clientset) })
}

// StopWarmUp ends the background warm-up, if it is still running. When it returns, the warm-up emits no more
// events and does not start the informers any more.
func (b *Bootstrapper) StopWarmUp() {
	if b.cancelWarmUp != nil {
		b.cancelWarmUp()
	}
	b.warmUp.Wait()
}

// runBackgroundWarmUp dispatches non-blocking worker goroutines.
func (b *Bootstrapper) runBackgroundWarmUp(ctx context.Context, activeContext, activeNamespace string, clientset *kubernetes.Clientset) {
	bgStart := time.Now()
	slog.Info("[BOOTSTRAP] Phase 2 Background Warm-Up started")

	// 1. Contexts Loader
	b.warmUp.Go(func() { b.loadAllContexts(ctx, activeContext) })

	// If no clientset available, we cannot query cluster resources
	if clientset == nil {
		slog.Warn("[BOOTSTRAP] Phase 2 skipping cluster queries: no active clientset")
		return
	}

	// 2. Namespaces Loader
	b.warmUp.Go(func() { b.loadAllNamespaces(ctx, clientset, activeNamespace) })

	// 3. Auxiliary Workloads & Counts Loader
	b.loadAuxiliaryWorkloads(ctx, clientset, activeNamespace)
	if ctx.Err() != nil {
		slog.Info("[BOOTSTRAP] Phase 2 Background Warm-Up stopped")
		return
	}

	// 4. Informer Bootstrapping: Start SharedInformerFactory watchers ONLY after
	// the initial background list calls complete, preventing initial event bursts from overwhelming IPC channels.
	if b.informers != nil {
		slog.Info("[BOOTSTRAP] Bootstrapping SharedInformerFactory after auxiliary lists completed")
		b.informers.Start()
	}

	slog.Info("[BOOTSTRAP] Phase 2 Background Warm-Up complete", "duration", time.Since(bgStart).String())
}

// loadAllContexts parses all contexts from kubeconfig and emits k8s:contexts:ready.
func (b *Bootstrapper) loadAllContexts(ctx context.Context, activeContext string) {
	slog.Info("loadAllContexts called", "activeContext", activeContext)
	rawConfig, err := b.cm.GetRawConfig()
	if err != nil {
		slog.Warn("loadAllContexts: failed to load kubeconfig for contexts warm-up", "error", err)
		return
	}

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
			IsActive:    name == activeContext,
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

	if ctx.Err() != nil {
		slog.Info("loadAllContexts discarded: context changed while loading")
		return
	}
	if b.emitter != nil {
		b.emitter(EventContextsReady, contexts)
	}

	names := make([]string, 0, len(contexts))
	for _, c := range contexts {
		names = append(names, c.Name)
	}
	slog.Info("loadAllContexts returned", "count", len(contexts), "contexts", names)
}

// loadAllNamespaces queries cluster namespaces, caches them, and emits k8s:namespaces:ready.
func (b *Bootstrapper) loadAllNamespaces(ctx context.Context, cs kubernetes.Interface, activeNamespace string) {
	slog.Info("loadAllNamespaces called", "activeNamespace", activeNamespace)
	cacheGen, requested := b.cache.Generation(), time.Now()
	nsCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	var namespaceNames []string
	var namespaceObjs []Namespace
	nsList, err := cs.CoreV1().Namespaces().List(nsCtx, metav1.ListOptions{})
	if ctx.Err() != nil {
		slog.Info("loadAllNamespaces discarded: context changed while loading")
		return
	}
	if err != nil {
		slog.Warn("loadAllNamespaces: listing cluster namespaces not available or failed; falling back to active namespace", "error", err)
		fallbackNs := activeNamespace
		if fallbackNs == "" || fallbackNs == "all" || fallbackNs == "*" {
			fallbackNs = "default"
		}
		namespaceNames = []string{fallbackNs}
		if fallbackNs != "default" {
			namespaceNames = append(namespaceNames, "default")
		}
		// Do NOT cache fallback namespaces so subsequent calls retry live cluster discovery
		// once the cluster (e.g. Docker Desktop / kind) becomes reachable.
	} else {
		namespaceNames = make([]string, 0, len(nsList.Items))
		namespaceObjs = make([]Namespace, 0, len(nsList.Items))
		for _, ns := range nsList.Items {
			namespaceNames = append(namespaceNames, ns.Name)
			status := NamespaceActive
			if ns.Status.Phase == "Terminating" {
				status = NamespaceTerminating
			}
			createdAt := ns.CreationTimestamp.Time
			namespaceObjs = append(namespaceObjs, Namespace{
				Name:      ns.Name,
				Status:    status,
				Age:       FormatAge(createdAt),
				CreatedAt: createdAt,
			})
		}
		sort.Strings(namespaceNames)
		sort.Slice(namespaceObjs, func(i, j int) bool {
			return namespaceObjs[i].Name < namespaceObjs[j].Name
		})
		if !b.cache.IfCurrent(cacheGen, func() { b.cache.SetNamespaces(namespaceObjs, requested) }) {
			slog.Info("loadAllNamespaces discarded: context changed while loading")
			return
		}
	}

	if b.emitter != nil {
		b.emitter(EventNamespacesReady, namespaceNames)
	}
	slog.Info("loadAllNamespaces returned", "count", len(namespaceNames))
}

// loadAuxiliaryWorkloads queries deployments, statefulsets, jobs, cronjobs, nodes, and services/ingress concurrently.
func (b *Bootstrapper) loadAuxiliaryWorkloads(ctx context.Context, cs kubernetes.Interface, activeNamespace string) {
	slog.Info("loadAuxiliaryWorkloads called", "namespace", activeNamespace)
	cacheGen := b.cache.Generation()
	workloadCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	k8sNs := toK8sNamespace(activeNamespace)

	// For the badges of the sidebar. What can't be listed stays unknown
	counts := map[string]int{
		"deployments":  CountUnknown,
		"statefulsets": CountUnknown,
		"jobs":         CountUnknown,
		"cronjobs":     CountUnknown,
		"nodes":        CountUnknown,
		"services":     CountUnknown,
		"ingresses":    CountUnknown,
	}
	var mu sync.Mutex // guards counts

	g, gCtx := errgroup.WithContext(workloadCtx)

	// 1. Deployments
	g.Go(func() error {
		list, err := cs.AppsV1().Deployments(k8sNs).List(gCtx, metav1.ListOptions{})
		if err != nil {
			slog.Warn("loadAuxiliaryWorkloads: deployments not available or failed", "namespace", activeNamespace, "error", err)
			return nil
		}
		if list != nil {
			summaries := make([]DeploymentSummary, 0, len(list.Items))
			for i := range list.Items {
				summaries = append(summaries, MapDeploymentToSummary(&list.Items[i]))
			}
			mu.Lock()
			counts["deployments"] = len(summaries)
			mu.Unlock()
			b.cache.IfCurrent(cacheGen, func() { b.cache.SetDeployments(k8sNs, summaries) })
		}
		return nil
	})

	// 2. StatefulSets
	g.Go(func() error {
		list, err := cs.AppsV1().StatefulSets(k8sNs).List(gCtx, metav1.ListOptions{})
		if err != nil {
			slog.Warn("loadAuxiliaryWorkloads: statefulsets not available or failed", "namespace", activeNamespace, "error", err)
			return nil
		}
		if list != nil {
			summaries := make([]StatefulSetSummary, 0, len(list.Items))
			for i := range list.Items {
				summaries = append(summaries, MapStatefulSetToSummary(&list.Items[i]))
			}
			mu.Lock()
			counts["statefulsets"] = len(summaries)
			mu.Unlock()
			b.cache.IfCurrent(cacheGen, func() { b.cache.SetStatefulSets(k8sNs, summaries) })
		}
		return nil
	})

	// 3. Jobs
	g.Go(func() error {
		list, err := cs.BatchV1().Jobs(k8sNs).List(gCtx, metav1.ListOptions{})
		if err != nil {
			slog.Warn("loadAuxiliaryWorkloads: jobs not available or failed", "namespace", activeNamespace, "error", err)
			return nil
		}
		if list != nil {
			summaries := make([]JobSummary, 0, len(list.Items))
			for i := range list.Items {
				summaries = append(summaries, MapJobToSummary(&list.Items[i]))
			}
			mu.Lock()
			counts["jobs"] = len(summaries)
			mu.Unlock()
			b.cache.IfCurrent(cacheGen, func() { b.cache.SetJobs(k8sNs, summaries) })
		}
		return nil
	})

	// 4. CronJobs
	g.Go(func() error {
		list, err := cs.BatchV1().CronJobs(k8sNs).List(gCtx, metav1.ListOptions{})
		if err != nil {
			slog.Warn("loadAuxiliaryWorkloads: cronjobs not available or failed", "namespace", activeNamespace, "error", err)
			return nil
		}
		if list != nil {
			summaries := make([]CronJobSummary, 0, len(list.Items))
			for i := range list.Items {
				summaries = append(summaries, MapCronJobToSummary(&list.Items[i]))
			}
			mu.Lock()
			counts["cronjobs"] = len(summaries)
			mu.Unlock()
			b.cache.IfCurrent(cacheGen, func() { b.cache.SetCronJobs(k8sNs, summaries) })
		}
		return nil
	})

	// 5. Nodes (Cluster-scoped)
	g.Go(func() error {
		list, err := cs.CoreV1().Nodes().List(gCtx, metav1.ListOptions{})
		if err != nil {
			slog.Warn("loadAuxiliaryWorkloads: nodes not available or failed", "error", err)
			return nil
		}
		if list != nil {
			summaries := make([]NodeSummary, 0, len(list.Items))
			for i := range list.Items {
				summaries = append(summaries, MapNodeToSummary(&list.Items[i]))
			}
			mu.Lock()
			counts["nodes"] = len(summaries)
			mu.Unlock()
			b.cache.IfCurrent(cacheGen, func() { b.cache.SetNodes(summaries) })
		}
		return nil
	})

	// 6. Services & Ingresses
	g.Go(func() error {
		svcList, err := cs.CoreV1().Services(k8sNs).List(gCtx, metav1.ListOptions{})
		if err != nil {
			slog.Warn("loadAuxiliaryWorkloads: services not available or failed", "namespace", activeNamespace, "error", err)
			return nil
		}
		if svcList != nil {
			summaries := make([]ServiceSummary, 0, len(svcList.Items))
			for i := range svcList.Items {
				summaries = append(summaries, MapServiceToSummary(&svcList.Items[i]))
			}
			mu.Lock()
			counts["services"] = len(summaries)
			mu.Unlock()
			b.cache.IfCurrent(cacheGen, func() { b.cache.SetServices(k8sNs, summaries) })
		}
		return nil
	})

	g.Go(func() error {
		ingList, err := cs.NetworkingV1().Ingresses(k8sNs).List(gCtx, metav1.ListOptions{})
		if err != nil {
			slog.Warn("loadAuxiliaryWorkloads: ingresses not available or failed", "namespace", activeNamespace, "error", err)
			return nil
		}
		if ingList != nil {
			summaries := make([]IngressSummary, 0, len(ingList.Items))
			for i := range ingList.Items {
				summaries = append(summaries, MapIngressToSummary(&ingList.Items[i]))
			}
			mu.Lock()
			counts["ingresses"] = len(summaries)
			mu.Unlock()
			b.cache.IfCurrent(cacheGen, func() { b.cache.SetIngresses(k8sNs, summaries) })
		}
		return nil
	})

	_ = g.Wait()

	if ctx.Err() != nil || b.cache.Generation() != cacheGen {
		slog.Info("loadAuxiliaryWorkloads discarded: context changed while loading", "namespace", activeNamespace)
		return
	}

	if b.emitter != nil {
		b.emitter(EventSidebarCountsUpdated, counts)
	}
	slog.Info("loadAuxiliaryWorkloads returned", "namespace", activeNamespace, "counts", counts)
}

// ============================================================================
// DTO Mapping Helpers
// ============================================================================

// MapPodToSummary converts a raw Kubernetes Pod into our PodSummary DTO.
func MapPodToSummary(pod *corev1.Pod) PodSummary {
	status := DeterminePodStatus(pod)
	readyCount := 0
	restartCount := int32(0)

	for _, cs := range pod.Status.ContainerStatuses {
		if cs.Ready {
			readyCount++
		}
		restartCount += cs.RestartCount
	}
	for _, cs := range pod.Status.InitContainerStatuses {
		restartCount += cs.RestartCount
	}

	totalContainers := len(pod.Spec.Containers)
	containers := make([]string, 0, totalContainers)
	defaultContainer := kube.DefaultContainer(pod)
	for _, c := range pod.Spec.Containers {
		if c.Name == defaultContainer {
			containers = slices.Insert(containers, 0, c.Name) // the UI opens the first one
		} else {
			containers = append(containers, c.Name)
		}
	}

	var initContainers []string
	if len(pod.Spec.InitContainers) > 0 {
		initContainers = make([]string, 0, len(pod.Spec.InitContainers))
		for _, ic := range pod.Spec.InitContainers {
			initContainers = append(initContainers, ic.Name)
		}
	}

	createdAt := pod.CreationTimestamp.Time
	age := FormatAge(createdAt)
	cpuReq, cpuLim, memReq, memLim := kube.CalculateContainerResources(pod.Spec.Containers)

	return PodSummary{
		Name:            pod.Name,
		Namespace:       pod.Namespace,
		Status:          PodPhase(status),
		TotalContainers: totalContainers,
		ReadyContainers: readyCount,
		RestartCount:    restartCount,
		Age:             age,
		CreatedAt:       createdAt,
		IP:              pod.Status.PodIP,
		NodeName:        pod.Spec.NodeName,
		Containers:      containers,
		InitContainers:  initContainers,
		CPURequest:      cpuReq,
		CPULimit:        cpuLim,
		MemoryRequest:   memReq,
		MemoryLimit:     memLim,
	}
}

// DeterminePodStatus evaluates container waiting/terminated reasons to match realistic pod status.
func DeterminePodStatus(pod *corev1.Pod) string {
	if pod.DeletionTimestamp != nil {
		return "Terminating"
	}

	// 1. Check init container statuses
	for _, cs := range pod.Status.InitContainerStatuses {
		if cs.State.Terminated != nil && cs.State.Terminated.ExitCode != 0 {
			if cs.State.Terminated.Reason != "" {
				return "Init:" + cs.State.Terminated.Reason
			}
			return fmt.Sprintf("Init:ExitCode%d", cs.State.Terminated.ExitCode)
		}
		if cs.State.Waiting != nil && cs.State.Waiting.Reason != "" && cs.State.Waiting.Reason != "PodInitializing" {
			return "Init:" + cs.State.Waiting.Reason
		}
	}

	// 2. Check regular container statuses
	// "Completed" only describes the pod when nothing else runs, waits or failed, so it is decided last
	hasRunning, hasCompleted := false, false
	for _, cs := range pod.Status.ContainerStatuses {
		if cs.State.Waiting != nil && cs.State.Waiting.Reason != "" {
			return cs.State.Waiting.Reason
		}
		if cs.State.Terminated != nil {
			if cs.State.Terminated.Reason == "Completed" {
				hasCompleted = true
				continue
			}
			if cs.State.Terminated.Reason != "" {
				return cs.State.Terminated.Reason
			}
			if cs.State.Terminated.ExitCode != 0 {
				return fmt.Sprintf("ExitCode:%d", cs.State.Terminated.ExitCode)
			}
		}
		if cs.State.Running != nil {
			hasRunning = true
		}
	}
	if hasCompleted && !hasRunning {
		return "Completed"
	}

	if pod.Status.Reason != "" {
		return pod.Status.Reason
	}
	phase := string(pod.Status.Phase)
	if phase != "" {
		return phase
	}
	if hasRunning {
		return "Running"
	}
	return "Unknown"
}

// MapDeploymentToSummary converts an apps/v1 Deployment to DeploymentSummary.
func MapDeploymentToSummary(d *appsv1.Deployment) DeploymentSummary {
	totalReplicas := int32(1)
	if d.Spec.Replicas != nil {
		totalReplicas = *d.Spec.Replicas
	}
	readyReplicas := d.Status.ReadyReplicas
	status := "Ready"
	if readyReplicas < totalReplicas {
		if d.Status.UnavailableReplicas > 0 {
			status = "Degraded"
		} else {
			status = "Progressing"
		}
	}
	if totalReplicas == 0 {
		status = "Ready"
	}

	conditions := "Available: True"
	for _, c := range d.Status.Conditions {
		if c.Type == appsv1.DeploymentAvailable && c.Status != corev1.ConditionTrue {
			conditions = fmt.Sprintf("Available: %s (%s)", c.Status, c.Reason)
		}
	}

	return DeploymentSummary{
		Name:          d.Name,
		Namespace:     d.Namespace,
		Status:        status,
		Ready:         fmt.Sprintf("%d/%d", readyReplicas, totalReplicas),
		ReadyReplicas: readyReplicas,
		TotalReplicas: totalReplicas,
		UpToDate:      d.Status.UpdatedReplicas,
		Available:     d.Status.AvailableReplicas,
		Age:           FormatAge(d.CreationTimestamp.Time),
		Conditions:    conditions,
	}
}

// MapStatefulSetToSummary converts an apps/v1 StatefulSet to StatefulSetSummary.
func MapStatefulSetToSummary(s *appsv1.StatefulSet) StatefulSetSummary {
	totalReplicas := int32(1)
	if s.Spec.Replicas != nil {
		totalReplicas = *s.Spec.Replicas
	}
	readyReplicas := s.Status.ReadyReplicas
	status := "Ready"
	if readyReplicas < totalReplicas {
		if readyReplicas == 0 && totalReplicas > 0 {
			status = "Degraded"
		} else {
			status = "Progressing"
		}
	}
	if totalReplicas == 0 {
		status = "Ready"
	}

	return StatefulSetSummary{
		Name:          s.Name,
		Namespace:     s.Namespace,
		Status:        status,
		Ready:         fmt.Sprintf("%d/%d", readyReplicas, totalReplicas),
		ReadyReplicas: readyReplicas,
		TotalReplicas: totalReplicas,
		Age:           FormatAge(s.CreationTimestamp.Time),
		ServiceName:   s.Spec.ServiceName,
	}
}

// MapJobToSummary converts a batch/v1 Job to JobSummary.
func MapJobToSummary(j *batchv1.Job) JobSummary {
	// Only the conditions say a job is over: the counters also move while it still runs or retries
	status := "Running"
	if j.Spec.Suspend != nil && *j.Spec.Suspend {
		status = "Suspended"
	}
	finishedAt := j.Status.CompletionTime
	for _, c := range j.Status.Conditions {
		if c.Status != corev1.ConditionTrue {
			continue
		}
		switch c.Type {
		case batchv1.JobComplete:
			status = "Completed"
		case batchv1.JobFailed:
			status = "Failed"
			finishedAt = &c.LastTransitionTime // failed jobs have no CompletionTime
		}
	}

	completionsReq := int32(1)
	if j.Spec.Completions != nil {
		completionsReq = *j.Spec.Completions
	}
	completions := fmt.Sprintf("%d/%d", j.Status.Succeeded, completionsReq)

	duration := "-"
	if j.Status.StartTime != nil {
		if finishedAt != nil {
			d := finishedAt.Sub(j.Status.StartTime.Time).Round(time.Second)
			duration = d.String()
		} else {
			d := time.Since(j.Status.StartTime.Time).Round(time.Second)
			duration = fmt.Sprintf("%s (running)", d.String())
		}
	}

	image := ""
	if len(j.Spec.Template.Spec.Containers) > 0 {
		image = j.Spec.Template.Spec.Containers[0].Image
	}

	return JobSummary{
		Name:        j.Name,
		Namespace:   j.Namespace,
		Status:      status,
		Completions: completions,
		Duration:    duration,
		Age:         FormatAge(j.CreationTimestamp.Time),
		Image:       image,
	}
}

// MapCronJobToSummary converts a batch/v1 CronJob to CronJobSummary.
func MapCronJobToSummary(cj *batchv1.CronJob) CronJobSummary {
	suspend := false
	if cj.Spec.Suspend != nil {
		suspend = *cj.Spec.Suspend
	}

	lastSchedule := "-"
	if cj.Status.LastScheduleTime != nil {
		lastSchedule = FormatAge(cj.Status.LastScheduleTime.Time) + " ago"
	}

	return CronJobSummary{
		Name:                cj.Name,
		Namespace:           cj.Namespace,
		Schedule:            cj.Spec.Schedule,
		ScheduleDescription: FormatCronScheduleDescription(cj.Spec.Schedule),
		Suspend:             suspend,
		ActiveJobs:          len(cj.Status.Active),
		LastSchedule:        lastSchedule,
		Age:                 FormatAge(cj.CreationTimestamp.Time),
	}
}

// FormatCronScheduleDescription converts common cron strings to human text.
func FormatCronScheduleDescription(schedule string) string {
	switch schedule {
	case "0 * * * *":
		return "Every hour at minute 0"
	case "0 0 * * *":
		return "Every day at midnight"
	case "0 2 * * *":
		return "Every day at 02:00 UTC"
	case "0 0 * * 0":
		return "Every Sunday at midnight"
	case "*/5 * * * *":
		return "Every 5 minutes"
	case "*/15 * * * *":
		return "Every 15 minutes"
	default:
		return fmt.Sprintf("Cron: %s", schedule)
	}
}

// MapNodeToSummary converts a core/v1 Node to NodeSummary.
func MapNodeToSummary(n *corev1.Node) NodeSummary {
	status := "NotReady"
	for _, cond := range n.Status.Conditions {
		if cond.Type == corev1.NodeReady && cond.Status == corev1.ConditionTrue {
			status = "Ready"
			break
		}
	}

	var roles []string
	for k := range n.Labels {
		if strings.HasPrefix(k, "node-role.kubernetes.io/") {
			role := strings.TrimPrefix(k, "node-role.kubernetes.io/")
			if role != "" {
				roles = append(roles, role)
			}
		}
	}
	if len(roles) == 0 {
		if r, ok := n.Labels["kubernetes.io/role"]; ok && r != "" {
			roles = append(roles, r)
		} else {
			roles = append(roles, "worker")
		}
	}
	sort.Strings(roles)

	internalIP := "<none>"
	for _, addr := range n.Status.Addresses {
		if addr.Type == corev1.NodeInternalIP {
			internalIP = addr.Address
			break
		}
	}
	if internalIP == "<none>" && len(n.Status.Addresses) > 0 {
		internalIP = n.Status.Addresses[0].Address
	}

	return NodeSummary{
		Name:       n.Name,
		Status:     status,
		Roles:      strings.Join(roles, ", "),
		Version:    n.Status.NodeInfo.KubeletVersion,
		InternalIP: internalIP,
		OSImage:    n.Status.NodeInfo.OSImage,
		Age:        FormatAge(n.CreationTimestamp.Time),
	}
}

// MapServiceToSummary converts a core/v1 Service to ServiceSummary.
func MapServiceToSummary(s *corev1.Service) ServiceSummary {
	var externalIPs []string
	for _, ing := range s.Status.LoadBalancer.Ingress {
		if ing.IP != "" {
			externalIPs = append(externalIPs, ing.IP)
		} else if ing.Hostname != "" {
			externalIPs = append(externalIPs, ing.Hostname)
		}
	}
	if len(externalIPs) == 0 && len(s.Spec.ExternalIPs) > 0 {
		externalIPs = append(externalIPs, s.Spec.ExternalIPs...)
	}
	extIPStr := "<none>"
	if len(externalIPs) > 0 {
		extIPStr = strings.Join(externalIPs, ", ")
	} else if s.Spec.Type == corev1.ServiceTypeLoadBalancer {
		extIPStr = "<pending>"
	}

	var portStrs []string
	for _, p := range s.Spec.Ports {
		proto := string(p.Protocol)
		if proto == "" {
			proto = "TCP"
		}
		if p.NodePort != 0 {
			portStrs = append(portStrs, fmt.Sprintf("%d:%d/%s", p.Port, p.NodePort, proto))
		} else {
			portStrs = append(portStrs, fmt.Sprintf("%d/%s", p.Port, proto))
		}
	}
	portsStr := "<none>"
	if len(portStrs) > 0 {
		portsStr = strings.Join(portStrs, ", ")
	}

	clusterIP := s.Spec.ClusterIP
	if clusterIP == "" {
		clusterIP = "<none>"
	}

	return ServiceSummary{
		Name:       s.Name,
		Namespace:  s.Namespace,
		Type:       string(s.Spec.Type),
		ClusterIP:  clusterIP,
		ExternalIP: extIPStr,
		Ports:      portsStr,
		Age:        FormatAge(s.CreationTimestamp.Time),
		Selector:   s.Spec.Selector,
	}
}

// MapIngressToSummary converts an Ingress to IngressSummary.
func MapIngressToSummary(ing *networkingv1.Ingress) IngressSummary {
	var hosts []string
	for _, r := range ing.Spec.Rules {
		if r.Host != "" {
			hosts = append(hosts, r.Host)
		}
	}
	hostsStr := "*"
	if len(hosts) > 0 {
		hostsStr = strings.Join(hosts, ", ")
	}
	var endpoints []string
	for _, lb := range ing.Status.LoadBalancer.Ingress {
		if lb.IP != "" {
			endpoints = append(endpoints, lb.IP)
		} else if lb.Hostname != "" {
			endpoints = append(endpoints, lb.Hostname)
		}
	}
	endpointStr := "<none>"
	if len(endpoints) > 0 {
		endpointStr = strings.Join(endpoints, ", ")
	}
	className := "<default>"
	if ing.Spec.IngressClassName != nil && *ing.Spec.IngressClassName != "" {
		className = *ing.Spec.IngressClassName
	}
	return IngressSummary{
		Name:      ing.Name,
		Namespace: ing.Namespace,
		Hosts:     hostsStr,
		Endpoints: endpointStr,
		ClassName: className,
		Age:       FormatAge(ing.CreationTimestamp.Time),
	}
}
