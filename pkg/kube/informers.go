package kube

import (
	"context"
	"log/slog"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/cache"
)

// ResourceChangeEvent represents a lightweight event emitted when a Kubernetes resource changes.
type ResourceChangeEvent struct {
	ResourceType string `json:"resourceType"` // e.g. "pod", "namespace"
	Action       string `json:"action"`       // "add", "update", "delete"
	Name         string `json:"name"`
	Namespace    string `json:"namespace"`
	Phase        string `json:"phase,omitempty"`
	Context      string `json:"context"` // the cluster it happened in
}

// InformerManager manages client-go SharedInformerFactory, registers event handlers
// for real-time resource synchronization, and dispatches debounced cluster refresh events.
type InformerManager struct {
	mu             sync.Mutex
	clientset      kubernetes.Interface
	contextName    string
	emitter        func(eventName string, optionalData ...interface{})
	stopCh         chan struct{}
	refreshCh      chan struct{}
	pods           cache.SharedIndexInformer
	running        bool
	desiredRunning bool
	paused         bool

	namespace        string // the one on screen, "" for all
	clusterForbidden bool   // pods can't be watched in the whole cluster, so only namespace is watched
	podsNamespace    string // what pods covers, "" for all
}

// NewInformerManager creates a new InformerManager. The clientset must have no request timeout, or
// each watch is cut off when it runs out. contextName is the context the clientset belongs to.
func NewInformerManager(clientset kubernetes.Interface, contextName string, emitter func(eventName string, optionalData ...interface{})) *InformerManager {
	return &InformerManager{
		clientset:   clientset,
		contextName: contextName,
		emitter:     emitter,
	}
}

// Start initializes informers for pods and namespaces, launching background watch goroutines
// and the throttled cluster refresh debouncer. If the manager is currently paused (e.g. while
// the computer is asleep or auth is paused), it records the intent and starts upon Resume().
func (im *InformerManager) Start() {
	im.mu.Lock()
	defer im.mu.Unlock()

	im.desiredRunning = true
	if im.paused {
		slog.Debug("[INFORMER] Start deferred while InformerManager is paused")
		return
	}
	im.startLocked()
}

