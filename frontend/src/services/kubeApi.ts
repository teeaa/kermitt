import * as KubeBridge from "../../wailsjs/go/ipc/KubeBridge";
import { ipc } from "../../wailsjs/go/models";
import { EventsOn } from "../../wailsjs/runtime/runtime";
import { explainError, toUserError } from "../utils/errors";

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
  /** The cluster it happened in */
  context: string;
}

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
  if (globalLogDispatcherUnsubs) return;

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
    EventsOn("k8s:log:data", (batch: LogPayload[] | null) => {
      for (const payload of batch || []) {
        const handlers = logStreamSubscribers.get(payload.streamId);
        if (handlers && handlers.size > 0) {
          handlers.forEach((h) => h.onLine(payload));
        } else {
          pushEarly(payload.streamId, { kind: "line", payload });
        }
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

type Backend = typeof KubeBridge;
type BackendMethod = {
  [K in keyof Backend]: Backend[K] extends (...args: any[]) => Promise<any> ? K : never;
}[keyof Backend];
type Result<K extends BackendMethod> = Awaited<ReturnType<Backend[K]>>;

/**
 * Calls the backend, logging the request and any failure before passing the failure on in user-friendly form.
 * The arguments are logged, so never use it for secrets, typed shell text or file contents.
 */
async function call<K extends BackendMethod>(method: K, ...args: Parameters<Backend[K]>): Promise<Result<K>> {
  console.debug(`[IPC-REQ] Calling ${method}`, ...args);
  try {
    return await (KubeBridge[method] as (...a: any[]) => Promise<any>)(...args);
  } catch (err) {
    console.error(`[IPC-ERR] ${method} failed:`, err);
    throw toUserError(err);
  }
}

/** Go sends an empty list as null */
const list = async <T>(res: Promise<T[] | null>): Promise<T[]> => (await res) || [];

// Tail of each shell session's pending input. Calls run concurrently on the backend, so the
// next keystroke is only sent once the previous one has arrived.
const execWriteQueues = new Map<string, Promise<void>>();

export const kubeApi = {
  /**
   * Fast-path startup: returns active context, active namespace, and active pods immediately (<300ms)
   * while triggering asynchronous background Phase 2 warm-up.
   */
  getInitialState: () => call("GetInitialState"),

  getContexts: () => list(call("GetContexts")),

  switchContext: (contextName: string) => call("SwitchContext", contextName),

  /** Sets and saves the active namespace of the active context */
  setNamespace: (namespace: string) => call("SetNamespace", namespace),

  getNamespaces: () => list(call("GetNamespaces")),

  /**
   * Retrieves pods in a namespace, or in "all". With fromWatch the backend answers from its live
   * copy of the pods instead of asking the cluster; use it only to react to a watch event.
   */
  getPods: (namespace: string, fromWatch = false) => list(call("GetPods", namespace, fromWatch)),

  // The workload and config lists take a namespace or "all"
  getDeployments: (namespace: string) => list(call("GetDeployments", namespace)),
  getStatefulSets: (namespace: string) => list(call("GetStatefulSets", namespace)),
  getJobs: (namespace: string) => list(call("GetJobs", namespace)),
  getCronJobs: (namespace: string) => list(call("GetCronJobs", namespace)),
  getServices: (namespace: string) => list(call("GetServices", namespace)),
  getIngresses: (namespace: string) => list(call("GetIngresses", namespace)),
  getConfigMaps: (namespace: string) => list(call("GetConfigMaps", namespace)),
  getSecrets: (namespace: string) => list(call("GetSecrets", namespace)),
  getNodes: () => list(call("GetNodes")),

  /** Triggers an immediate manual run of a CronJob */
  triggerCronJob: (contextName: string, namespace: string, cronJobName: string) =>
    call("TriggerCronJob", contextName, namespace, cronJobName),

  /** Clones and reruns an existing Job */
  rerunJob: (contextName: string, namespace: string, jobName: string) =>
    call("RerunJob", contextName, namespace, jobName),

  getContainerDetails: (namespace: string, podName: string) =>
    list(call("GetContainerDetails", namespace, podName)),

  /**
   * Stops an active log stream session.
   * It is idempotent: stopping an already-concluded or non-existent stream succeeds silently.
   */
  stopLogStream: async (streamId: string): Promise<void> => {
    console.debug("[IPC-REQ] Calling StopLogStream:", { streamId });
    try {
      await KubeBridge.StopLogStream(streamId);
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
      const streamId = await call("StartLogStream", req);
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
   * Subscribes to cluster refresh signals. fromWatch is true when a watched pod or namespace
   * changed, which can happen twice a second, and false when everything should be read again.
   */
  subscribeToClusterRefresh: (callback: (fromWatch: boolean) => void): (() => void) =>
    EventsOn("k8s:cluster:refresh", (reason: unknown) => callback(reason === "watch")),

  /** Tells which context is active after a switch, also in the log windows */
  subscribeToContextChanges: (callback: (contextName: string) => void): (() => void) =>
    EventsOn("k8s:context:changed", (context: ipc.KubeContext) => callback(context.name)),

  /**
   * Subscribes to individual resource lifecycle events (add, update, delete)
   */
  subscribeToResourceChanges: (
    callback: (event: ResourceChangeEvent) => void
  ): (() => void) => {
    return EventsOn("k8s:resource:changed", (data: any) => {
      callback(data as ResourceChangeEvent);
    });
  },

  /** Deletes a pod, with its own grace period unless one is given (0 forces termination) */
  deletePod: (contextName: string, namespace: string, podName: string, gracePeriodSeconds?: number) =>
    call("DeletePod", contextName, namespace, podName, gracePeriodSeconds ?? null),

  /** Gracefully restarts a controller-managed pod; pods without a controller are refused */
  restartPod: (contextName: string, namespace: string, podName: string) =>
    call("RestartPod", contextName, namespace, podName),

  /** Finds the newest pod of a Job, or of the newest run of a CronJob */
  getJobLatestPod: (kind: "Job" | "CronJob", namespace: string, name: string) =>
    call("GetJobLatestPod", kind, namespace, name),

  /** Retrieves the pods of a Deployment, StatefulSet, DaemonSet, Job, or Pod */
  getControllerPods: (namespace: string, kind: string, name: string) =>
    list(call("GetControllerPods", namespace, kind, name)),

  getClusterOverview: () => call("GetClusterOverview"),

  /** Reports connectivity, latency, endpoint and server version; a failure is a "disconnected" result */
  getClusterHealthInfo: async (): Promise<ipc.ClusterHealthInfo> => {
    try {
      const info = await call("GetClusterHealthInfo");
      return new ipc.ClusterHealthInfo({ ...info, error: info.error && explainError(info.error) });
    } catch (err: any) {
      return new ipc.ClusterHealthInfo({ error: err?.message || "Failed to query health info" });
    }
  },

  /** Lines in the backend's application log buffer; empty when they cannot be read */
  getApplicationLogs: () => list(call("GetApplicationLogs")).catch((): string[] => []),

  clearApplicationLogs: () => call("ClearApplicationLogs").catch(() => {}),

  /** The totals for the sidebar; zeros when they cannot be read */
  getClusterConfigCounts: (namespace: string): Promise<ipc.ClusterConfigCounts> =>
    call("GetClusterConfigCounts", namespace).catch(() => ({
      deploymentCount: 0,
      statefulSetCount: 0,
      jobCount: 0,
      cronJobCount: 0,
      nodeCount: 0,
      serviceCount: 0,
      ingressCount: 0,
      configMapCount: 0,
      secretCount: 0,
    })),

  /** Retrieves the live YAML manifest of any supported resource */
  getResourceYAML: (kind: string, namespace: string, name: string) =>
    call("GetResourceYAML", kind, namespace, name),

  /** Retrieves live events recorded against a resource, newest first */
  getResourceEvents: (kind: string, namespace: string, name: string) =>
    list(call("GetResourceEvents", kind, namespace, name)),

  /** Retrieves live labels, annotations, and pod selector for a resource */
  getResourceMetadata: (kind: string, namespace: string, name: string) =>
    call("GetResourceMetadata", kind, namespace, name),

  /** Sets the replica count of a Deployment or StatefulSet */
  scaleWorkload: (contextName: string, namespace: string, kind: string, name: string, replicas: number) =>
    call("ScaleWorkload", contextName, namespace, kind, name, replicas),

  /** Triggers a rolling restart of a Deployment or StatefulSet */
  restartRollout: (contextName: string, namespace: string, kind: string, name: string) =>
    call("RestartRollout", contextName, namespace, kind, name),

  /** Deletes a Deployment, StatefulSet, Job, or CronJob and its dependents */
  deleteWorkload: (contextName: string, namespace: string, kind: string, name: string) =>
    call("DeleteWorkload", contextName, namespace, kind, name),

  /** Suspends or resumes a CronJob's schedule */
  setCronJobSuspend: (contextName: string, namespace: string, name: string, suspend: boolean) =>
    call("SetCronJobSuspend", contextName, namespace, name, suspend),

  /** Entries of a configmap; the values listed in binaryKeys are base64 */
  getConfigMapData: (namespace: string, name: string) => call("GetConfigMapData", namespace, name),

  /** Decoded entries of a secret; the values listed in binaryKeys are base64 */
  getSecretData: (namespace: string, name: string) => call("GetSecretData", namespace, name),

  deleteConfigMap: (contextName: string, namespace: string, name: string) =>
    call("DeleteConfigMap", contextName, namespace, name),

  deleteSecret: (contextName: string, namespace: string, name: string) =>
    call("DeleteSecret", contextName, namespace, name),

  /** Starts an interactive PTY exec session for a pod container and returns its session id */
  startPodExec: (req: {
    contextName: string;
    namespace: string;
    podName: string;
    containerName?: string;
    command?: string;
    cols?: number;
    rows?: number;
  }) =>
    call(
      "StartPodExec",
      new ipc.ExecRequest({
        contextName: req.contextName,
        namespace: req.namespace,
        podName: req.podName,
        containerName: req.containerName || "",
        command: req.command || "",
        cols: req.cols || 80,
        rows: req.rows || 24,
      })
    ),

  /** Writes keystrokes to the remote stdin, in the order they were typed */
  execWrite: (sessionId: string, data: string): Promise<void> => {
    const previous = execWriteQueues.get(sessionId) ?? Promise.resolve();
    const write = previous
      .catch(() => {})
      .then(() => KubeBridge.ExecWrite(sessionId, data))
      .catch((err) => {
        console.error("[IPC-ERR] ExecWrite failed:", err);
        throw err;
      });
    execWriteQueues.set(sessionId, write);
    return write;
  },

  /**
   * Pushes new PTY window dimensions (cols x rows) to client-go SPDY stream
   */
  execResize: async (sessionId: string, cols: number, rows: number): Promise<void> => {
    try {
      await KubeBridge.ExecResize(sessionId, cols, rows);
    } catch (err) {
      console.error("[IPC-ERR] ExecResize failed:", err);
      throw err;
    }
  },

  /**
   * Closes an active pod exec session
   */
  stopPodExec: async (sessionId: string): Promise<void> => {
    execWriteQueues.delete(sessionId);
    try {
      await KubeBridge.StopPodExec(sessionId);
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
  },

  /**
   * Subscribes to Phase 2 background warm-up contexts ready event
   */
  subscribeToContextsReady: (
    callback: (contexts: ipc.KubeContext[]) => void
  ): (() => void) => {
    return EventsOn("k8s:contexts:ready", (data: any) => {
      console.debug("[EVENT] k8s:contexts:ready received:", data);
      callback(Array.isArray(data) ? data : []);
    });
  },

  /**
   * Subscribes to Phase 2 background warm-up namespaces ready event
   */
  subscribeToNamespacesReady: (
    callback: (namespaces: string[]) => void
  ): (() => void) => {
    return EventsOn("k8s:namespaces:ready", (data: any) => {
      console.debug("[EVENT] k8s:namespaces:ready received:", data);
      callback(Array.isArray(data) ? data : []);
    });
  },

  /**
   * Subscribes to Phase 2 background warm-up sidebar counts updated event
   */
  subscribeToSidebarCounts: (
    callback: (counts: Record<string, number>) => void
  ): (() => void) => {
    return EventsOn("k8s:sidebar-counts:updated", (data: any) => {
      console.debug("[EVENT] k8s:sidebar-counts:updated received:", data);
      callback(typeof data === "object" && data !== null ? data : {});
    });
  },

  /**
   * Loads persisted application settings (last context, namespace, UI preferences) from disk.
   */
  getAppSettings: async (): Promise<ipc.AppSettingsDTO> => {
    try {
      const res = await KubeBridge.GetAppSettings();
      return res || { contextNamespaces: {}, preferences: {} };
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
      await KubeBridge.PatchAppPreferences(patch);
    } catch (err) {
      console.warn("[IPC-ERR] PatchAppPreferences failed:", err);
    }
  },

  /**
   * Deletes a preference key from persistent backend storage.
   */
  deleteAppPreference: async (key: string): Promise<void> => {
    try {
      await KubeBridge.DeleteAppPreference(key);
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
    try {
      const savedPath = await KubeBridge.ExportLogsToFile(defaultFilename, format, content);
      return typeof savedPath === "string" ? savedPath : "";
    } catch (err) {
      console.warn("[IPC-ERR] ExportLogsToFile failed, falling back to browser download:", err);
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
    const res = await KubeBridge.PickLocalFile(title, allowDirectories);
    return typeof res === "string" ? res : "";
  },

  /**
   * Opens a native save file dialog and returns the selected destination path.
   */
  pickSaveFile: async (title: string, defaultFilename: string): Promise<string> => {
    const res = await KubeBridge.PickSaveFile(title, defaultFilename);
    return typeof res === "string" ? res : "";
  },

  /**
   * Copies a local file or directory into a running container (kubectl cp upload).
   */
  copyFileToPod: async (req: ipc.CopyToPodRequest): Promise<ipc.CopyFileResult> => {
    return (await KubeBridge.CopyFileToPod(req))!;
  },

  /**
   * Downloads a file or directory from a running container to local disk (kubectl cp download).
   */
  copyFileFromPod: async (req: ipc.CopyFromPodRequest): Promise<ipc.CopyFileResult> => {
    return (await KubeBridge.CopyFileFromPod(req))!;
  },

  /**
   * Lists directory contents inside a running container.
   */
  listPodFiles: async (
    contextName: string,
    namespace: string,
    podName: string,
    containerName: string,
    dirPath: string
  ): Promise<ipc.PodFileEntry[]> => {
    const res = await KubeBridge.ListPodFiles(contextName, namespace, podName, containerName, dirPath);
    return Array.isArray(res) ? res : [];
  },
};

