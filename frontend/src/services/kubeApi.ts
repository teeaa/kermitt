import * as KubeBridge from "../../wailsjs/go/ipc/KubeBridge";
import { ipc } from "../../wailsjs/go/models";
import { EventsOn } from "../../wailsjs/runtime/runtime";

export interface LogPayload {
  streamId: string;
  timestamp?: string;
  line: string;
  podName?: string;
  containerName: string;
  isStderr: boolean;
}

export interface ResourceChangeEvent {
  resourceType: string;
  action: "add" | "update" | "delete";
  name: string;
  namespace: string;
  phase?: string;
}

// Helper to resolve active Wails IPC bridge
const getBridge = () => {
  if (typeof window !== "undefined") {
    return KubeBridge;
  }
  return null;
};

// Helper to detect if running within the Wails desktop WebView environment
const isWailsEnvironment = (): boolean => {
  return typeof window !== "undefined";
};

// ============================================================================
// Centralized Lossless Log Stream Dispatcher
// Buffers early events emitted while StartLogStream is in-flight so no initial
// tail lines are lost between backend stream start and frontend subscription.
// ============================================================================

type LogStreamHandlers = {
  onLine: (payload: LogPayload) => void;
  onEnd?: (reason: string, streamId?: string) => void;
  onError?: (err: any, streamId?: string) => void;
};

type BufferedLogStreamEvent =
  | { kind: "line"; payload: LogPayload }
  | { kind: "end"; reason: string }
  | { kind: "error"; err: any };

const logStreamSubscribers = new Map<string, Set<LogStreamHandlers>>();
const earlyLogEventBuffer = new Map<string, BufferedLogStreamEvent[]>();
let pendingLogStreamStarts = 0;
let globalLogDispatcherUnsubs: (() => void)[] | null = null;

function ensureGlobalLogDispatcher() {
  if (globalLogDispatcherUnsubs || !isWailsEnvironment()) return;

  const pushEarly = (streamId: string, ev: BufferedLogStreamEvent) => {
    if (pendingLogStreamStarts <= 0) return;
    let buf = earlyLogEventBuffer.get(streamId);
    if (!buf) {
      buf = [];
      earlyLogEventBuffer.set(streamId, buf);
    }
    buf.push(ev);
  };

  const unsubs: (() => void)[] = [];

  unsubs.push(
    EventsOn("k8s:log:data", (data: any) => {
      const payload = data as LogPayload;
      if (!payload || !payload.streamId) return;
      const handlers = logStreamSubscribers.get(payload.streamId);
      if (handlers && handlers.size > 0) {
        handlers.forEach((h) => h.onLine(payload));
      } else {
        pushEarly(payload.streamId, { kind: "line", payload });
      }
    })
  );

  unsubs.push(
    EventsOn("k8s:log:end", (data: any) => {
      const streamId = data?.streamId;
      if (!streamId) return;
      const reason = data?.reason || "ended";
      const handlers = logStreamSubscribers.get(streamId);
      if (handlers && handlers.size > 0) {
        handlers.forEach((h) => h.onEnd?.(reason, streamId));
      } else {
        pushEarly(streamId, { kind: "end", reason });
      }
    })
  );

  unsubs.push(
    EventsOn("k8s:log:error", (data: any) => {
      const streamId = data?.streamId;
      if (!streamId) return;
      const rawErr = data?.error;
      const errMsg =
        typeof rawErr === "string"
          ? rawErr
          : rawErr?.details || rawErr?.message || data?.message || "Stream encountered an error";
      const errObj = { error: errMsg, message: errMsg };
      const handlers = logStreamSubscribers.get(streamId);
      if (handlers && handlers.size > 0) {
        handlers.forEach((h) => h.onError?.(errObj, streamId));
      } else {
        pushEarly(streamId, { kind: "error", err: errObj });
      }
    })
  );

  globalLogDispatcherUnsubs = unsubs;
}

function maybeTeardownGlobalLogDispatcher() {
  if (
    logStreamSubscribers.size === 0 &&
    pendingLogStreamStarts === 0 &&
    globalLogDispatcherUnsubs
  ) {
    globalLogDispatcherUnsubs.forEach((unsub) => unsub());
    globalLogDispatcherUnsubs = null;
    earlyLogEventBuffer.clear();
  }
}

function registerLogStreamHandlers(
  streamId: string,
  handlers: LogStreamHandlers
): () => void {
  ensureGlobalLogDispatcher();
  let set = logStreamSubscribers.get(streamId);
  if (!set) {
    set = new Set();
    logStreamSubscribers.set(streamId, set);
  }
  set.add(handlers);

  return () => {
    const existing = logStreamSubscribers.get(streamId);
    if (existing) {
      existing.delete(handlers);
      if (existing.size === 0) {
        logStreamSubscribers.delete(streamId);
      }
    }
    earlyLogEventBuffer.delete(streamId);
    maybeTeardownGlobalLogDispatcher();
  };
}

// ============================================================================
// Service API Layer (Live Backend IPC)
// ============================================================================