func (im *InformerManager) startLocked() {
	if im.running {
		return
	}
	if im.clientset == nil {
		slog.Debug("[INFORMER] Cannot start InformerManager: clientset is nil")
		return
	}

	im.stopCh = make(chan struct{})
	im.refreshCh = make(chan struct{}, 1)
	im.running = true

	im.podsNamespace = metav1.NamespaceAll
	if im.clusterForbidden {
		im.podsNamespace = im.namespace
	}
	// No resync: it would only repeat what the handlers have already seen
	factory := informers.NewSharedInformerFactoryWithOptions(im.clientset, 0, informers.WithNamespace(im.podsNamespace))

	// A stopped informer can still deliver events after a switch, so the context is fixed here
	contextName := im.contextName
	emitResourceChange := func(event ResourceChangeEvent) {
		event.Context = contextName
		im.emitResourceChange(event)
	}

	// 1. Pod Informer
	podInformer := factory.Core().V1().Pods().Informer()
	im.pods = podInformer
	stopCh := im.stopCh
	// A watch that is refused ends, or it would ask again forever
	podsCtx, stopPods := context.WithCancel(wait.ContextForChannel(stopCh))
	_ = podInformer.SetWatchErrorHandlerWithContext(func(ctx context.Context, r *cache.Reflector, err error) {
		cache.DefaultWatchErrorHandler(ctx, r, err)
		if apierrors.IsForbidden(err) {
			stopPods()
			im.podsForbidden(stopCh)
		}
	})
	_, _ = podInformer.AddEventHandler(cache.ResourceEventHandlerFuncs{
		AddFunc: func(obj interface{}) {
			pod, ok := obj.(*corev1.Pod)
			if !ok || pod == nil {
				return
			}
			emitResourceChange(ResourceChangeEvent{
				ResourceType: "pod",
				Action:       "add",
				Name:         pod.Name,
				Namespace:    pod.Namespace,
				Phase:        string(pod.Status.Phase),
			})
			im.scheduleRefresh()
		},
		UpdateFunc: func(oldObj, newObj interface{}) {
			oldPod, okOld := oldObj.(*corev1.Pod)
			newPod, okNew := newObj.(*corev1.Pod)
			if !okOld || !okNew || oldPod == nil || newPod == nil {
				return
			}
			// Only emit if meaningful state changed (ResourceVersion, Phase, or DeletionTimestamp)
			if oldPod.ResourceVersion != newPod.ResourceVersion ||
				oldPod.Status.Phase != newPod.Status.Phase ||
				(oldPod.DeletionTimestamp == nil && newPod.DeletionTimestamp != nil) {
				phase := string(newPod.Status.Phase)
				if newPod.DeletionTimestamp != nil {
					phase = "Terminating"
				}
				emitResourceChange(ResourceChangeEvent{
					ResourceType: "pod",
					Action:       "update",
					Name:         newPod.Name,
					Namespace:    newPod.Namespace,
					Phase:        phase,
				})
				im.scheduleRefresh()
			}
		},
		DeleteFunc: func(obj interface{}) {
			var pod *corev1.Pod
			switch t := obj.(type) {
			case *corev1.Pod:
				pod = t
			case cache.DeletedFinalStateUnknown:
				if p, ok := t.Obj.(*corev1.Pod); ok {
					pod = p
				}
			}
			if pod == nil {
				return
			}
			emitResourceChange(ResourceChangeEvent{
				ResourceType: "pod",
				Action:       "delete",
				Name:         pod.Name,
				Namespace:    pod.Namespace,
				Phase:        "Terminated",
			})
			im.scheduleRefresh()
		},
	})

	// 2. Namespace Informer
	nsInformer := factory.Core().V1().Namespaces().Informer()
	namespacesCtx, stopNamespaces := context.WithCancel(wait.ContextForChannel(stopCh))
	_ = nsInformer.SetWatchErrorHandlerWithContext(func(ctx context.Context, r *cache.Reflector, err error) {
		cache.DefaultWatchErrorHandler(ctx, r, err)
		if apierrors.IsForbidden(err) {
			stopNamespaces()
		}
	})
	_, _ = nsInformer.AddEventHandler(cache.ResourceEventHandlerFuncs{
		AddFunc: func(obj interface{}) {
			ns, ok := obj.(*corev1.Namespace)
			if !ok || ns == nil {
				return
			}
			emitResourceChange(ResourceChangeEvent{
				ResourceType: "namespace",
				Action:       "add",
				Name:         ns.Name,
				Namespace:    "",
			})
			im.scheduleRefresh()
		},
		DeleteFunc: func(obj interface{}) {
			var ns *corev1.Namespace
			switch t := obj.(type) {
			case *corev1.Namespace:
				ns = t
			case cache.DeletedFinalStateUnknown:
				if n, ok := t.Obj.(*corev1.Namespace); ok {
					ns = n
				}
			}
			if ns == nil {
				return
			}
			emitResourceChange(ResourceChangeEvent{
				ResourceType: "namespace",
				Action:       "delete",
				Name:         ns.Name,
				Namespace:    "",
			})
			im.scheduleRefresh()
		},
	})

	// Start informers
	go podInformer.RunWithContext(podsCtx)
	go nsInformer.RunWithContext(namespacesCtx)

	// Start 500ms debouncing loop for cluster refresh events
	go im.debounceLoop(im.stopCh, im.refreshCh)

	slog.Info("[INFORMER] Started SharedInformerFactory for active cluster")
}

// podsForbidden is told that the pod watch was refused and has ended. If that was for the whole cluster, the
// namespace on screen is watched instead, which the user may still have access to.
// stopCh tells which run was refused, as that one can be over by now.
func (im *InformerManager) podsForbidden(stopCh chan struct{}) {
	im.mu.Lock()
	defer im.mu.Unlock()
	if im.stopCh != stopCh {
		return
	}
	im.pods = nil // no longer kept up to date
	if im.clusterForbidden {
		return
	}
	slog.Info("[INFORMER] Not allowed to watch all pods; watching the chosen namespace", "namespace", im.namespace)
	im.clusterForbidden = true
	im.restartForNamespaceLocked()
}

// SetNamespace tells which namespace is on screen ("" for all).
func (im *InformerManager) SetNamespace(namespace string) {
	im.mu.Lock()
	defer im.mu.Unlock()
	im.namespace = namespace
	im.restartForNamespaceLocked()
}

