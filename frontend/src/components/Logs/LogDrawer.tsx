import React, { useState, useRef, useEffect, useMemo, useCallback } from "react";
import { FileText, FolderSync, History, Layers, Maximize2, Minimize2, Pin, SquareTerminal, TriangleAlert, X } from "lucide-react";
import * as AppService from "../../../bindings/github.com/teeaa/kermitt/app";
import { ipc } from "../../../wailsjs/go/models";
import { kubeApi } from "../../services/kubeApi";
import { LogRules, logRuleHandlers, presetRules } from "../../hooks/useLogFilters";
import { LogTimeRange, getTimeRangeOption } from "../../utils/logExportAndTime";
import { playLogContainerGoneBeep } from "../../utils/sound";
import { ProcessedLogLine, createProcessedLogLine } from "../../utils/logParser";
import { AddStreamButton, ContainerSelect, LogCounts, LogSearch, LogStatus } from "./LogControls";
import { LogFilterModal } from "./LogFilterModal";
import { STREAM_COLORS, getDeterministicColor } from "./LogLineItem";
import { LogOutput } from "./LogOutput";
import { LogToolbarExtras } from "./LogToolbarExtras";
import { MAX_STREAMS, isPodGone, podCountLabel, podGoneLine, startLogStream } from "./logStreams";
import { StreamChipBar } from "./StreamChipBar";
import { ExecDrawerTab } from "./ExecDrawerTab";
import { useLogView } from "./useLogView";

const STORAGE_KEY_DRAWER_HEIGHT = "kermitt_log_drawer_height";
const STORAGE_KEY_SHOW_TIMESTAMPS = "kermitt:log-show-timestamps";
const STORAGE_KEY_WRAP_LINES = "kermitt:log-wrap-lines";

const MAX_BUFFER_LINES = 10000;
/** Keeps the drawer between 20% and 85% of the window */
const clampHeight = (height: number) =>
  Math.round(Math.min(window.innerHeight * 0.85, Math.max(window.innerHeight * 0.2, height)));

const NO_LINES: ProcessedLogLine[] = [];
const NO_RULES: LogRules = { filterRules: [], highlightRules: [] };
const NO_PODS: string[] = [];

interface LogStreamTarget {
  streamId: string;
  namespace: string;
  podName: string;
  containerName: string;
  color: string;
  status?: "connecting" | "streaming" | "live" | "ended" | "error";
  errorMessage?: string;
  isTerminated?: boolean;
}

interface LogTabSession extends LogRules {
  id: string;
  title: string;
  isCustomTitle?: boolean; // Set to true only if the user explicitly renamed the tab
  kind?: string;
  namespace: string;
  targetName: string;
  containerName?: string;
  activeStreams: LogStreamTarget[];
  lines: ProcessedLogLine[];
  searchQuery: string;
  timeRange: LogTimeRange;
  autoScroll: boolean;
  showPrefixes: boolean;
  isPrevious?: boolean;
  status?: "connecting" | "streaming" | "live" | "ended" | "error";
  errorMessage?: string;
  isTerminated?: boolean;
}

const deriveTabTitle = (streams: LogStreamTarget[]): string => {
  if (!streams || streams.length === 0) {
    return "Logs";
  }
  if (streams.length === 1) {
    return streams[0].podName || "Logs";
  }
  const uniquePods = new Set(streams.map((s) => s.podName)).size;
  if (uniquePods > 1) {
    return `Combined (${uniquePods} pods)`;
  }
  return `${streams[0].podName || "Pod"} (${streams.length} containers)`;
};

interface WorkloadTarget {
  kind: string;
  name: string;
  namespace: string;
  title?: string;
}

interface LogDrawerProps {
  pod?: ipc.PodSummary | null;
  execPod?: ipc.PodSummary | null;
  execTimestamp?: number;
  workload?: WorkloadTarget | null;
  combinedPods?: ipc.PodSummary[] | null;
  allPods?: ipc.PodSummary[];
  activeContext?: string;
  onClose: () => void;
  isPinned?: boolean;
  onTogglePin?: () => void;
  initialPrevious?: boolean;
  onToast?: (msg: string) => void;
  onCopyFiles?: (target: { namespace: string; podName: string; containerName?: string; containers?: string[] }) => void;
}