export const kubeApi = {
  /**
   * Fast-path startup: returns active context, active namespace, and active pods immediately (<300ms)
   * while triggering asynchronous background Phase 2 warm-up.
   */
  getInitialState: async (): Promise<ipc.InitialBootstrapState> => {
    console.debug("[IPC-REQ] Calling GetInitialState");
    try {
      const bridge = getBridge();
      if (!bridge || typeof (bridge as any).GetInitialState !== "function") {
        console.debug("[IPC] Non-Wails environment or GetInitialState missing; returning fallback");
        return new ipc.InitialBootstrapState({
          activeContext: "",
          activeNamespace: "default",
          pods: [],
        });
      }
      const res = await (bridge as any).GetInitialState();
      console.debug("[IPC-RESP] GetInitialState received:", res);
      return res;
    } catch (err) {
      console.error("[IPC-ERR] GetInitialState call failed:", err);
      throw err;
    }
  },

  /**
   * Fetches all available Kubernetes contexts from kubeconfig
   */
  getContexts: async (): Promise<ipc.KubeContext[]> => {
    console.debug("[IPC-REQ] Calling GetContexts");
    try {
      const bridge = getBridge();
      if (!bridge) {
        console.debug("[IPC] Non-Wails environment; returning empty contexts");
        return [];
      }
      const res = await bridge.GetContexts();
      const safeContexts = Array.isArray(res) ? res : [];
      console.debug("[IPC-RESP] GetContexts received:", safeContexts);
      return safeContexts;
    } catch (err) {
      console.error("[IPC-ERR] GetContexts call failed:", err);
      throw err;
    }
  },

  /**
   * Switches the active Kubernetes context
   */
  switchContext: async (contextName: string): Promise<void> => {
    console.debug("[IPC-REQ] Calling SwitchContext:", { contextName });
    try {
      const bridge = getBridge();
      if (bridge) {
        await bridge.SwitchContext(contextName);
      }
      console.debug("[IPC-RESP] SwitchContext succeeded for:", contextName);
    } catch (err) {
      console.error("[IPC-ERR] SwitchContext call failed:", err);
      throw err;
    }
  },

  /**
   * Sets the active namespace in session memory and triggers cluster refresh
   */
  setNamespace: async (namespace: string): Promise<void> => {
    console.debug("[IPC-REQ] Calling SetNamespace:", { namespace });
    try {
      const bridge = getBridge();
      if (bridge && (bridge as any).SetNamespace) {
        await (bridge as any).SetNamespace(namespace);
      }
      console.debug("[IPC-RESP] SetNamespace succeeded for:", namespace);
    } catch (err) {
      console.error("[IPC-ERR] SetNamespace call failed:", err);
      throw err;
    }
  },

  /**
   * Retrieves all namespaces for the active cluster
   */
  getNamespaces: async (): Promise<ipc.Namespace[]> => {
    console.debug("[IPC-REQ] Calling GetNamespaces");
    try {
      const bridge = getBridge();
      if (!bridge) {
        console.debug("[IPC] Non-Wails environment; returning empty namespaces");
        return [];
      }
      const res = await bridge.GetNamespaces();
      const safeNamespaces = Array.isArray(res) ? res : [];
      console.debug("[IPC-RESP] GetNamespaces received:", safeNamespaces);
      return safeNamespaces;
    } catch (err) {
      console.error("[IPC-ERR] GetNamespaces call failed:", err);
      throw err;
    }
  },

  /**
   * Retrieves all pods (filtered by namespace if specified, or all namespaces if empty)
   */
  getPods: async (namespace: string): Promise<ipc.PodSummary[]> => {
    console.debug("[IPC-REQ] Calling GetPods:", { namespace });
    try {
      const bridge = getBridge();
      if (!bridge) {
        console.debug("[IPC] Non-Wails environment; returning empty pods");
        return [];
      }
      const res = await bridge.GetPods(namespace);
      const safePods = Array.isArray(res) ? res : [];
      console.debug("[IPC-RESP] GetPods received:", safePods);
      return safePods;
    } catch (err) {
      console.error("[IPC-ERR] GetPods call failed:", err);
      throw err;
    }
  },

  /**
   * Retrieves all deployments (filtered by namespace if specified, or all namespaces if empty)
   */
  getDeployments: async (namespace: string): Promise<ipc.DeploymentSummary[]> => {
    console.debug("[IPC-REQ] Calling GetDeployments:", { namespace });
    try {
      const bridge = getBridge();
      if (!bridge) {
        console.debug("[IPC] Non-Wails environment; returning empty deployments");
        return [];
      }
      const res = await bridge.GetDeployments(namespace);
      const safeDeployments = Array.isArray(res) ? res : [];
      console.debug("[IPC-RESP] GetDeployments received:", safeDeployments);
      return safeDeployments;
    } catch (err) {
      console.error("[IPC-ERR] GetDeployments call failed:", err);
      throw err;
    }
  },

  /**
   * Retrieves all statefulsets (filtered by namespace if specified, or all namespaces if empty)
   */
  getStatefulSets: async (namespace: string): Promise<ipc.StatefulSetSummary[]> => {
    console.debug("[IPC-REQ] Calling GetStatefulSets:", { namespace });
    try {
      const bridge = getBridge();
      if (!bridge) {
        console.debug("[IPC] Non-Wails environment; returning empty statefulsets");
        return [];
      }
      const res = await bridge.GetStatefulSets(namespace);
      const safeStatefulSets = Array.isArray(res) ? res : [];
      console.debug("[IPC-RESP] GetStatefulSets received:", safeStatefulSets);
      return safeStatefulSets;
    } catch (err) {
      console.error("[IPC-ERR] GetStatefulSets call failed:", err);
      throw err;
    }
  },

  /**
   * Retrieves all jobs (filtered by namespace if specified, or all namespaces if empty)
   */
  getJobs: async (namespace: string): Promise<ipc.JobSummary[]> => {
    console.debug("[IPC-REQ] Calling GetJobs:", { namespace });
    try {
      const bridge = getBridge();
      if (!bridge) {
        console.debug("[IPC] Non-Wails environment; returning empty jobs");
        return [];
      }
      const res = await bridge.GetJobs(namespace);
      const safeJobs = Array.isArray(res) ? res : [];
      console.debug("[IPC-RESP] GetJobs received:", safeJobs);
      return safeJobs;
    } catch (err) {
      console.error("[IPC-ERR] GetJobs call failed:", err);
      throw err;
    }
  },

  /**
   * Retrieves all cronjobs (filtered by namespace if specified, or all namespaces if empty)
   */
  getCronJobs: async (namespace: string): Promise<ipc.CronJobSummary[]> => {
    console.debug("[IPC-REQ] Calling GetCronJobs:", { namespace });
    try {
      const bridge = getBridge();
      if (!bridge) {
        console.debug("[IPC] Non-Wails environment; returning empty cronjobs");
        return [];
      }
      const res = await bridge.GetCronJobs(namespace);
      const safeCronJobs = Array.isArray(res) ? res : [];
      console.debug("[IPC-RESP] GetCronJobs received:", safeCronJobs);
      return safeCronJobs;
    } catch (err) {
      console.error("[IPC-ERR] GetCronJobs call failed:", err);
      throw err;
    }
  },

  /**
   * Triggers an immediate manual run of a CronJob
   */
  triggerCronJob: async (
    contextName: string,
    namespace: string,
    cronJobName: string
  ): Promise<ipc.JobSummary | null> => {
    console.debug("[IPC-REQ] Calling TriggerCronJob:", { contextName, namespace, cronJobName });
    try {
      const bridge = getBridge();
      if (!bridge) {
        return null;
      }
      const res = await bridge.TriggerCronJob(contextName, namespace, cronJobName);
      console.debug("[IPC-RESP] TriggerCronJob received:", res);
      return res;
    } catch (err) {
      console.error("[IPC-ERR] TriggerCronJob call failed:", err);
      throw err;
    }
  },

  /**
   * Clones and reruns an existing Job
   */
  rerunJob: async (
    contextName: string,
    namespace: string,
    jobName: string
  ): Promise<ipc.JobSummary | null> => {
    console.debug("[IPC-REQ] Calling RerunJob:", { contextName, namespace, jobName });
    try {
      const bridge = getBridge();
      if (!bridge) {
        return null;
      }
      const res = await bridge.RerunJob(contextName, namespace, jobName);
      console.debug("[IPC-RESP] RerunJob received:", res);
      return res;
    } catch (err) {
      console.error("[IPC-ERR] RerunJob call failed:", err);
      throw err;
    }
  },

  /**
   * Retrieves detailed container state for a pod
   */
  getContainerDetails: async (
    namespace: string,
    podName: string
  ): Promise<ipc.ContainerDetail[]> => {
    console.debug("[IPC-REQ] Calling GetContainerDetails:", { namespace, podName });
    try {
      const bridge = getBridge();
      if (!bridge) {
        return [];
      }
      const res = await bridge.GetContainerDetails(namespace, podName);
      const safeDetails = Array.isArray(res) ? res : [];
      console.debug("[IPC-RESP] GetContainerDetails received:", safeDetails);
      return safeDetails;
    } catch (err) {
      console.error("[IPC-ERR] GetContainerDetails call failed:", err);
      throw err;
    }
  },

  /**
   * Initiates a live log stream session
   */
  startLogStream: async (
    req: ipc.LogStreamRequest,
    _onLogLine?: (line: LogPayload) => void
  ): Promise<string> => {
    console.debug("[IPC-REQ] Calling StartLogStream:", {
      namespace: req.namespace,
      podName: req.podName,
      containerName: req.containerName,
      follow: req.follow,
    });
    try {
      const bridge = getBridge();
      if (!bridge) {
        console.debug("[IPC] Non-Wails environment; cannot stream logs");
        return "";
      }
      const streamId = await bridge.StartLogStream(req);
      console.debug("[IPC-RESP] StartLogStream session started:", { streamId });
      return streamId;
    } catch (err) {
      console.error("[IPC-ERR] StartLogStream failed:", err);
      throw err;
    }
  },

  /**
   * Stops an active log stream session.
   * It is idempotent: stopping an already-concluded or non-existent stream succeeds silently.
   */
  stopLogStream: async (streamId: string): Promise<void> => {
    console.debug("[IPC-REQ] Calling StopLogStream:", { streamId });
    try {
      const bridge = getBridge();
      if (bridge) {
        await bridge.StopLogStream(streamId);
      }
      console.debug("[IPC-RESP] StopLogStream terminated session:", { streamId });
    } catch (err) {
      console.debug("[IPC-DEBUG] StopLogStream called on inactive or concluded session:", { streamId, err });
    }
  },

  /**
   * Starts a log stream and subscribes to it atomically without losing any
   * initial lines emitted before StartLogStream resolves over IPC.
   */
  startAndSubscribeLogStream: async (
    req: ipc.LogStreamRequest,
    onLine: (payload: LogPayload) => void,
    onEnd?: (reason: string, streamId?: string) => void,
    onError?: (err: any, streamId?: string) => void
  ): Promise<{ streamId: string; unsubscribe: () => void }> => {
    ensureGlobalLogDispatcher();
    pendingLogStreamStarts++;

    try {
      const streamId = await kubeApi.startLogStream(req);
      if (!streamId) {
        throw new Error(`Failed to initialize stream session for ${req.podName}`);
      }

      const handlers: LogStreamHandlers = { onLine, onEnd, onError };
      const unsubscribe = registerLogStreamHandlers(streamId, handlers);

      const buffered = earlyLogEventBuffer.get(streamId);
      if (buffered && buffered.length > 0) {
        earlyLogEventBuffer.delete(streamId);
        for (const ev of buffered) {
          if (ev.kind === "line") {
            handlers.onLine(ev.payload);
          } else if (ev.kind === "end") {
            handlers.onEnd?.(ev.reason, streamId);
          } else if (ev.kind === "error") {
            handlers.onError?.(ev.err, streamId);
          }
        }
      }

      return { streamId, unsubscribe };
    } finally {
      pendingLogStreamStarts = Math.max(0, pendingLogStreamStarts - 1);
      if (pendingLogStreamStarts === 0) {
        earlyLogEventBuffer.clear();
      }
      maybeTeardownGlobalLogDispatcher();
    }
  },

  /**
   * Subscribes to a specific log stream by stream ID
   */
  subscribeToStream: (
    streamId: string,
    onLine: (payload: LogPayload) => void,
    onEnd?: (reason: string, streamId?: string) => void,
    onError?: (err: any, streamId?: string) => void
  ): (() => void) => {
    if (isWailsEnvironment()) {
      return registerLogStreamHandlers(streamId, { onLine, onEnd, onError });
    }
    return () => {};
  },

  /**
   * Subscribes to global log stream events emitted by the backend
   */
  subscribeToLogs: (callback: (payload: LogPayload) => void): (() => void) => {
    if (isWailsEnvironment()) {
      return EventsOn("k8s:log:data", (data: any) => {
        callback(data as LogPayload);
      });
    }
    return () => {};
  },

  /**
   * Subscribes to real-time cluster state refresh signals (debounced informers)
   */
  subscribeToClusterRefresh: (callback: () => void): (() => void) => {
    if (isWailsEnvironment()) {
      return EventsOn("k8s:cluster:refresh", () => {
        callback();
      });
    }
    return () => {};
  },

  /**
   * Subscribes to individual resource lifecycle events (add, update, delete)
   */
  subscribeToResourceChanges: (
    callback: (event: ResourceChangeEvent) => void
  ): (() => void) => {
    if (isWailsEnvironment()) {
      return EventsOn("k8s:resource:changed", (data: any) => {
        callback(data as ResourceChangeEvent);
      });
    }
    return () => {};
  },

  /**
   * Deletes a pod (optionally with grace period 0 for force termination)
   */
  deletePod: async (
    contextName: string,
    namespace: string,
    podName: string,
    gracePeriodSeconds?: number
  ): Promise<void> => {
    console.debug("[IPC-REQ] Calling DeletePod:", { contextName, namespace, podName, gracePeriodSeconds });
    try {
      const bridge = getBridge();
      if (bridge) {
        await bridge.DeletePod(contextName, namespace, podName, gracePeriodSeconds ?? null);
      }
      console.debug("[IPC-RESP] DeletePod succeeded for:", { namespace, podName });
    } catch (err) {
      console.error("[IPC-ERR] DeletePod call failed:", err);
      throw err;
    }
  },

  /**
   * Gracefully restarts a controller-managed pod; pods without a controller are refused
   */
  restartPod: async (contextName: string, namespace: string, podName: string): Promise<void> => {
    console.debug("[IPC-REQ] Calling RestartPod:", { contextName, namespace, podName });
    try {
      const bridge = getBridge();
      if (bridge) {
        await bridge.RestartPod(contextName, namespace, podName);
      }
      console.debug("[IPC-RESP] RestartPod succeeded for:", { namespace, podName });
    } catch (err) {
      console.error("[IPC-ERR] RestartPod call failed:", err);
      throw err;
    }
  },

  /**
   * Finds the latest created pod for a batch/v1 Job
   */
  getJobLatestPod: async (namespace: string, jobName: string): Promise<ipc.PodSummary | null> => {
    console.debug("[IPC-REQ] Calling GetJobLatestPod:", { namespace, jobName });
    try {
      const bridge = getBridge();
      if (!bridge) {
        return null;
      }
      const res = await bridge.GetJobLatestPod(namespace, jobName);
      console.debug("[IPC-RESP] GetJobLatestPod received:", res);
      return res;
    } catch (err) {
      console.error("[IPC-ERR] GetJobLatestPod call failed:", err);
      throw err;
    }
  },

  /**
   * Retrieves active matching pods for a workload controller (Deployment, StatefulSet, DaemonSet, Job, or Pod)
   */
  getControllerPods: async (
    namespace: string,
    kind: string,
    name: string
  ): Promise<ipc.PodSummary[]> => {
    console.debug("[IPC-REQ] Calling GetControllerPods:", { namespace, kind, name });
    try {
      const bridge = getBridge();
      if (!bridge) {
        return [];
      }
      const res = await bridge.GetControllerPods(namespace, kind, name);
      const safePods = Array.isArray(res) ? res : [];
      console.debug("[IPC-RESP] GetControllerPods received:", safePods);
      return safePods;
    } catch (err) {
      console.error("[IPC-ERR] GetControllerPods call failed:", err);
      throw err;
    }
  },


  /**
   * Retrieves high-level cluster metrics
   */
  getClusterOverview: async (): Promise<ipc.ClusterOverview> => {
    console.debug("[IPC-REQ] Calling GetClusterOverview");
    try {
      const bridge = getBridge();
      if (!bridge) {
        return new ipc.ClusterOverview({
          contextName: "",
          nodeCount: 0,
          namespaceCount: 0,
          podCount: 0,
          runningPods: 0,
          pendingPods: 0,
          failedPods: 0,
        });
      }
      const res = await bridge.GetClusterOverview();
      console.debug("[IPC-RESP] GetClusterOverview received:", res);
      return res;
    } catch (err) {
      console.error("[IPC-ERR] GetClusterOverview failed:", err);
      throw err;
    }
  },

  /**
   * Retrieves live cluster connectivity, latency, endpoint URL, and server version
   */
  getClusterHealthInfo: async (): Promise<ipc.ClusterHealthInfo> => {
    console.debug("[IPC-REQ] Calling GetClusterHealthInfo");
    try {
      const bridge = getBridge();
      if (!bridge) {
        return new ipc.ClusterHealthInfo({
          endpoint: "",
          serverVersion: "",
          latencyMs: 0,
          authIdentity: "",
          status: "disconnected",
        });
      }
      const res = await bridge.GetClusterHealthInfo();
      console.debug("[IPC-RESP] GetClusterHealthInfo received:", res);
      return res;
    } catch (err) {
      console.error("[IPC-ERR] GetClusterHealthInfo failed:", err);
      return new ipc.ClusterHealthInfo({
        endpoint: "",
        serverVersion: "",
        latencyMs: 0,
        authIdentity: "",
        status: "disconnected",
        error: (err as any)?.message || "Failed to query health info",
      });
    }
  },

  /**
   * Retrieves all log lines currently stored in the Go backend application buffer.
   */
  getApplicationLogs: async (): Promise<string[]> => {
    console.debug("[IPC-REQ] Calling GetApplicationLogs");
    try {
      const bridge = getBridge();
      if (bridge && typeof bridge.GetApplicationLogs === "function") {
        const res = await bridge.GetApplicationLogs();
        return Array.isArray(res) ? res : [];
      }
      return [];
    } catch (err) {
      console.error("[IPC-ERR] GetApplicationLogs failed:", err);
      return [];
    }
  },

  /**
   * Clears the Go backend application buffer.
   */
  clearApplicationLogs: async (): Promise<void> => {
    console.debug("[IPC-REQ] Calling ClearApplicationLogs");
    try {
      const bridge = getBridge();
      if (bridge && typeof bridge.ClearApplicationLogs === "function") {
        await bridge.ClearApplicationLogs();
      }
    } catch (err) {
      console.error("[IPC-ERR] ClearApplicationLogs failed:", err);
    }
  },

  /**
   * Retrieves all cluster nodes
   */
  getNodes: async (): Promise<ipc.NodeSummary[]> => {
    console.debug("[IPC-REQ] Calling GetNodes");
    try {
      const bridge = getBridge();
      if (!bridge) return [];
      const res = await bridge.GetNodes();
      return Array.isArray(res) ? res : [];
    } catch (err) {
      console.error("[IPC-ERR] GetNodes failed:", err);
      throw err;
    }
  },

  /**
   * Retrieves services for namespace (or all)
   */
  getServices: async (namespace: string): Promise<ipc.ServiceSummary[]> => {
    console.debug("[IPC-REQ] Calling GetServices:", { namespace });
    try {
      const bridge = getBridge();
      if (!bridge) return [];
      const res = await bridge.GetServices(namespace);
      return Array.isArray(res) ? res : [];
    } catch (err) {
      console.error("[IPC-ERR] GetServices failed:", err);
      throw err;
    }
  },

  /**
   * Retrieves ingresses for namespace (or all)
   */
  getIngresses: async (namespace: string): Promise<ipc.IngressSummary[]> => {
    console.debug("[IPC-REQ] Calling GetIngresses:", { namespace });
    try {
      const bridge = getBridge();
      if (!bridge) return [];
      const res = await bridge.GetIngresses(namespace);
      return Array.isArray(res) ? res : [];
    } catch (err) {
      console.error("[IPC-ERR] GetIngresses failed:", err);
      throw err;
    }
  },

  /**
   * Retrieves configmaps for namespace (or all)
   */
  getConfigMaps: async (namespace: string): Promise<ipc.ConfigMapSummary[]> => {
    console.debug("[IPC-REQ] Calling GetConfigMaps:", { namespace });
    try {
      const bridge = getBridge();
      if (!bridge) return [];
      const res = await bridge.GetConfigMaps(namespace);
      return Array.isArray(res) ? res : [];
    } catch (err) {
      console.error("[IPC-ERR] GetConfigMaps failed:", err);
      throw err;
    }
  },

  /**
   * Retrieves secrets for namespace (or all)
   */
  getSecrets: async (namespace: string): Promise<ipc.SecretSummary[]> => {
    console.debug("[IPC-REQ] Calling GetSecrets:", { namespace });
    try {
      const bridge = getBridge();
      if (!bridge) return [];
      const res = await bridge.GetSecrets(namespace);
      return Array.isArray(res) ? res : [];
    } catch (err) {
      console.error("[IPC-ERR] GetSecrets failed:", err);
      throw err;
    }
  },

  /**
   * Retrieves dynamic item counts for cluster & config resources
   */
  getClusterConfigCounts: async (
    namespace: string
  ): Promise<ipc.ClusterConfigCounts> => {
    try {
      const bridge = getBridge();
      if (!bridge) {
        return {
          nodeCount: 0,
          serviceCount: 0,
          ingressCount: 0,
          configMapCount: 0,
          secretCount: 0,
        } as ipc.ClusterConfigCounts;
      }
      return await bridge.GetClusterConfigCounts(namespace);
    } catch (err) {
      console.error("[IPC-ERR] GetClusterConfigCounts failed:", err);
      return {
        nodeCount: 0,
        serviceCount: 0,
        ingressCount: 0,
        configMapCount: 0,
        secretCount: 0,
      } as ipc.ClusterConfigCounts;
    }
  },

  /**
   * Retrieves authentic live YAML manifest for any supported resource
   */
  getResourceYAML: async (
    kind: string,
    namespace: string,
    name: string
  ): Promise<string> => {
    console.debug("[IPC-REQ] Calling GetResourceYAML:", { kind, namespace, name });
    try {
      const bridge = getBridge();
      if (!bridge) return "";
      return await bridge.GetResourceYAML(kind, namespace, name);
    } catch (err) {
      console.error("[IPC-ERR] GetResourceYAML failed:", err);
      throw err;
    }
  },

  /**
   * Retrieves live events recorded against a resource, newest first
   */
  getResourceEvents: async (kind: string, namespace: string, name: string): Promise<ipc.ResourceEvent[]> => {
    console.debug("[IPC-REQ] Calling GetResourceEvents:", { kind, namespace, name });
    try {
      const bridge = getBridge();
      if (!bridge) throw new Error("Kubernetes bridge is unavailable");
      return (await bridge.GetResourceEvents(kind, namespace, name)) || [];
    } catch (err) {
      console.error("[IPC-ERR] GetResourceEvents failed:", err);
      throw err;
    }
  },

  /**
   * Retrieves live labels, annotations, and pod selector for a resource
   */
  getResourceMetadata: async (kind: string, namespace: string, name: string): Promise<ipc.ResourceMetadata> => {
    console.debug("[IPC-REQ] Calling GetResourceMetadata:", { kind, namespace, name });
    try {
      const bridge = getBridge();
      if (!bridge) throw new Error("Kubernetes bridge is unavailable");
      return await bridge.GetResourceMetadata(kind, namespace, name);
    } catch (err) {
      console.error("[IPC-ERR] GetResourceMetadata failed:", err);
      throw err;
    }
  },

  /**
   * Sets the replica count of a Deployment or StatefulSet
   */
  scaleWorkload: async (contextName: string, namespace: string, kind: string, name: string, replicas: number): Promise<void> => {
    console.debug("[IPC-REQ] Calling ScaleWorkload:", { contextName, namespace, kind, name, replicas });
    try {
      const bridge = getBridge();
      if (!bridge) throw new Error("Kubernetes bridge is unavailable");
      await bridge.ScaleWorkload(contextName, namespace, kind, name, replicas);
    } catch (err) {
      console.error("[IPC-ERR] ScaleWorkload failed:", err);
      throw err;
    }
  },

  /**
   * Triggers a rolling restart of a Deployment or StatefulSet
   */
  restartRollout: async (contextName: string, namespace: string, kind: string, name: string): Promise<void> => {
    console.debug("[IPC-REQ] Calling RestartRollout:", { contextName, namespace, kind, name });
    try {
      const bridge = getBridge();
      if (!bridge) throw new Error("Kubernetes bridge is unavailable");
      await bridge.RestartRollout(contextName, namespace, kind, name);
    } catch (err) {
      console.error("[IPC-ERR] RestartRollout failed:", err);
      throw err;
    }
  },

  /**
   * Deletes a Deployment, StatefulSet, Job, or CronJob and its dependents
   */
  deleteWorkload: async (contextName: string, namespace: string, kind: string, name: string): Promise<void> => {
    console.debug("[IPC-REQ] Calling DeleteWorkload:", { contextName, namespace, kind, name });
    try {
      const bridge = getBridge();
      if (!bridge) throw new Error("Kubernetes bridge is unavailable");
      await bridge.DeleteWorkload(contextName, namespace, kind, name);
    } catch (err) {
      console.error("[IPC-ERR] DeleteWorkload failed:", err);
      throw err;
    }
  },

  /**
   * Suspends or resumes a CronJob's schedule
   */
  setCronJobSuspend: async (contextName: string, namespace: string, name: string, suspend: boolean): Promise<void> => {
    console.debug("[IPC-REQ] Calling SetCronJobSuspend:", { contextName, namespace, name, suspend });
    try {
      const bridge = getBridge();
      if (!bridge) throw new Error("Kubernetes bridge is unavailable");
      await bridge.SetCronJobSuspend(contextName, namespace, name, suspend);
    } catch (err) {
      console.error("[IPC-ERR] SetCronJobSuspend failed:", err);
      throw err;
    }
  },

  /**
   * Retrieves all key-value entries for a configmap
   */
  getConfigMapData: async (
    namespace: string,
    name: string
  ): Promise<Record<string, string>> => {
    console.debug("[IPC-REQ] Calling GetConfigMapData:", { namespace, name });
    try {
      const bridge = getBridge();
      if (!bridge) return {};
      const res = await bridge.GetConfigMapData(namespace, name);
      return (res as Record<string, string>) || {};
    } catch (err) {
      console.error("[IPC-ERR] GetConfigMapData failed:", err);
      throw err;
    }
  },

  /**
   * Retrieves all decoded key-value entries for a secret
   */
  getSecretData: async (
    namespace: string,
    name: string
  ): Promise<Record<string, string>> => {
    console.debug("[IPC-REQ] Calling GetSecretData:", { namespace, name });
    try {
      const bridge = getBridge();
      if (!bridge) return {};
      const res = await bridge.GetSecretData(namespace, name);
      return (res as Record<string, string>) || {};
    } catch (err) {
      console.error("[IPC-ERR] GetSecretData failed:", err);
      throw err;
    }
  },

  /**
   * Deletes a configmap by name
   */
  deleteConfigMap: async (contextName: string, namespace: string, name: string): Promise<void> => {
    console.debug("[IPC-REQ] Calling DeleteConfigMap:", { contextName, namespace, name });
    try {
      const bridge = getBridge();
      if (bridge) {
        await bridge.DeleteConfigMap(contextName, namespace, name);
      }
    } catch (err) {
      console.error("[IPC-ERR] DeleteConfigMap failed:", err);
      throw err;
    }
  },

  /**
   * Deletes a secret by name
   */
  deleteSecret: async (contextName: string, namespace: string, name: string): Promise<void> => {
    console.debug("[IPC-REQ] Calling DeleteSecret:", { contextName, namespace, name });
    try {
      const bridge = getBridge();
      if (bridge) {
        await bridge.DeleteSecret(contextName, namespace, name);
      }
    } catch (err) {
      console.error("[IPC-ERR] DeleteSecret failed:", err);
      throw err;
    }
  },

  /**
   * Starts an interactive PTY exec session for a pod container
   */
  startPodExec: async (req: {
    namespace: string;
    podName: string;
    containerName?: string;
    command?: string;
    cols?: number;
    rows?: number;
  }): Promise<string> => {
    console.debug("[IPC-REQ] Calling StartPodExec:", req);
    try {
      const bridge = getBridge();
      if (!bridge || typeof (bridge as any).StartPodExec !== "function") {
        console.debug("[IPC] Non-Wails environment or StartPodExec unavailable; returning mock session");
        return `mock-exec-${Date.now()}`;
      }
      const execReq = new ipc.ExecRequest({
        namespace: req.namespace,
        podName: req.podName,
        containerName: req.containerName || "",
        command: req.command || "",
        cols: req.cols || 80,
        rows: req.rows || 24,
      });
      const sessionId = await (bridge as any).StartPodExec(execReq);
      console.debug("[IPC-RESP] StartPodExec session started:", sessionId);
      return sessionId;
    } catch (err) {
      console.error("[IPC-ERR] StartPodExec failed:", err);
      throw err;
    }
  },

  /**
   * Writes raw keystrokes or input text to the remote stdin stream
   */
  execWrite: async (sessionId: string, data: string): Promise<void> => {
    try {
      const bridge = getBridge();
      if (bridge && typeof (bridge as any).ExecWrite === "function") {
        await (bridge as any).ExecWrite(sessionId, data);
      }
    } catch (err) {
      console.error("[IPC-ERR] ExecWrite failed:", err);
      throw err;
    }
  },

  /**
   * Pushes new PTY window dimensions (cols x rows) to client-go SPDY stream
   */
  execResize: async (sessionId: string, cols: number, rows: number): Promise<void> => {
    try {
      const bridge = getBridge();
      if (bridge && typeof (bridge as any).ExecResize === "function") {
        await (bridge as any).ExecResize(sessionId, cols, rows);
      }
    } catch (err) {
      console.error("[IPC-ERR] ExecResize failed:", err);
      throw err;
    }
  },

  /**
   * Closes an active pod exec session
   */
  stopPodExec: async (sessionId: string): Promise<void> => {
    try {
      const bridge = getBridge();
      if (bridge && typeof (bridge as any).StopPodExec === "function") {
        await (bridge as any).StopPodExec(sessionId);
      }
    } catch (err) {
      console.error("[IPC-ERR] StopPodExec failed:", err);
    }
  },

  /**
   * Subscribes to live stdout and exit events for an exec session
   */
  subscribeToExec: (
    sessionId: string,
    onStdout: (chunk: string) => void,
    onExit?: (exitPayload: { sessionId: string; exitCode: number; error?: string }) => void
  ): (() => void) => {
    if (isWailsEnvironment()) {
      const stdoutEvent = `k8s:exec:stdout:${sessionId}`;
      const exitEvent = `k8s:exec:exit:${sessionId}`;

      const unsubs: (() => void)[] = [];
      unsubs.push(EventsOn(stdoutEvent, (data: any) => {
        onStdout(typeof data === "string" ? data : String(data || ""));
      }));

      if (onExit) {
        unsubs.push(EventsOn(exitEvent, (data: any) => {
          onExit(data);
        }));
      }

      return () => {
        unsubs.forEach(unsub => unsub());
      };
    }
    return () => {};
  },

  /**
   * Subscribes to Phase 2 background warm-up contexts ready event
   */
  subscribeToContextsReady: (
    callback: (contexts: ipc.KubeContext[]) => void
  ): (() => void) => {
    if (isWailsEnvironment()) {
      return EventsOn("k8s:contexts:ready", (data: any) => {
        console.debug("[EVENT] k8s:contexts:ready received:", data);
        callback(Array.isArray(data) ? data : []);
      });
    }
    return () => {};
  },

  /**
   * Subscribes to Phase 2 background warm-up namespaces ready event
   */
  subscribeToNamespacesReady: (
    callback: (namespaces: string[]) => void
  ): (() => void) => {
    if (isWailsEnvironment()) {
      return EventsOn("k8s:namespaces:ready", (data: any) => {
        console.debug("[EVENT] k8s:namespaces:ready received:", data);
        callback(Array.isArray(data) ? data : []);
      });
    }
    return () => {};
  },

  /**
   * Subscribes to Phase 2 background warm-up sidebar counts updated event
   */
  subscribeToSidebarCounts: (
    callback: (counts: Record<string, number>) => void
  ): (() => void) => {
    if (isWailsEnvironment()) {
      return EventsOn("k8s:sidebar-counts:updated", (data: any) => {
        console.debug("[EVENT] k8s:sidebar-counts:updated received:", data);
        callback(typeof data === "object" && data !== null ? data : {});
      });
    }
    return () => {};
  },

  /**
   * Loads persisted application settings (last context, namespace, UI preferences) from disk.
   */
  getAppSettings: async (): Promise<ipc.AppSettingsDTO> => {
    try {
      const bridge = getBridge();
      if (bridge && typeof (bridge as any).GetAppSettings === "function") {
        const res = await (bridge as any).GetAppSettings();
        return res || { contextNamespaces: {}, preferences: {} };
      }
    } catch (err) {
      console.warn("[IPC-ERR] GetAppSettings failed:", err);
    }
    return { contextNamespaces: {}, preferences: {} };
  },

  /**
   * Merges UI preferences into persistent backend storage.
   */
  patchAppPreferences: async (patch: Record<string, string>): Promise<void> => {
    try {
      const bridge = getBridge();
      if (bridge && typeof (bridge as any).PatchAppPreferences === "function") {
        await (bridge as any).PatchAppPreferences(patch);
      }
    } catch (err) {
      console.warn("[IPC-ERR] PatchAppPreferences failed:", err);
    }
  },

  /**
   * Deletes a preference key from persistent backend storage.
   */
  deleteAppPreference: async (key: string): Promise<void> => {
    try {
      const bridge = getBridge();
      if (bridge && typeof (bridge as any).DeleteAppPreference === "function") {
        await (bridge as any).DeleteAppPreference(key);
      }
    } catch (err) {
      console.warn("[IPC-ERR] DeleteAppPreference failed:", err);
    }
  },

  /**
   * Opens a native save dialog and writes exported log content (.log / .json / .txt).
   * Falls back to browser download if running outside Wails.
   */
  exportLogsToFile: async (
    defaultFilename: string,
    format: "log" | "json" | "txt",
    content: string
  ): Promise<string> => {
    const bridge = getBridge();
    if (bridge && typeof (bridge as any).ExportLogsToFile === "function") {
      try {
        const savedPath = await (bridge as any).ExportLogsToFile(defaultFilename, format, content);
        return typeof savedPath === "string" ? savedPath : "";
      } catch (err) {
        console.warn("[IPC-ERR] ExportLogsToFile failed, falling back to browser download:", err);
      }
    }
    // Browser fallback
    if (typeof document !== "undefined") {
      const ext = format.replace(/^\./, "");
      const filename = defaultFilename.endsWith(`.${ext}`) ? defaultFilename : `${defaultFilename}.${ext}`;
      const mime =
        ext === "json" ? "application/json;charset=utf-8" : "text/plain;charset=utf-8";
      const blob = new Blob([content], { type: mime });
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = url;
      a.download = filename;
      document.body.appendChild(a);
      a.click();
      document.body.removeChild(a);
      URL.revokeObjectURL(url);
      return filename;
    }
    return "";
  },

  /**
   * Opens a native file/directory picker dialog and returns the selected path.
   */
  pickLocalFile: async (title: string, allowDirectories = false): Promise<string> => {
    const bridge = getBridge();
    if (bridge && typeof (bridge as any).PickLocalFile === "function") {
      const res = await (bridge as any).PickLocalFile(title, allowDirectories);
      return typeof res === "string" ? res : "";
    }
    return "";
  },

  /**
   * Opens a native save file dialog and returns the selected destination path.
   */
  pickSaveFile: async (title: string, defaultFilename: string): Promise<string> => {
    const bridge = getBridge();
    if (bridge && typeof (bridge as any).PickSaveFile === "function") {
      const res = await (bridge as any).PickSaveFile(title, defaultFilename);
      return typeof res === "string" ? res : "";
    }
    return "";
  },

  /**
   * Copies a local file or directory into a running container (kubectl cp upload).
   */
  copyFileToPod: async (req: ipc.CopyToPodRequest): Promise<ipc.CopyFileResult> => {
    const bridge = getBridge();
    if (!bridge || typeof (bridge as any).CopyFileToPod !== "function") {
      throw new Error("CopyFileToPod is only available inside the desktop app");
    }
    return await (bridge as any).CopyFileToPod(req);
  },

  /**
   * Downloads a file or directory from a running container to local disk (kubectl cp download).
   */
  copyFileFromPod: async (req: ipc.CopyFromPodRequest): Promise<ipc.CopyFileResult> => {
    const bridge = getBridge();
    if (!bridge || typeof (bridge as any).CopyFileFromPod !== "function") {
      throw new Error("CopyFileFromPod is only available inside the desktop app");
    }
    return await (bridge as any).CopyFileFromPod(req);
  },

  /**
   * Lists directory contents inside a running container.
   */
  listPodFiles: async (
    namespace: string,
    podName: string,
    containerName: string,
    dirPath: string
  ): Promise<ipc.PodFileEntry[]> => {
    const bridge = getBridge();
    if (!bridge || typeof (bridge as any).ListPodFiles !== "function") {
      return [];
    }
    const res = await (bridge as any).ListPodFiles(namespace, podName, containerName, dirPath);
    return Array.isArray(res) ? res : [];
  },
};