func (im *InformerManager) restartForNamespaceLocked() {
	if im.running && im.clusterForbidden && im.podsNamespace != im.namespace {
		im.stopLocked()
		im.startLocked()
	}
}

// Stop terminates all running informers and cleanup channels.
func (im *InformerManager) Stop() {
	im.mu.Lock()
	defer im.mu.Unlock()

	im.desiredRunning = false
	im.stopLocked()
}

func (im *InformerManager) stopLocked() {
	if !im.running {
		return
	}

	im.running = false
	im.pods = nil
	if im.stopCh != nil {
		close(im.stopCh)
		im.stopCh = nil
	}
	slog.Info("[INFORMER] Stopped SharedInformerFactory")
}

// Pause temporarily halts running informers (e.g. during system sleep or paused auth)
// without losing track of whether informers should restart when Resume is called.
func (im *InformerManager) Pause() {
	im.mu.Lock()
	defer im.mu.Unlock()

	if im.paused {
		return
	}
	im.paused = true
	if im.running {
		im.stopLocked()
		slog.Info("[INFORMER] Paused SharedInformerFactory")
	}
}

// Resume restarts informers if they were previously started and are currently paused.
func (im *InformerManager) Resume() {
	im.mu.Lock()
	defer im.mu.Unlock()

	if !im.paused {
		return
	}
	im.paused = false
	if im.desiredRunning && im.clientset != nil {
		slog.Info("[INFORMER] Resuming SharedInformerFactory")
		im.startLocked()
	}
}

// IsRunning reports whether informers are currently active.
func (im *InformerManager) IsRunning() bool {
	im.mu.Lock()
	defer im.mu.Unlock()
	return im.running
}

// IsPaused reports whether informers are currently paused.
func (im *InformerManager) IsPaused() bool {
	im.mu.Lock()
	defer im.mu.Unlock()
	return im.paused
}

// UpdateClientset moves to another cluster and the namespace on screen there, restarting informers if not
// paused. See NewInformerManager and SetNamespace.
func (im *InformerManager) UpdateClientset(newClientset kubernetes.Interface, contextName, namespace string) {
	im.mu.Lock()
	defer im.mu.Unlock()

	im.stopLocked()
	im.clientset = newClientset
	im.contextName = contextName
	im.namespace = namespace
	im.clusterForbidden = false
	if newClientset != nil {
		im.desiredRunning = true
		if !im.paused {
			im.startLocked()
		}
	} else {
		im.desiredRunning = false
	}
}

// ListPods returns the watched pods of namespace ("" for all). ok is false when there is no complete
// copy, for example while starting up or when only another namespace is watched.
// The pods are shared, so callers must not change them.
func (im *InformerManager) ListPods(namespace string) (pods []*corev1.Pod, ok bool) {
	im.mu.Lock()
	informer, covered := im.pods, im.podsNamespace
	im.mu.Unlock()
	if informer == nil || !informer.HasSynced() || (covered != metav1.NamespaceAll && covered != namespace) {
		return nil, false
	}
	_ = cache.ListAllByNamespace(informer.GetIndexer(), namespace, labels.Everything(), func(obj interface{}) {
		if pod, isPod := obj.(*corev1.Pod); isPod {
			pods = append(pods, pod)
		}
	})
	return pods, true
}

func (im *InformerManager) emitResourceChange(event ResourceChangeEvent) {
	if im.emitter != nil {
		im.emitter("k8s:resource:changed", event)
	}
}

func (im *InformerManager) scheduleRefresh() {
	im.mu.Lock()
	ch := im.refreshCh
	running := im.running
	im.mu.Unlock()

	if !running || ch == nil {
		return
	}

	select {
	case ch <- struct{}{}:
	default:
	}
}

// debounceLoop asks for one refresh for all changes within 500ms. It does not wait for a quiet moment, as a
// busy cluster has none.
func (im *InformerManager) debounceLoop(stopCh <-chan struct{}, refreshCh <-chan struct{}) {
	for {
		select {
		case <-stopCh:
			return
		case <-refreshCh:
		}
		select {
		case <-stopCh:
			return
		case <-time.After(500 * time.Millisecond):
		}
		select {
		case <-refreshCh: // this refresh covers what changed meanwhile
		default:
		}
		if im.emitter != nil {
			im.emitter("k8s:cluster:refresh", nil)
		}
	}
}