export const LogDrawer: React.FC<LogDrawerProps> = ({
  pod,
  execPod,
  execTimestamp,
  workload,
  combinedPods,
  allPods,
  activeContext = "",
  onClose,
  isPinned = false,
  onTogglePin,
  initialPrevious = false,
  onToast,
  onCopyFiles,
}) => {
  // Tab sessions state
  const [tabs, setTabs] = useState<LogTabSession[]>([]);
  const [activeTabId, setActiveTabId] = useState<string>("");

  // Hidden pod names in multiplexed view per tab (allows toggling individual pods on/off)
  const [hiddenPodsByTab, setHiddenPodsByTab] = useState<Record<string, string[]>>({});

  // Single-pod container list state (for single pod tabs)
  const [podContainers, setPodContainers] = useState<Record<string, ipc.ContainerDetail[]>>({});

  // Global drawer settings (persisted across restarts)
  const [showTimestamps, setShowTimestamps] = useState<boolean>(() => {
    try {
      const saved = localStorage.getItem(STORAGE_KEY_SHOW_TIMESTAMPS);
      return saved !== null ? saved === "true" : true;
    } catch {
      return true;
    }
  });
  const [wrapLines, setWrapLines] = useState<boolean>(() => {
    try {
      const saved = localStorage.getItem(STORAGE_KEY_WRAP_LINES);
      return saved === "true";
    } catch {
      return false;
    }
  });
  const [filterModalOpen, setFilterModalOpen] = useState(false);

  useEffect(() => {
    try {
      localStorage.setItem(STORAGE_KEY_SHOW_TIMESTAMPS, String(showTimestamps));
    } catch {}
  }, [showTimestamps]);

  useEffect(() => {
    try {
      localStorage.setItem(STORAGE_KEY_WRAP_LINES, String(wrapLines));
    } catch {}
  }, [wrapLines]);

  // Vertical Drag Height Resizing State
  const [drawerHeightPx, setDrawerHeightPx] = useState<number>(() => {
    try {
      const stored = localStorage.getItem(STORAGE_KEY_DRAWER_HEIGHT);
      if (stored) {
        const val = parseInt(stored, 10);
        if (!isNaN(val) && val >= 150 && val <= 1400) {
          return val;
        }
      }
    } catch {}
    return typeof window !== "undefined" ? Math.round(window.innerHeight * 0.38) : 340;
  });

  const [isDraggingHeight, setIsDraggingHeight] = useState(false);
  const dragHeightRef = useRef<{ startY: number; startHeight: number } | null>(null);

  // Tab title inline renaming state
  const [editingTabId, setEditingTabId] = useState<string | null>(null);
  const [editingTitle, setEditingTitle] = useState("");
  const renameInputRef = useRef<HTMLInputElement>(null);
  const isCancelingRenameRef = useRef(false);

  // Registry of all active stream subscriptions: streamId -> { unsubscribe, stop }
  const activeStreamsRegistryRef = useRef<
    Map<string, { tabId: string; unsubscribe: () => void; stop: () => void }>
  >(new Map());

  // Current session per tab. Stopping a tab's streams ends its session, so a stream that was still
  // connecting can tell on arrival that nobody wants it any more.
  const tabSessionsRef = useRef<Map<string, object>>(new Map());
  const mountedRef = useRef(true);

  // Returns a check for whether the tab's current session has ended
  const joinTabSession = useCallback((tabId: string) => {
    const session = tabSessionsRef.current.get(tabId) ?? {};
    tabSessionsRef.current.set(tabId, session);
    return () => !mountedRef.current || tabSessionsRef.current.get(tabId) !== session;
  }, []);

  // Shows a tab, and creates it first if it is not open. Reports whether it was created.
  const openTab = useCallback(
    (
      tab: Pick<LogTabSession, "id" | "title" | "kind" | "namespace" | "targetName"> &
        Partial<LogTabSession>
    ): boolean => {
      setActiveTabId(tab.id);
      // Every open tab has a session until it is closed
      if (tabSessionsRef.current.has(tab.id)) return false;
      joinTabSession(tab.id);
      setTabs((prev) => [
        ...prev,
        {
          activeStreams: [],
          lines: [],
          searchQuery: "",
          filterRules: [],
          highlightRules: [],
          timeRange: "default",
          autoScroll: true,
          showPrefixes: false,
          status: "connecting",
          ...tab,
        },
      ]);
      return true;
    },
    [joinTabSession]
  );

  // Streams explicitly stopped by user actions (tab close, container switch, time-range switch)
  // so they never trigger the container-gone audio beep.
  const manualStopStreamIdsRef = useRef<Set<string>>(new Set());

  // Track currently active tab id & kind in a ref for async callbacks
  const activeTabInfoRef = useRef<{ id: string; kind?: string }>({ id: "", kind: undefined });

  // Ingestion buffer queue to decouple high-frequency stream events from React render passes
  const incomingQueuesRef = useRef<Map<string, ProcessedLogLine[]>>(new Map());

  // Persist drawer height
  useEffect(() => {
    try {
      localStorage.setItem(STORAGE_KEY_DRAWER_HEIGHT, String(drawerHeightPx));
    } catch {}
  }, [drawerHeightPx]);

  // Auto-focus and select tab title input when entering rename mode
  useEffect(() => {
    if (editingTabId && renameInputRef.current) {
      renameInputRef.current.focus();
      renameInputRef.current.select();
    }
  }, [editingTabId]);

  // High-throughput stream ingestion batching: flush queued logs every 60ms into React state
  useEffect(() => {
    const interval = setInterval(() => {
      const drainedByTab = new Map<string, ProcessedLogLine[]>();
      incomingQueuesRef.current.forEach((queue, tabId) => {
        if (queue.length > 0) {
          drainedByTab.set(tabId, queue.splice(0, queue.length));
        }
      });
      if (drainedByTab.size === 0) return;

      setTabs((prevTabs) => {
        let changed = false;
        const nextTabs = prevTabs.map((t) => {
          const drained = drainedByTab.get(t.id);
          if (!drained || drained.length === 0) return t;

          changed = true;
          return {
            ...t,
            lines: t.lines.concat(drained).slice(-MAX_BUFFER_LINES),
            status: t.status === "connecting" ? "streaming" : t.status,
          };
        });
        return changed ? nextTabs : prevTabs;
      });
    }, 60);

    return () => clearInterval(interval);
  }, []);

  // Clean up all active streams on component unmount
  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      // oxlint-disable-next-line react-hooks/exhaustive-deps -- holds the live streams, not a DOM node; the latest value is wanted
      activeStreamsRegistryRef.current.forEach(({ unsubscribe, stop }) => {
        try {
          unsubscribe();
        } catch {}
        try {
          stop();
        } catch {}
      });
      // oxlint-disable-next-line react-hooks/exhaustive-deps -- holds the live streams, not a DOM node; the latest value is wanted
      activeStreamsRegistryRef.current.clear();
      // oxlint-disable-next-line react-hooks/exhaustive-deps -- holds queued lines, not a DOM node; the latest value is wanted
      incomingQueuesRef.current.clear();
    };
  }, []);

  // Stops all streams of a tab, including those still connecting, without the container-gone beep
  const stopTabStreams = useCallback((tabIdToStop: string) => {
    tabSessionsRef.current.delete(tabIdToStop);
    incomingQueuesRef.current.delete(tabIdToStop);
    activeStreamsRegistryRef.current.forEach(({ tabId, unsubscribe, stop }, streamId) => {
      if (tabId !== tabIdToStop) return;
      manualStopStreamIdsRef.current.add(streamId);
      try {
        unsubscribe();
      } catch {}
      try {
        stop();
      } catch {}
      activeStreamsRegistryRef.current.delete(streamId);
    });
  }, []);

  // Queues a line for a tab
  const appendLogLine = useCallback((tabId: string, line: ProcessedLogLine) => {
    const queue = incomingQueuesRef.current.get(tabId);
    if (queue) queue.push(line);
    else incomingQueuesRef.current.set(tabId, [line]);
  }, []);

  // Memoized callback for exec/log tab status changes
  const handleTabStatusChange = useCallback(
    (tabId: string, status: "connecting" | "live" | "ended" | "error", errMsg?: string) => {
      setTabs((prev) =>
        prev.map((tab) =>
          tab.id === tabId ? { ...tab, status, errorMessage: errMsg } : tab
        )
      );
    },
    []
  );

  // Starts streaming a specific pod container into a tab. Resolves to whether the stream started.
  const startStreamForPod = useCallback(
    async (
      tabId: string,
      namespace: string,
      podName: string,
      containerName: string,
      color: string,
      previous = false,
      timeRange: LogTimeRange = "default"
    ): Promise<boolean> => {
      const isStale = joinTabSession(tabId);
      // Transition tab into connecting state and clear any previous error
      setTabs((prev) =>
        prev.map((t) =>
          t.id === tabId ? { ...t, status: "connecting", errorMessage: undefined } : t
        )
      );

      try {
        // A short stream can end before it is added to the tab
        let outcome: Pick<LogStreamTarget, "status" | "errorMessage"> = { status: "live" };
        const { streamId, unsubscribe } = await startLogStream(
          { namespace, podName, containerName, color },
          { contextName: activeContext, previous, timeRange },
          {
            line: (line) => {
              if (!isStale()) appendLogLine(tabId, line);
            },
            end: (reason, targetSid = "") => {
              const wasManualStop = manualStopStreamIdsRef.current.has(targetSid);
              if (wasManualStop) {
                manualStopStreamIdsRef.current.delete(targetSid);
              }
              console.debug("[LOGS] Stream concluded:", { streamId: targetSid, reason, wasManualStop });
              if (
                !wasManualStop &&
                !previous &&
                reason === "eof" &&
                activeTabInfoRef.current.id === tabId &&
                activeTabInfoRef.current.kind !== "Exec"
              ) {
                playLogContainerGoneBeep();
              }
              if (isStale()) return;
              outcome = { status: "ended" };
              setTabs((prev) =>
                prev.map((t) => {
                  if (t.id !== tabId) return t;
                  const activeStreams = t.activeStreams.map((s) =>
                    s.streamId === targetSid ? { ...s, status: "ended" as const } : s
                  );
                  const anyLive = activeStreams.some((s) => s.status === "live");
                  return {
                    ...t,
                    status: !anyLive && t.lines.length > 0 ? "ended" : t.status,
                    activeStreams,
                  };
                })
              );
            },
            error: (errMsg, targetSid) => {
              console.warn("[LOGS] Stream error event received:", { streamId: targetSid, errMsg });
              if (isStale()) return;
              outcome = { status: "error", errorMessage: errMsg };
              setTabs((prev) =>
                prev.map((t) => {
                  if (t.id !== tabId) return t;
                  return {
                    ...t,
                    status: "error",
                    errorMessage: errMsg,
                    activeStreams: t.activeStreams.map((s) =>
                      s.streamId === targetSid
                        ? { ...s, status: "error", errorMessage: errMsg }
                        : s
                    ),
                  };
                })
              );
            },
          }
        );

        const stop = () => {
          kubeApi.stopLogStream(streamId).catch(() => {});
        };

        if (isStale()) {
          unsubscribe();
          stop();
          return false;
        }

        activeStreamsRegistryRef.current.set(streamId, { tabId, unsubscribe, stop });
        const target: LogStreamTarget = {
          streamId,
          namespace,
          podName,
          containerName,
          color,
          ...outcome,
        };
        setTabs((prev) =>
          prev.map((t) =>
            t.id === tabId
              ? {
                  ...t,
                  activeStreams: [...t.activeStreams, target],
                  isTerminated: t.isTerminated && target.status !== "live",
                }
              : t
          )
        );
        return true;
      } catch (err: any) {
        if (isStale()) return false;
        console.error("[LOGS] Failed to start stream for pod:", { podName, err });
        const errMsg = err?.message || String(err) || `Could not open the logs of ${podName}`;
        setTabs((prev) =>
          prev.map((t) => {
            if (t.id !== tabId) return t;
            return {
              ...t,
              status: "error",
              errorMessage: errMsg,
            };
          })
        );
        return false;
      }
    },
    [activeContext, appendLogLine, joinTabSession]
  );

  // Containers to choose from in a pod or shell tab
  const loadContainers = useCallback((tabId: string, target: ipc.PodSummary) => {
    kubeApi
      .getContainerDetails(target.namespace, target.name)
      .then((details) => {
        setPodContainers((prev) => ({ ...prev, [tabId]: details || [] }));
      })
      .catch(() => {});
  }, []);

  // Create or switch to Pod tab session when `pod` prop changes
  useEffect(() => {
    if (!pod) return;
    // Guard against running when combinedPods is active
    if (combinedPods && combinedPods.length > 0) return;

    const tabId = `pod-${pod.namespace}-${pod.name}${initialPrevious ? "-prev" : ""}`;

    const containerName = pod.containers?.[0] || "";
    const isNew = openTab({
      id: tabId,
      title: pod.name,
      kind: "Pod",
      namespace: pod.namespace,
      targetName: pod.name,
      containerName,
      autoScroll: !initialPrevious,
      isPrevious: initialPrevious,
    });
    if (isNew) {
      startStreamForPod(
        tabId,
        pod.namespace,
        pod.name,
        containerName,
        getDeterministicColor(pod.name),
        initialPrevious
      );
    }
    loadContainers(tabId, pod);
  }, [pod, initialPrevious, startStreamForPod, combinedPods, openTab, loadContainers]);

  // Listen for real-time pod lifecycle terminations via Informers (k8s:resource:changed)
  useEffect(() => {
    const unsub = kubeApi.subscribeToResourceChanges((event) => {
      if (!isPodGone(event)) return;
      const { name: podName, namespace } = event;

      setTabs((prevTabs) => {
        let anyModified = false;
        const updatedTabs = prevTabs.map((tab) => {
          const podStreams = tab.activeStreams.filter(
            (s) => s.podName === podName && (!namespace || s.namespace === namespace)
          );
          const matchingStreams = podStreams.filter((s) => !s.isTerminated);
          const isDirectPod =
            tab.kind === "Pod" &&
            tab.targetName === podName &&
            (!namespace || tab.namespace === namespace);

          // A pod tab also ends when its pod goes before the stream was up
          const endsUnstarted = isDirectPod && podStreams.length === 0 && !tab.isTerminated;
          if (matchingStreams.length === 0 && !endsUnstarted) {
            return tab;
          }

          anyModified = true;

          // Beep ONLY if this tab is the active log view (not Exec) and a streamed container went away
          if (
            tab.id === activeTabInfoRef.current.id &&
            activeTabInfoRef.current.kind !== "Exec"
          ) {
            playLogContainerGoneBeep();
          }

          // Disconnect active streams for terminated pod
          matchingStreams.forEach((s) => {
            manualStopStreamIdsRef.current.add(s.streamId);
            const activeEntry = activeStreamsRegistryRef.current.get(s.streamId);
            if (activeEntry) {
              activeEntry.unsubscribe();
              activeEntry.stop();
              activeStreamsRegistryRef.current.delete(s.streamId);
            }
          });

          const activeStreams = tab.activeStreams.map((s) =>
            matchingStreams.includes(s) ? { ...s, status: "ended" as const, isTerminated: true } : s
          );
          const anyLive = activeStreams.some((s) => s.status === "live");
          return {
            ...tab,
            ...(!anyLive && { isTerminated: true, status: "ended" as const, autoScroll: false }),
            lines: [...tab.lines, podGoneLine(namespace || tab.namespace, podName, matchingStreams[0])],
            activeStreams,
          };
        });

        return anyModified ? updatedTabs : prevTabs;
      });
    });

    return () => {
      unsub();
    };
  }, []);

  // Create or switch to Exec tab session when `execPod` or `execTimestamp` changes
  useEffect(() => {
    if (!execPod) return;

    const tabId = `exec-${execPod.namespace}-${execPod.name}`;
    openTab({
      id: tabId,
      title: `Shell: ${execPod.name}`,
      kind: "Exec",
      namespace: execPod.namespace,
      targetName: execPod.name,
      containerName: execPod.containers?.[0] || "",
      autoScroll: false,
    });
    loadContainers(tabId, execPod);
  }, [execPod, execTimestamp, openTab, loadContainers]);

  // Create or switch to Controller tab session when `workload` prop changes
  useEffect(() => {
    if (!workload) return;
    if (combinedPods && combinedPods.length > 0) return;

    const tabId = `workload-${workload.kind.toLowerCase()}-${workload.namespace}-${workload.name}`;

    const isNew = openTab({
      id: tabId,
      title: `${workload.name} (${workload.kind})`,
      kind: workload.kind,
      namespace: workload.namespace,
      targetName: workload.name,
      showPrefixes: true,
    });

    if (isNew) {
      const controllerLine = (line: string, isStderr: boolean, color: string) =>
        createProcessedLogLine({
          streamId: "system",
          namespace: workload.namespace,
          podName: workload.name,
          containerName: "controller",
          line,
          isStderr,
          color,
        });
      const isStale = joinTabSession(tabId);
      // Resolve controller pods and stream simultaneously
      kubeApi
        .getControllerPods(workload.namespace, workload.kind, workload.name)
        .then((resolvedPods) => {
          if (isStale()) return;
          if (!resolvedPods || resolvedPods.length === 0) {
            appendLogLine(
              tabId,
              controllerLine(
                `${workload.kind} "${workload.name}" in namespace "${workload.namespace}" has no pods now.`,
                false,
                "#94a3b8"
              )
            );
            return;
          }

          // Update tab title with pod count
          setTabs((prev) =>
            prev.map((t) =>
              t.id === tabId
                ? {
                    ...t,
                    title: t.isCustomTitle
                      ? t.title
                      : `${workload.name} (${podCountLabel(resolvedPods.length)})`,
                  }
                : t
            )
          );

          resolvedPods.slice(0, MAX_STREAMS).forEach((p, idx) => {
            const color = STREAM_COLORS[idx % STREAM_COLORS.length];
            const defaultCont = p.containers?.[0] || "";
            startStreamForPod(tabId, p.namespace, p.name, defaultCont, color, false);
          });
        })
        .catch((err) => {
          console.error("[LOGS] Failed to resolve controller pods:", err);
          if (isStale()) return;
          appendLogLine(
            tabId,
            controllerLine(
              `Could not find the pods of ${workload.kind} "${workload.name}": ${err?.message || err}`,
              true,
              "#f87171"
            )
          );
        });
    }
  }, [workload, startStreamForPod, appendLogLine, joinTabSession, combinedPods, openTab]);

  // Create or switch to Combined Pods tab session when `combinedPods` prop changes
  useEffect(() => {
    if (!combinedPods || combinedPods.length === 0) return;

    const tabId = `combined-${combinedPods
      .map((p) => `${p.namespace}/${p.name}`)
      .sort()
      .join(",")}`;
    const title = `Combined (${podCountLabel(combinedPods.length)})`;

    const isNew = openTab({
      id: tabId,
      title,
      kind: "Combined",
      namespace: combinedPods[0].namespace,
      targetName: title,
      showPrefixes: true,
    });
    if (isNew) {
      combinedPods.slice(0, MAX_STREAMS).forEach((p, idx) => {
        const color = STREAM_COLORS[idx % STREAM_COLORS.length];
        const defaultCont = p.containers?.[0] || p.name;
        startStreamForPod(tabId, p.namespace, p.name, defaultCont, color, false);
      });
    }
  }, [combinedPods, startStreamForPod, openTab]);

  // Active Tab reference
  const activeTab = useMemo(() => {
    return tabs.find((t) => t.id === activeTabId) || tabs[0] || null;
  }, [tabs, activeTabId]);

  useEffect(() => {
    activeTabInfoRef.current = { id: activeTab?.id || "", kind: activeTab?.kind };
  }, [activeTab?.id, activeTab?.kind]);

  // Close a specific tab and release all its stream sessions
  const handleCloseTab = useCallback(
    (tabIdToClose: string) => {
      stopTabStreams(tabIdToClose);
      const remaining = tabs.filter((t) => t.id !== tabIdToClose);
      setTabs((prev) => prev.filter((t) => t.id !== tabIdToClose));
      if (remaining.length === 0) {
        onClose();
      } else if (activeTabId === tabIdToClose) {
        setActiveTabId(remaining[remaining.length - 1].id);
      }
    },
    [activeTabId, onClose, stopTabStreams, tabs]
  );

  // Close entire drawer and all open streams
  const handleCloseAll = useCallback(() => {
    [...tabSessionsRef.current.keys()].forEach(stopTabStreams);
    setTabs([]);
    onClose();
  }, [onClose, stopTabStreams]);

  // Tab mutator helpers
  const updateActiveTab = useCallback(
    (updater: (current: LogTabSession) => LogTabSession) => {
      if (!activeTabId) return;
      setTabs((prev) =>
        prev.map((t) => (t.id === activeTabId ? updater(t) : t))
      );
    },
    [activeTabId]
  );

  const togglePrefixes = useCallback(() => {
    updateActiveTab((t) => ({ ...t, showPrefixes: !t.showPrefixes }));
  }, [updateActiveTab]);

  const toggleAutoScroll = useCallback(() => {
    updateActiveTab((t) => ({ ...t, autoScroll: !t.autoScroll }));
  }, [updateActiveTab]);

  const handleClearActiveTabLogs = useCallback(() => {
    if (activeTabId) {
      incomingQueuesRef.current.delete(activeTabId);
    }
    updateActiveTab((t) => ({ ...t, lines: [] }));
  }, [activeTabId, updateActiveTab]);

  // Tab title renaming handlers
  const handleStartRename = useCallback((tab: LogTabSession) => {
    isCancelingRenameRef.current = false;
    setEditingTabId(tab.id);
    setEditingTitle(tab.title);
  }, []);

  const handleSaveRename = useCallback((tabId: string) => {
    if (isCancelingRenameRef.current) {
      isCancelingRenameRef.current = false;
      return;
    }
    const trimmed = editingTitle.trim();
    if (trimmed) {
      setTabs((prev) =>
        prev.map((t) =>
          t.id === tabId
            ? {
                ...t,
                title: trimmed,
                isCustomTitle: true,
              }
            : t
        )
      );
    }
    setEditingTabId(null);
  }, [editingTitle]);

  // Remove a specific stream from the active tab and stop its backend stream
  const handleRemoveStream = useCallback(
    (streamIdToRemove: string) => {
      manualStopStreamIdsRef.current.add(streamIdToRemove);
      const entry = activeStreamsRegistryRef.current.get(streamIdToRemove);
      if (entry) {
        try {
          entry.unsubscribe();
        } catch {}
        try {
          entry.stop();
        } catch {}
        activeStreamsRegistryRef.current.delete(streamIdToRemove);
      }

      updateActiveTab((t) => {
        const remaining = t.activeStreams.filter((s) => s.streamId !== streamIdToRemove);
        return {
          ...t,
          activeStreams: remaining,
          title: t.isCustomTitle ? t.title : deriveTabTitle(remaining),
        };
      });
    },
    [updateActiveTab]
  );

  // Add another pod stream to the active tab session
  const handleAddStream = useCallback(
    async (targetPod: ipc.PodSummary) => {
      if (!activeTab) return;

      // Pick a distinct color not currently in use if possible
      const usedColors = new Set(activeTab.activeStreams.map((s) => s.color));
      const chosenColor =
        STREAM_COLORS.find((c) => !usedColors.has(c)) ||
        getDeterministicColor(targetPod.name);

      const defaultContainer = targetPod.containers?.[0] || targetPod.name;
      const started = await startStreamForPod(
        activeTab.id,
        targetPod.namespace,
        targetPod.name,
        defaultContainer,
        chosenColor,
        false
      );

      if (started) {
        updateActiveTab((t) => ({
          ...t,
          showPrefixes: true,
          title: t.isCustomTitle ? t.title : deriveTabTitle(t.activeStreams),
        }));
      }
    },
    [activeTab, startStreamForPod, updateActiveTab]
  );

  // Container selector for single-pod or exec tabs
  const handleSelectContainer = useCallback(
    async (containerName: string) => {
      if (!activeTab || (activeTab.kind !== "Pod" && activeTab.kind !== "Exec")) return;
      updateActiveTab((t) => ({ ...t, containerName }));
      if (activeTab.kind === "Exec") return;

      // Stop old stream
      stopTabStreams(activeTab.id);

      // Restart stream on new container
      updateActiveTab((t) => ({ ...t, lines: [], activeStreams: [] }));
      await startStreamForPod(
        activeTab.id,
        activeTab.namespace,
        activeTab.targetName,
        containerName,
        STREAM_COLORS[0],
        activeTab.isPrevious,
        activeTab.timeRange
      );
    },
    [activeTab, startStreamForPod, stopTabStreams, updateActiveTab]
  );

  // Quick action: switch active tab from previous logs to live logs
  const handleSwitchToLiveLogs = useCallback(async () => {
    if (!activeTab) return;

    // Stop old stream(s) for this tab
    stopTabStreams(activeTab.id);

    // Clear lines, error states, and toggle isPrevious to false
    updateActiveTab((t) => ({
      ...t,
      isPrevious: false,
      autoScroll: true,
      lines: [],
      activeStreams: [],
      status: "connecting",
      errorMessage: undefined,
    }));

    const targetContainer =
      activeTab.containerName || podContainers[activeTab.id]?.[0]?.name || "";

    const started = await startStreamForPod(
      activeTab.id,
      activeTab.namespace,
      activeTab.targetName,
      targetContainer,
      STREAM_COLORS[0],
      false // live streaming
    );

    if (started) updateActiveTab((t) => ({ ...t, status: "streaming" }));
  }, [
    activeTab,
    podContainers,
    startStreamForPod,
    stopTabStreams,
    updateActiveTab,
  ]);

  // Toggle hiding a pod from the multiplexed timeline
  const togglePodVisibility = useCallback(
    (podName: string) => {
      if (!activeTab) return;
      setHiddenPodsByTab((prev) => {
        const list = prev[activeTab.id] || [];
        const isHidden = list.includes(podName);
        const next = isHidden
          ? list.filter((p) => p !== podName)
          : [...list, podName];
        return { ...prev, [activeTab.id]: next };
      });
    },
    [activeTab]
  );

  // Height Resizing
  const handleHeightResizeStart = (e: React.MouseEvent) => {
    e.preventDefault();
    dragHeightRef.current = {
      startY: e.clientY,
      startHeight: drawerHeightPx,
    };
    setIsDraggingHeight(true);

    const onMouseMove = (moveEvent: MouseEvent) => {
      if (!dragHeightRef.current) return;
      const { startY, startHeight } = dragHeightRef.current;

      // Account for container zoom scale
      let zoomFactor = 1.0;
      if (typeof document !== "undefined") {
        const docZoom = document.documentElement.style.getPropertyValue("--app-zoom");
        if (docZoom) {
          const parsed = parseFloat(docZoom);
          if (!isNaN(parsed) && parsed > 0) zoomFactor = parsed;
        }
      }

      const deltaY = (startY - moveEvent.clientY) / zoomFactor;
      setDrawerHeightPx(clampHeight(startHeight + deltaY));
    };

    const onMouseUp = () => {
      setIsDraggingHeight(false);
      dragHeightRef.current = null;
      document.removeEventListener("mousemove", onMouseMove);
      document.removeEventListener("mouseup", onMouseUp);
      document.body.style.removeProperty("user-select");
      document.body.style.removeProperty("cursor");
    };

    document.body.style.userSelect = "none";
    document.body.style.cursor = "row-resize";
    document.addEventListener("mousemove", onMouseMove);
    document.addEventListener("mouseup", onMouseUp);
  };

  const handleTabKeyDown = (e: React.KeyboardEvent<HTMLButtonElement>, tab: LogTabSession) => {
    const tabList = e.currentTarget.closest('[role="tablist"]');
    const step = { ArrowRight: 1, ArrowLeft: -1 }[e.key];
    if (step) {
      const next = (tabs.indexOf(tab) + step + tabs.length) % tabs.length;
      setActiveTabId(tabs[next].id);
      tabList?.querySelectorAll<HTMLElement>('[role="tab"]')[next]?.focus();
    } else if (e.key === "F2") {
      handleStartRename(tab);
    } else if (e.key === "Delete" || e.key === "Backspace") {
      handleCloseTab(tab.id);
      requestAnimationFrame(() => tabList?.querySelector<HTMLElement>('[aria-selected="true"]')?.focus());
    } else {
      return;
    }
    e.preventDefault();
    e.stopPropagation();
  };

  const handleResizeKeyDown = (e: React.KeyboardEvent) => {
    const step = { ArrowUp: 24, ArrowDown: -24 }[e.key];
    if (!step) return;
    e.preventDefault();
    e.stopPropagation();
    setDrawerHeightPx((height) => clampHeight(height + step));
  };

  const handleToggleExpand = () => {
    const maxHeight = Math.round(window.innerHeight * 0.82);
    if (drawerHeightPx >= maxHeight - 15) {
      setDrawerHeightPx(Math.round(window.innerHeight * 0.38));
    } else {
      setDrawerHeightPx(maxHeight);
    }
  };

  const hiddenPods = (activeTab && hiddenPodsByTab[activeTab.id]) || NO_PODS;
  const rules: LogRules = activeTab ?? NO_RULES;
  const view = useLogView({
    lines: activeTab?.lines ?? NO_LINES,
    hiddenPods,
    filterRules: rules.filterRules,
    highlightRules: rules.highlightRules,
    searchInput: activeTab?.searchQuery ?? "",
    onSearchInputChange: (searchQuery) => updateActiveTab((t) => ({ ...t, searchQuery })),
    following: Boolean(activeTab?.autoScroll),
    onFollowingChange: (autoScroll) => updateActiveTab((t) => ({ ...t, autoScroll })),
    showPrefixes: Boolean(activeTab?.showPrefixes),
    showTimestamps,
    wrapLines,
    exportName: activeTab?.targetName || activeTab?.title || "",
    exportPrefixes: (activeTab?.activeStreams.length ?? 0) > 1,
    onToast,
    enabled: Boolean(activeTab) && activeTab?.kind !== "Exec",
  });
  const { showToast } = view;

  // Restart active tab streams with a new quick time-range (Last 5m / 15m / 1h / Since restart)
  const handleSelectTimeRange = useCallback(
    async (nextRange: LogTimeRange) => {
      if (!activeTab || activeTab.kind === "Exec" || activeTab.isPrevious) return;

      const currentStreams = [...activeTab.activeStreams];
      // Stop existing streams cleanly without triggering container-gone beep
      stopTabStreams(activeTab.id);
      updateActiveTab((t) => ({
        ...t,
        timeRange: nextRange,
        lines: [],
        activeStreams: [],
        status: "connecting",
        errorMessage: undefined,
        autoScroll: true,
      }));

      const targets =
        currentStreams.length > 0
          ? currentStreams
          : [
              {
                streamId: "",
                namespace: activeTab.namespace,
                podName: activeTab.targetName,
                containerName:
                  activeTab.containerName || podContainers[activeTab.id]?.[0]?.name || "",
                color: getDeterministicColor(activeTab.targetName),
              },
            ];

      const restarted = await Promise.all(
        targets.map((s) =>
          startStreamForPod(
            activeTab.id,
            s.namespace,
            s.podName,
            s.containerName,
            s.color,
            false,
            nextRange
          )
        )
      );
      if (restarted.includes(true)) updateActiveTab((t) => ({ ...t, status: "streaming" }));
      showToast(`Time range set to ${getTimeRangeOption(nextRange).label}`);
    },
    [
      activeTab,
      podContainers,
      startStreamForPod,
      stopTabStreams,
      updateActiveTab,
      showToast,
    ]
  );

  // Apply a saved preset to the active log tab
  const handleApplyPreset = useCallback(
    (preset: Parameters<typeof presetRules>[0]) => {
      updateActiveTab((t) => ({
        ...t,
        ...presetRules(preset),
      }));
      showToast(`Applied preset "${preset.name}"`);
    },
    [updateActiveTab, showToast]
  );

  const handlePopoutWindow = async () => {
    if (!activeTab) return;
    // Pods that are gone have no more logs, unless there is nothing else to show
    const present = activeTab.activeStreams.filter((s) => !s.isTerminated);
    const streams = present.length > 0 ? present : activeTab.activeStreams;
    if (streams.length === 0) {
      showToast("There are no log streams to open in a new window");
      return;
    }
    try {
      await AppService.OpenLogWindow(
        activeTab.title,
        streams.map(({ namespace, podName, containerName }) => ({ namespace, podName, containerName })),
        Boolean(activeTab.isPrevious)
      );
    } catch (err: any) {
      console.error("[LOGS] Failed to open dedicated log window:", err);
      showToast(`Could not open a log window: ${err?.message || err}`);
    }
  };

  if (!tabs || tabs.length === 0 || !activeTab) return null;

  const currentContainers = podContainers[activeTab.id] || [];
  const selectedContainer =
    activeTab.containerName || activeTab.activeStreams[0]?.containerName || "";
  const isExec = activeTab.kind === "Exec";
  const isLive = isExec ? activeTab.status === "live" : activeTab.activeStreams.some((s) => s.status === "live");
  const state = activeTab.isTerminated
    ? "terminated"
    : activeTab.status === "error"
    ? "error"
    : activeTab.isPrevious
    ? "previous"
    : isLive
    ? "live"
    : activeTab.status === "connecting"
    ? "connecting"
    : "ended";
  const isExpanded = drawerHeightPx >= Math.round(window.innerHeight * 0.78);
  const presetTarget = {
    activeContext,
    activeNamespace: activeTab.namespace,
    workloadName: activeTab.targetName,
    workloadKind: activeTab.kind,
    onApplyPreset: handleApplyPreset,
  };

  return (
    <section
      data-log-drawer="true"
      aria-label="Logs and shells"
      style={{ height: `${drawerHeightPx}px` }}
      className="log-container border-t border-slate-700 bg-slate-950 flex flex-col relative z-30 flex-shrink-0 text-xs"
    >
      <div
        role="separator"
        aria-orientation="horizontal"
        aria-label="Height of the logs"
        aria-valuenow={Math.round((drawerHeightPx / window.innerHeight) * 100)}
        aria-valuemin={20}
        aria-valuemax={85}
        tabIndex={0}
        onMouseDown={handleHeightResizeStart}
        onKeyDown={handleResizeKeyDown}
        title="Drag to resize, or use the up and down arrow keys"
        className="absolute -top-1 inset-x-0 h-2 cursor-row-resize z-40 group/resizer"
      >
        <div className={`mt-[3px] h-0.5 group-hover/resizer:bg-cyan-400 ${isDraggingHeight ? "bg-cyan-400" : ""}`} />
      </div>

      {/* 1. Open logs and shells */}
      <div className="bg-slate-900 border-b border-slate-800 flex items-center justify-between pr-2 gap-2 select-none flex-shrink-0">
        <div role="tablist" aria-label="Open logs and shells" className="flex min-w-0 overflow-x-auto">
          {tabs.map((tab) => {
            const isActive = tab.id === activeTabId;
            const [Icon, iconLabel] =
              tab.status === "error" || tab.errorMessage
                ? [TriangleAlert, "Failed"]
                : tab.isPrevious
                ? [History, "Previous logs"]
                : tab.kind === "Exec"
                ? [SquareTerminal, "Shell"]
                : tab.kind === "Pod"
                ? [FileText, "Logs"]
                : [Layers, "Combined logs"];

            return (
              <div
                key={tab.id}
                role="presentation"
                className={`flex items-center pr-1.5 border-b-2 flex-shrink-0 ${
                  isActive ? "border-cyan-400 text-slate-100" : "border-transparent text-slate-400 hover:text-slate-100"
                }`}
              >
                {editingTabId === tab.id ? (
                  <input
                    ref={renameInputRef}
                    type="text"
                    value={editingTitle}
                    onChange={(e) => setEditingTitle(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.key === "Enter") {
                        e.preventDefault();
                        e.stopPropagation();
                        handleSaveRename(tab.id);
                      } else if (e.key === "Escape") {
                        e.preventDefault();
                        e.stopPropagation();
                        isCancelingRenameRef.current = true;
                        setEditingTabId(null);
                      }
                    }}
                    onBlur={() => handleSaveRename(tab.id)}
                    aria-label="Tab name"
                    className="field !h-[26px] !w-48 mx-1.5"
                    autoFocus
                  />
                ) : (
                  <button
                    type="button"
                    role="tab"
                    aria-selected={isActive}
                    aria-keyshortcuts="F2 Delete"
                    tabIndex={isActive ? 0 : -1}
                    title={tab.title}
                    onClick={() => setActiveTabId(tab.id)}
                    onDoubleClick={() => handleStartRename(tab)}
                    onKeyDown={(e) => handleTabKeyDown(e, tab)}
                    className="h-9 pl-3 pr-1 flex items-center gap-2 cursor-pointer focus-visible:-outline-offset-2"
                  >
                    <Icon
                      className={`w-4 h-4 flex-shrink-0 ${
                        Icon === TriangleAlert ? "text-rose-400" : Icon === History ? "text-amber-400" : ""
                      }`}
                      aria-label={iconLabel}
                    />
                    <span className={`truncate max-w-52 ${tab.isTerminated ? "line-through" : ""}`}>{tab.title}</span>
                  </button>
                )}
                <button
                  type="button"
                  onClick={() => handleCloseTab(tab.id)}
                  // The Delete key closes a tab, so this needs no Tab stop on the others
                  tabIndex={isActive ? 0 : -1}
                  aria-label={`Close ${tab.title}`}
                  title="Close tab"
                  className="w-5 h-5 flex items-center justify-center rounded cursor-pointer text-slate-400 hover:text-slate-100 hover:bg-slate-700"
                >
                  <X className="w-3.5 h-3.5" />
                </button>
              </div>
            );
          })}
        </div>

        <div className="flex items-center gap-0.5 flex-shrink-0">
          {onTogglePin && (
            <button
              type="button"
              onClick={onTogglePin}
              aria-pressed={isPinned}
              aria-label="Pin to sidebar"
              title={isPinned ? "Unpin from sidebar" : "Pin to sidebar"}
              className="icon-btn icon-btn-sm"
            >
              <Pin className={isPinned ? "fill-current text-cyan-400" : ""} />
            </button>
          )}
          <button
            type="button"
            onClick={handleToggleExpand}
            aria-label={isExpanded ? "Make smaller" : "Make larger"}
            title={isExpanded ? "Make smaller" : "Make larger"}
            className="icon-btn icon-btn-sm"
          >
            {isExpanded ? <Minimize2 /> : <Maximize2 />}
          </button>
          <button
            type="button"
            onClick={handleCloseAll}
            aria-label="Close all tabs"
            title="Close all tabs"
            className="icon-btn icon-btn-sm"
          >
            <X />
          </button>
        </div>
      </div>

      {/* 2. Tools of the active tab */}
      <div className="px-3 py-1.5 bg-slate-900 border-b border-slate-800 flex items-center justify-between gap-2 select-none flex-shrink-0 flex-wrap">
        <div className="flex items-center gap-3 min-w-0 flex-1">
          <LogStatus state={state} />

          {(activeTab.kind === "Pod" || isExec) && currentContainers.length > 0 && (
            <ContainerSelect
              containers={currentContainers}
              selected={selectedContainer}
              onSelect={handleSelectContainer}
            />
          )}

          {!isExec && (
            <StreamChipBar
              streams={activeTab.activeStreams}
              hiddenPods={hiddenPods}
              onTogglePodVisibility={togglePodVisibility}
              onRemoveStream={handleRemoveStream}
              canRemove={true}
              namedElsewhere={activeTab.title}
              trailing={
                <AddStreamButton
                  allPods={allPods}
                  activeStreams={activeTab.activeStreams}
                  onSelectPod={handleAddStream}
                />
              }
            />
          )}
        </div>

        {isExec ? (
          onCopyFiles && (
            <button
              type="button"
              onClick={() =>
                onCopyFiles({
                  namespace: activeTab.namespace,
                  podName: activeTab.targetName,
                  containerName: selectedContainer || activeTab.containerName || undefined,
                  containers: currentContainers.map((c) => c.name),
                })
              }
              className="btn btn-sm"
            >
              <FolderSync />
              Copy files
            </button>
          )
        ) : (
          <div className="flex items-center gap-0.5 flex-shrink-0">
            <LogSearch view={view} />
            <LogToolbarExtras
              {...presetTarget}
              ruleCount={activeTab.filterRules.length + activeTab.highlightRules.length}
              activePresetName={activeTab.activePresetName}
              onOpenFilterModal={() => setFilterModalOpen(true)}
              timeRange={activeTab.timeRange}
              onSelectTimeRange={handleSelectTimeRange}
              disableTimeRange={Boolean(activeTab.isPrevious)}
              onJumpToTimestamp={view.jumpToTimestamp}
              following={activeTab.autoScroll}
              ended={Boolean(activeTab.isPrevious || activeTab.isTerminated)}
              onStopFollowing={toggleAutoScroll}
              onJumpToBottom={view.jumpToEnd}
              showTimestamps={showTimestamps}
              onToggleTimestamps={() => setShowTimestamps(!showTimestamps)}
              wrapLines={wrapLines}
              onToggleWrapLines={() => setWrapLines(!wrapLines)}
              showPrefixes={activeTab.showPrefixes}
              onTogglePrefixes={togglePrefixes}
              visibleLineCount={view.visibleLines.length}
              onExportLogs={view.exportLogs}
              onCopyLogs={view.copyLogs}
              onClearLogs={handleClearActiveTabLogs}
              onPopout={handlePopoutWindow}
            />
          </div>
        )}
      </div>

      {/* 3. Shells, kept in the document while another tab is open */}
      {tabs
        .filter((t) => t.kind === "Exec")
        .map((t) => (
          <div
            key={t.id}
            className={`flex-1 w-full h-full min-h-0 bg-terminal relative ${
              t.id === activeTabId ? "flex flex-col" : "hidden"
            }`}
          >
            <ExecDrawerTab
              contextName={activeContext}
              namespace={t.namespace}
              podName={t.targetName}
              containerName={t.containerName}
              isActive={t.id === activeTabId}
              onStatusChange={(status, errMsg) => handleTabStatusChange(t.id, status, errMsg)}
            />
          </div>
        ))}

      {!isExec && (
        <LogOutput
          key={activeTab.id}
          view={view}
          errorMessage={activeTab.errorMessage}
          target={`${activeTab.namespace}/${activeTab.targetName}`}
          waitingText={isLive ? "Waiting for new lines…" : `Connecting to ${activeTab.title}…`}
          onAdjustFilters={() => setFilterModalOpen(true)}
          errorAction={
            (activeTab.isPrevious ||
              /previous terminated container .* not found/i.test(activeTab.errorMessage || "")) && (
              <div className="flex items-center justify-between gap-3">
                <span>This container has not restarted yet, so it has no previous logs.</span>
                <button type="button" onClick={handleSwitchToLiveLogs} className="btn btn-primary">
                  View live logs
                </button>
              </div>
            )
          }
        />
      )}

      <div className="px-3 h-7 bg-slate-900 border-t border-slate-800 text-[11px] text-slate-400 flex items-center justify-between flex-shrink-0">
        {isExec ? (
          <span>
            <kbd className="kbd">Ctrl+D</kbd> ends the shell. <kbd className="kbd">Shift+F6</kbd> moves the focus out of it.
          </span>
        ) : (
          <LogCounts view={view} />
        )}
        <span>Namespace: {activeTab.namespace}</span>
      </div>

      {filterModalOpen && (
        <LogFilterModal
          {...presetTarget}
          {...logRuleHandlers((change) => updateActiveTab((t) => ({ ...t, ...change(t) })))}
          onClose={() => setFilterModalOpen(false)}
          rules={activeTab.filterRules}
          highlightRules={activeTab.highlightRules}
        />
      )}
    </section>
  );
};
