import React, {
  useState,
  useRef,
  useEffect,
  useMemo,
  useCallback,
  useDeferredValue,
} from "react";
import {
  SquareTerminal,
  FileText,
  X,
  Maximize2,
  Minimize2,
  ChevronDown,
  Trash2,
  ArrowDownCircle,
  Copy,
  Check,
  Search,
  Clock,
  WrapText,
  SlidersHorizontal,
  ChevronUp,
  Pin,
  Box,
  Layers,
  History,
  Tag,
  Radio,
  Plus,
  AlertTriangle,
  ExternalLink,
  FolderSync,
} from "lucide-react";
import * as AppService from "../../../bindings/github.com/teeaa/kermitt/app";
import { ipc } from "../../../wailsjs/go/models";
import { kubeApi } from "../../services/kubeApi";
import {
  LogFilterRule,
  LogHighlightRule,
  LogFilterPreset,
  extractFilterPatterns,
  matchesCompiledFilters,
  compileHighlightRules,
} from "../../hooks/useLogFilters";
import {
  LogTimeRange,
  LogExportFormat,
  getTimeRangeOption,
  formatLogsForExport,
  buildExportFilename,
  parseJumpTimestamp,
  findNearestLogRowByTimestamp,
} from "../../utils/logExportAndTime";
import { playLogContainerGoneBeep } from "../../utils/sound";
import { copyText } from "../../utils/clipboard";
import {
  ProcessedLogLine,
  createProcessedLogLine,
} from "../../utils/logParser";
import { logFilterWorkerClient } from "../../utils/logFilterWorkerClient";
import { LogFilterModal } from "./LogFilterModal";
import { LogToolbarExtras } from "./LogToolbarExtras";
import { AddStreamPopover } from "./AddStreamPopover";
import { StreamChipBar } from "./StreamChipBar";
import { ExecTerminalView } from "./ExecTerminalView";
import { HistoryInput } from "../Common/HistoryInput";
import {
  LogLineItem,
  STREAM_COLORS,
  getDeterministicColor,
  formatErrorMessage,
} from "./LogLineItem";

export { STREAM_COLORS, getDeterministicColor, formatErrorMessage };

const STORAGE_KEY_DRAWER_HEIGHT = "kermitt_log_drawer_height";
const STORAGE_KEY_SHOW_TIMESTAMPS = "kermitt:log-show-timestamps";
const STORAGE_KEY_WRAP_LINES = "kermitt:log-wrap-lines";

export type LogLine = ProcessedLogLine;

export type FilterRule = LogFilterRule;

export interface LogStreamTarget {
  streamId: string;
  namespace: string;
  podName: string;
  containerName: string;
  color: string;
  status?: "connecting" | "streaming" | "live" | "ended" | "error";
  errorMessage?: string;
  isTerminated?: boolean;
}

export type LogStream = LogStreamTarget;

export interface LogTabSession {
  id: string;
  title: string;
  isCustomTitle?: boolean; // Set to true only if the user explicitly renamed the tab
  kind?: string;
  namespace: string;
  targetName: string;
  containerName?: string;
  activeStreams: LogStream[];
  lines: LogLine[];
  searchQuery: string;
  filterRules: FilterRule[];
  highlightRules: LogHighlightRule[];
  activePresetName?: string | null;
  timeRange: LogTimeRange;
  autoScroll: boolean;
  showPrefixes: boolean;
  isPrevious?: boolean;
  status?: "connecting" | "streaming" | "live" | "ended" | "error";
  errorMessage?: string;
  isTerminated?: boolean;
}

export const deriveTabTitle = (streams: LogStreamTarget[]): string => {
  if (!streams || streams.length === 0) {
    return "Log Viewer";
  }
  if (streams.length === 1) {
    return streams[0].podName || "Log Viewer";
  }
  const uniquePods = new Set(streams.map((s) => s.podName)).size;
  if (uniquePods > 1) {
    return `Combined (${uniquePods} pods)`;
  }
  return `${streams[0].podName || "Pod"} (${streams.length} containers)`;
};

export interface WorkloadTarget {
  kind: string;
  name: string;
  namespace: string;
  title?: string;
}

export interface LogDrawerProps {
  pod?: ipc.PodSummary | null;
  execPod?: ipc.PodSummary | null;
  execTimestamp?: number;
  workload?: WorkloadTarget | null;
  combinedPods?: ipc.PodSummary[] | null;
  allPods?: ipc.PodSummary[];
  activeContext?: string;
  containers?: ipc.ContainerDetail[];
  selectedContainer?: string;
  onSelectContainer?: (containerName: string) => void;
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
  activeContext,
  containers: containersProp,
  selectedContainer: selectedContainerProp,
  onSelectContainer: onSelectContainerProp,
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

  // Set of line IDs whose JSON is expanded in pretty-print multi-line view
  const [expandedLines, setExpandedLines] = useState<Set<string>>(new Set());
  const [copiedJsonLineId, setCopiedJsonLineId] = useState<string | null>(null);
  const [drawerToast, setDrawerToast] = useState<string | null>(null);

  // Hidden pod names in multiplexed view per tab (allows toggling individual pods on/off)
  const [hiddenPodsByTab, setHiddenPodsByTab] = useState<Record<string, string[]>>({});

  // Single-pod container list state (for single pod tabs)
  const [podContainers, setPodContainers] = useState<Record<string, ipc.ContainerDetail[]>>({});
  const [activeContainerOverride, setActiveContainerOverride] = useState<Record<string, string>>({});
  const [containerDropdownOpen, setContainerDropdownOpen] = useState(false);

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
  const [copiedLogs, setCopiedLogs] = useState(false);
  const [isSearchOpen, setIsSearchOpen] = useState(false);
  const [activeMatchIndex, setActiveMatchIndex] = useState(0);
  const [filterModalOpen, setFilterModalOpen] = useState(false);
  const [jumpHighlightLineId, setJumpHighlightLineId] = useState<string | null>(null);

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

  // Add stream popover state
  const [addStreamOpen, setAddStreamOpen] = useState(false);

  // Tab title inline renaming state
  const [editingTabId, setEditingTabId] = useState<string | null>(null);
  const [editingTitle, setEditingTitle] = useState("");
  const renameInputRef = useRef<HTMLInputElement>(null);
  const isCancelingRenameRef = useRef(false);

  // Refs for auto-scroll and elements
  const logContainerRef = useRef<HTMLDivElement>(null);
  const bottomAnchorRef = useRef<HTMLDivElement>(null);
  const searchInputRef = useRef<HTMLInputElement>(null);
  const dropdownRef = useRef<HTMLDivElement>(null);

  // Registry of all active stream subscriptions: streamId -> { unsubscribe, stop }
  const activeStreamsRegistryRef = useRef<
    Map<string, { tabId: string; unsubscribe: () => void; stop: () => void }>
  >(new Map());

  // Streams explicitly stopped by user actions (tab close, container switch, time-range switch)
  // so they never trigger the container-gone audio beep.
  const manualStopStreamIdsRef = useRef<Set<string>>(new Set());

  // Track currently active tab id & kind in a ref for async callbacks
  const activeTabInfoRef = useRef<{ id: string; kind?: string }>({ id: "", kind: undefined });

  // Ingestion buffer queue to decouple high-frequency stream events from React render passes
  const incomingQueuesRef = useRef<Map<string, ProcessedLogLine[]>>(new Map());

  // Close dropdowns on click outside
  useEffect(() => {
    const handleClickOutside = (e: MouseEvent) => {
      if (dropdownRef.current && !dropdownRef.current.contains(e.target as Node)) {
        setContainerDropdownOpen(false);
      }
    };
    document.addEventListener("mousedown", handleClickOutside);
    return () => document.removeEventListener("mousedown", handleClickOutside);
  }, []);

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
          const combined = t.lines.concat(drained);
          const MAX_BUFFER = 10000;
          const capped =
            combined.length > MAX_BUFFER
              ? combined.slice(combined.length - MAX_BUFFER)
              : combined;

          return {
            ...t,
            lines: capped,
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
    return () => {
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

  // Helper to safely append an incoming log line to a tab session's buffer queue
  const appendLogLine = useCallback((tabId: string, lineData: any) => {
    const processed: ProcessedLogLine =
      lineData && "lower" in lineData && "level" in lineData
        ? (lineData as ProcessedLogLine)
        : createProcessedLogLine({
            id: lineData.id,
            streamId: lineData.streamId,
            namespace: lineData.namespace,
            podName: lineData.podName,
            containerName: lineData.containerName || "",
            timestamp: lineData.timestamp,
            line: lineData.line,
            raw: lineData.raw,
            isStderr: Boolean(lineData.isStderr),
            color: lineData.color || "#38bdf8",
          });

    let queue = incomingQueuesRef.current.get(tabId);
    if (!queue) {
      queue = [];
      incomingQueuesRef.current.set(tabId, queue);
    }
    queue.push(processed);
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

  // Helper to start streaming a specific pod container and wire to tab
  const startStreamForPod = useCallback(
    async (
      tabId: string,
      namespace: string,
      podName: string,
      containerName: string,
      color: string,
      previous = false,
      timeRange: LogTimeRange = "default"
    ): Promise<LogStreamTarget | null> => {
      // Transition tab into connecting state and clear any previous error
      setTabs((prev) =>
        prev.map((t) =>
          t.id === tabId ? { ...t, status: "connecting", errorMessage: undefined } : t
        )
      );

      const rangeOpt = getTimeRangeOption(timeRange);

      try {
        let resolvedStreamId = "";
        const { streamId, unsubscribe } = await kubeApi.startAndSubscribeLogStream(
          new ipc.LogStreamRequest({
            namespace,
            podName,
            containerName,
            follow: !previous,
            previous,
            timestamps: true,
            sinceSeconds: !previous && rangeOpt.sinceSeconds ? rangeOpt.sinceSeconds : undefined,
            allLines: !previous && Boolean(rangeOpt.allLines),
          }),
          (payload) => {
            const sid = payload.streamId || resolvedStreamId;
            const line = createProcessedLogLine({
              streamId: sid,
              namespace,
              podName,
              containerName: payload.containerName || containerName,
              timestamp: payload.timestamp,
              line: payload.line,
              raw: payload.line,
              isStderr: payload.isStderr,
              color,
            });
            appendLogLine(tabId, line);
          },
          (reason, sid) => {
            const targetSid = sid || resolvedStreamId;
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
            setTabs((prev) =>
              prev.map((t) => {
                if (t.id !== tabId) return t;
                return {
                  ...t,
                  status: t.lines.length > 0 ? "ended" : t.status,
                  activeStreams: t.activeStreams.map((s) =>
                    s.streamId === targetSid ? { ...s, status: "ended" } : s
                  ),
                };
              })
            );
          },
          (streamErr, sid) => {
            const targetSid = sid || resolvedStreamId;
            console.warn("[LOGS] Stream error event received:", {
              streamId: targetSid,
              streamErr,
            });
            const errMsg =
              streamErr?.error || streamErr?.message || String(streamErr) || "Stream encountered an error";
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
          }
        );
        resolvedStreamId = streamId;

        const stop = () => {
          kubeApi.stopLogStream(streamId).catch(() => {});
        };

        activeStreamsRegistryRef.current.set(streamId, { tabId, unsubscribe, stop });

        return {
          streamId,
          namespace,
          podName,
          containerName,
          color,
          status: "live",
        };
      } catch (err: any) {
        console.error("[LOGS] Failed to start stream for pod:", { podName, err });
        const errMsg = err?.message || String(err) || `Failed to open log stream for ${podName}`;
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
        return null;
      }
    },
    [appendLogLine]
  );

  // Create or switch to Pod tab session when `pod` prop changes
  useEffect(() => {
    if (!pod) return;
    // Guard against running when combinedPods is active
    if (combinedPods && combinedPods.length > 0) return;

    const tabId = `pod-${pod.namespace}-${pod.name}${initialPrevious ? "-prev" : ""}`;

    const chosenContainer =
      selectedContainerProp ||
      activeContainerOverride[tabId] ||
      pod.containers?.[0] ||
      "";

    let shouldStart = false;

    setTabs((currentTabs) => {
      const existing = currentTabs.find((t) => t.id === tabId);
      if (existing) {
        return currentTabs;
      }

      shouldStart = true;

      const newSession: LogTabSession = {
        id: tabId,
        title: pod.name,
        isCustomTitle: false,
        kind: "Pod",
        namespace: pod.namespace,
        targetName: pod.name,
        activeStreams: [],
        lines: [],
        searchQuery: "",
        filterRules: [],
        highlightRules: [],
        timeRange: "default",
        autoScroll: !initialPrevious,
        showPrefixes: false,
        isPrevious: initialPrevious,
        status: "connecting",
      };

      return currentTabs.length === 0 ? [newSession] : [...currentTabs, newSession];
    });

    setActiveTabId(tabId);

    if (shouldStart) {
      // Async start streaming for pod
      startStreamForPod(
        tabId,
        pod.namespace,
        pod.name,
        chosenContainer,
        getDeterministicColor(pod.name),
        initialPrevious
      ).then((streamTarget) => {
        if (streamTarget) {
          setTabs((prev) =>
            prev.map((t) =>
              t.id === tabId ? { ...t, activeStreams: [streamTarget] } : t
            )
          );
        }
      });
    }

    // Async fetch container details if not provided
    if (!containersProp || containersProp.length === 0) {
      kubeApi
        .getContainerDetails(pod.namespace, pod.name)
        .then((details) => {
          setPodContainers((prev) => ({ ...prev, [tabId]: details || [] }));
        })
        .catch(() => {});
    } else {
      setPodContainers((prev) => ({ ...prev, [tabId]: containersProp }));
    }
  }, [pod, initialPrevious, selectedContainerProp, startStreamForPod, containersProp, activeContainerOverride, combinedPods]);

  // Listen for real-time pod lifecycle terminations via Informers (k8s:resource:changed)
  useEffect(() => {
    const unsub = kubeApi.subscribeToResourceChanges((event) => {
      if (event.resourceType !== "pod") return;
      const { action, name: podName, namespace, phase } = event;
      const isTerminated =
        action === "delete" ||
        phase === "Terminated" ||
        phase === "Failed" ||
        phase === "Completed";

      if (!isTerminated) return;

      setTabs((prevTabs) => {
        let anyModified = false;
        const updatedTabs = prevTabs.map((tab) => {
          const matchingStreams = tab.activeStreams.filter(
            (s) => s.podName === podName && (!namespace || s.namespace === namespace)
          );
          const isDirectPod =
            tab.kind === "Pod" &&
            tab.targetName === podName &&
            (!namespace || tab.namespace === namespace);

          if (matchingStreams.length === 0 && !isDirectPod) {
            return tab;
          }

          if (tab.isTerminated) {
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

          const nowIso = new Date().toISOString();
          const systemNoticeLine = createProcessedLogLine({
            streamId: matchingStreams[0]?.streamId || "system",
            namespace: namespace || tab.namespace,
            podName: podName,
            containerName: matchingStreams[0]?.containerName || "system",
            timestamp: nowIso,
            line: `[SYSTEM] Pod "${podName}" terminated / deleted from cluster. Log stream disconnected at ${nowIso}.`,
            raw: `[SYSTEM] Pod "${podName}" terminated / deleted from cluster. Log stream disconnected at ${nowIso}.`,
            isStderr: false,
            color: "#f59e0b",
            isSystemBanner: true,
          });

          return {
            ...tab,
            isTerminated: true,
            status: "ended" as const,
            autoScroll: false,
            lines: [...tab.lines, systemNoticeLine],
            activeStreams: tab.activeStreams.map((s) =>
              s.podName === podName && (!namespace || s.namespace === namespace)
                ? { ...s, status: "ended" as const, isTerminated: true }
                : s
            ),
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
    const chosenContainer =
      selectedContainerProp ||
      activeContainerOverride[tabId] ||
      execPod.containers?.[0] ||
      "";

    setTabs((currentTabs) => {
      const existing = currentTabs.find((t) => t.id === tabId);
      if (existing) {
        return currentTabs;
      }

      const newSession: LogTabSession = {
        id: tabId,
        title: `>_ sh: ${execPod.name}`,
        isCustomTitle: false,
        kind: "Exec",
        namespace: execPod.namespace,
        targetName: execPod.name,
        containerName: chosenContainer,
        activeStreams: [],
        lines: [],
        searchQuery: "",
        filterRules: [],
        highlightRules: [],
        timeRange: "default",
        autoScroll: false,
        showPrefixes: false,
        status: "connecting",
      };

      return currentTabs.length === 0 ? [newSession] : [...currentTabs, newSession];
    });

    setActiveTabId(tabId);

    // Fetch container details for container selector
    if (!containersProp || containersProp.length === 0) {
      kubeApi
        .getContainerDetails(execPod.namespace, execPod.name)
        .then((details) => {
          setPodContainers((prev) => ({ ...prev, [tabId]: details || [] }));
        })
        .catch(() => {});
    } else {
      setPodContainers((prev) => ({ ...prev, [tabId]: containersProp }));
    }
  }, [execPod, execTimestamp, selectedContainerProp, containersProp, activeContainerOverride]);

  // Create or switch to Controller tab session when `workload` prop changes
  useEffect(() => {
    if (!workload) return;
    if (combinedPods && combinedPods.length > 0) return;

    const tabId = `workload-${workload.kind.toLowerCase()}-${workload.namespace}-${workload.name}`;

    let shouldFetch = false;

    setTabs((currentTabs) => {
      const existing = currentTabs.find((t) => t.id === tabId);
      if (existing) {
        return currentTabs;
      }

      shouldFetch = true;

      const newSession: LogTabSession = {
        id: tabId,
        title: `${workload.name} (${workload.kind})`,
        isCustomTitle: false,
        kind: workload.kind,
        namespace: workload.namespace,
        targetName: workload.name,
        activeStreams: [],
        lines: [],
        searchQuery: "",
        filterRules: [],
        highlightRules: [],
        timeRange: "default",
        autoScroll: true,
        showPrefixes: true,
      };

      return currentTabs.length === 0 ? [newSession] : [...currentTabs, newSession];
    });

    setActiveTabId(tabId);

    if (shouldFetch) {
      // Resolve controller pods and stream simultaneously
      kubeApi
        .getControllerPods(workload.namespace, workload.kind, workload.name)
        .then(async (resolvedPods) => {
          if (!resolvedPods || resolvedPods.length === 0) {
            appendLogLine(tabId, {
              id: `sys-${Date.now()}`,
              streamId: "system",
              namespace: workload.namespace,
              podName: workload.name,
              containerName: "controller",
              line: `[INFO] No active pods currently found matching ${workload.kind} "${workload.name}" in namespace "${workload.namespace}".`,
              isStderr: false,
              color: "#94a3b8",
            });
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
                      : `${workload.name} (${resolvedPods.length} ${
                          resolvedPods.length === 1 ? "pod" : "pods"
                        })`,
                  }
                : t
            )
          );

          // Stream up to 25 pods concurrently
          const streamPromises = resolvedPods.slice(0, 25).map((p, idx) => {
            const color = STREAM_COLORS[idx % STREAM_COLORS.length];
            const defaultCont = p.containers?.[0] || "";
            return startStreamForPod(
              tabId,
              p.namespace,
              p.name,
              defaultCont,
              color,
              false
            );
          });

          const results = await Promise.all(streamPromises);
          const validStreams = results.filter(
            (s): s is LogStreamTarget => s !== null
          );

          setTabs((prev) =>
            prev.map((t) =>
              t.id === tabId ? { ...t, activeStreams: validStreams } : t
            )
          );
        })
        .catch((err) => {
          console.error("[LOGS] Failed to resolve controller pods:", err);
          appendLogLine(tabId, {
            id: `sys-${Date.now()}`,
            streamId: "system",
            namespace: workload.namespace,
            podName: workload.name,
            containerName: "controller",
            line: `[ERROR] Failed to resolve pods for ${workload.kind} "${workload.name}": ${err?.message || err}`,
            isStderr: true,
            color: "#f87171",
          });
        });
    }
  }, [workload, startStreamForPod, appendLogLine, combinedPods]);

  // Track opened combined signatures to avoid re-creating on re-renders
  const lastOpenedCombinedSigRef = useRef<string>("");

  // Create or switch to Combined Pods tab session when `combinedPods` prop changes
  useEffect(() => {
    if (!combinedPods || combinedPods.length === 0) return;

    const signature = combinedPods
      .map((p) => p.name)
      .sort()
      .join("-");
    const tabId = `combined-${signature}`;

    // If this combined session was already opened, just focus it
    if (lastOpenedCombinedSigRef.current === signature) {
      setActiveTabId(tabId);
      return;
    }
    lastOpenedCombinedSigRef.current = signature;

    const title = `Combined (${combinedPods.length} pods)`;
    const namespace = combinedPods[0]?.namespace || "";

    const newSession: LogTabSession = {
      id: tabId,
      title,
      isCustomTitle: false,
      kind: "Combined",
      namespace,
      targetName: title,
      activeStreams: [],
      lines: [],
      searchQuery: "",
      filterRules: [],
      highlightRules: [],
      timeRange: "default",
      autoScroll: true,
      showPrefixes: true,
    };

    let shouldStart = false;

    // Atomically set new tab: replace empty state or append cleanly without triggering single-pod openers
    setTabs((prev) => {
      const existing = prev.find((t) => t.id === tabId);
      if (existing) {
        return prev;
      }
      shouldStart = true;
      return prev.length === 0 ? [newSession] : [...prev, newSession];
    });

    setActiveTabId(tabId);

    if (shouldStart) {
      // Concurrently stream all pods in combinedPods (up to 25 pods)
      const streamPromises = combinedPods.slice(0, 25).map((p, idx) => {
        const color = STREAM_COLORS[idx % STREAM_COLORS.length];
        const defaultCont = p.containers?.[0] || p.name;
        return startStreamForPod(
          tabId,
          p.namespace,
          p.name,
          defaultCont,
          color,
          false
        );
      });

      Promise.all(streamPromises).then((results) => {
        const validStreams = results.filter(
          (s): s is LogStreamTarget => s !== null
        );
        setTabs((prev) =>
          prev.map((t) =>
            t.id === tabId ? { ...t, activeStreams: validStreams } : t
          )
        );
      });
    }
  }, [combinedPods, startStreamForPod]);

  // Active Tab reference
  const activeTab = useMemo(() => {
    return tabs.find((t) => t.id === activeTabId) || tabs[0] || null;
  }, [tabs, activeTabId]);

  useEffect(() => {
    activeTabInfoRef.current = { id: activeTab?.id || "", kind: activeTab?.kind };
  }, [activeTab?.id, activeTab?.kind]);

  // Close a specific tab and release all its stream sessions
  const handleCloseTab = useCallback(
    (e: React.MouseEvent, tabIdToClose: string) => {
      e.stopPropagation();

      // Clean up streams for this tab
      activeStreamsRegistryRef.current.forEach(({ tabId, unsubscribe, stop }, streamId) => {
        if (tabId === tabIdToClose) {
          manualStopStreamIdsRef.current.add(streamId);
          try {
            unsubscribe();
          } catch {}
          try {
            stop();
          } catch {}
          activeStreamsRegistryRef.current.delete(streamId);
        }
      });

      incomingQueuesRef.current.delete(tabIdToClose);
      setTabs((prev) => {
        const remaining = prev.filter((t) => t.id !== tabIdToClose);
        if (remaining.length === 0) {
          onClose();
          return [];
        }
        if (activeTabId === tabIdToClose) {
          const nextActive = remaining[remaining.length - 1];
          setActiveTabId(nextActive.id);
        }
        return remaining;
      });
    },
    [activeTabId, onClose]
  );

  // Close entire drawer and all open streams
  const handleCloseAll = useCallback(() => {
    activeStreamsRegistryRef.current.forEach(({ unsubscribe, stop }, streamId) => {
      manualStopStreamIdsRef.current.add(streamId);
      try {
        unsubscribe();
      } catch {}
      try {
        stop();
      } catch {}
    });
    activeStreamsRegistryRef.current.clear();
    incomingQueuesRef.current.clear();
    setTabs([]);
    onClose();
  }, [onClose]);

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
  const handleStartRename = useCallback((tab: LogTabSession, e?: React.MouseEvent) => {
    e?.stopPropagation();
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
      setAddStreamOpen(false);

      // Pick a distinct color not currently in use if possible
      const usedColors = new Set(activeTab.activeStreams.map((s) => s.color));
      const chosenColor =
        STREAM_COLORS.find((c) => !usedColors.has(c)) ||
        getDeterministicColor(targetPod.name);

      const defaultContainer = targetPod.containers?.[0] || targetPod.name;
      const streamTarget = await startStreamForPod(
        activeTab.id,
        targetPod.namespace,
        targetPod.name,
        defaultContainer,
        chosenColor,
        false
      );

      if (streamTarget) {
        updateActiveTab((t) => {
          const updatedStreams = [...t.activeStreams, streamTarget];
          return {
            ...t,
            activeStreams: updatedStreams,
            showPrefixes: true,
            title: t.isCustomTitle ? t.title : deriveTabTitle(updatedStreams),
          };
        });
      }
    },
    [activeTab, startStreamForPod, updateActiveTab]
  );

  // Container selector for single-pod or exec tabs
  const handleSelectContainer = useCallback(
    async (containerName: string) => {
      if (!activeTab || (activeTab.kind !== "Pod" && activeTab.kind !== "Exec")) return;
      setActiveContainerOverride((prev) => ({
        ...prev,
        [activeTab.id]: containerName,
      }));
      onSelectContainerProp?.(containerName);

      if (activeTab.kind === "Exec") {
        updateActiveTab((t) => ({ ...t, containerName }));
        return;
      }

      // Stop old stream
      activeStreamsRegistryRef.current.forEach(({ tabId, unsubscribe, stop }, sId) => {
        if (tabId === activeTab.id) {
          manualStopStreamIdsRef.current.add(sId);
          try {
            unsubscribe();
          } catch {}
          try {
            stop();
          } catch {}
          activeStreamsRegistryRef.current.delete(sId);
        }
      });

      // Restart stream on new container
      updateActiveTab((t) => ({ ...t, lines: [], activeStreams: [] }));
      const newStream = await startStreamForPod(
        activeTab.id,
        activeTab.namespace,
        activeTab.targetName,
        containerName,
        STREAM_COLORS[0],
        activeTab.isPrevious,
        activeTab.timeRange
      );
      if (newStream) {
        updateActiveTab((t) => ({ ...t, activeStreams: [newStream] }));
      }
    },
    [activeTab, onSelectContainerProp, startStreamForPod, updateActiveTab]
  );

  // Quick action: switch active tab from previous logs to live logs
  const handleSwitchToLiveLogs = useCallback(async () => {
    if (!activeTab) return;

    // Stop old stream(s) for this tab
    activeStreamsRegistryRef.current.forEach(({ tabId, unsubscribe, stop }, sId) => {
      if (tabId === activeTab.id) {
        manualStopStreamIdsRef.current.add(sId);
        try {
          unsubscribe();
        } catch {}
        try {
          stop();
        } catch {}
        activeStreamsRegistryRef.current.delete(sId);
      }
    });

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
      activeContainerOverride[activeTab.id] ||
      activeTab.activeStreams[0]?.containerName ||
      (podContainers[activeTab.id]?.[0]?.name) ||
      selectedContainerProp ||
      "";

    const newStream = await startStreamForPod(
      activeTab.id,
      activeTab.namespace,
      activeTab.targetName,
      targetContainer,
      STREAM_COLORS[0],
      false // live streaming
    );

    if (newStream) {
      updateActiveTab((t) => ({
        ...t,
        activeStreams: [newStream],
        status: "streaming",
      }));
    }
  }, [
    activeTab,
    activeContainerOverride,
    podContainers,
    selectedContainerProp,
    startStreamForPod,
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
      const minH = window.innerHeight * 0.2;
      const maxH = window.innerHeight * 0.85;
      const nextH = Math.min(maxH, Math.max(minH, startHeight + deltaY));
      setDrawerHeightPx(Math.round(nextH));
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

  const handleToggleExpand = () => {
    const maxHeight = Math.round(window.innerHeight * 0.82);
    if (drawerHeightPx >= maxHeight - 15) {
      setDrawerHeightPx(Math.round(window.innerHeight * 0.38));
    } else {
      setDrawerHeightPx(maxHeight);
    }
  };

  // Local immediate state for search input to decouple keystroke typing from background filtering
  const [searchInput, setSearchInput] = useState("");
  const deferredQuery = useDeferredValue(searchInput);
  const [workerFilteredIndices, setWorkerFilteredIndices] = useState<number[] | null>(null);

  // Virtualized list scroll tracking
  const [scrollTop, setScrollTop] = useState(0);
  const scrollRafRef = useRef<number | null>(null);

  // Synchronize local searchInput when switching active tab
  useEffect(() => {
    setSearchInput(activeTab?.searchQuery || "");
    // oxlint-disable-next-line react-hooks/exhaustive-deps -- only on tab switch; searchQuery lags behind typing and would overwrite it
  }, [activeTab?.id]);

  // Keep activeTab.searchQuery updated with deferredQuery
  useEffect(() => {
    if (activeTab && activeTab.searchQuery !== deferredQuery) {
      updateActiveTab((t) => ({ ...t, searchQuery: deferredQuery }));
    }
    // oxlint-disable-next-line react-hooks/exhaustive-deps -- activeTab changes with every batch of log lines
  }, [deferredQuery, activeTab?.id, updateActiveTab]);

  // Web Worker off-thread filtering for buffers >= 2,000 lines
  useEffect(() => {
    if (!activeTab || activeTab.kind === "Exec") return;
    const q = deferredQuery.trim().toLowerCase();
    if (!q || !isSearchOpen) {
      setWorkerFilteredIndices(null);
      return;
    }

    if (activeTab.lines.length >= 2000) {
      let isSubscribed = true;
      const lowerLines = activeTab.lines.map((l) => l.lower);
      logFilterWorkerClient.filter(q, lowerLines).then((indices) => {
        if (isSubscribed) {
          setWorkerFilteredIndices(indices);
        }
      });
      return () => {
        isSubscribed = false;
      };
    } else {
      setWorkerFilteredIndices(null);
    }
    // oxlint-disable-next-line react-hooks/exhaustive-deps -- lists the activeTab fields it reads, so other tab changes do not re-filter large logs
  }, [deferredQuery, isSearchOpen, activeTab?.id, activeTab?.lines, activeTab?.kind]);

  // Filtered indices: uses worker results for >= 2000 lines, synchronous inline for < 2000 lines
  const filteredIndices = useMemo<number[] | null>(() => {
    if (!activeTab || !isSearchOpen) return null;
    const q = deferredQuery.trim().toLowerCase();
    if (!q) return null;

    if (activeTab.lines.length >= 2000) {
      return workerFilteredIndices;
    }

    // Fast-path synchronous main-thread filtering for < 2000 lines using pre-lowercased string
    const matches: number[] = [];
    const lines = activeTab.lines;
    const len = lines.length;
    for (let i = 0; i < len; i++) {
      if (lines[i].lower.includes(q)) {
        matches.push(i);
      }
    }
    return matches;
  }, [activeTab, isSearchOpen, deferredQuery, workerFilteredIndices]);

  // Visible lines: zero-allocation evaluation of hidden pods and compiled substring/regex filter rules
  const visibleLines = useMemo<ProcessedLogLine[]>(() => {
    if (!activeTab) return [];
    const hiddenList = hiddenPodsByTab[activeTab.id] || [];
    const compiledFilters = extractFilterPatterns(activeTab.filterRules || []);
    const hasHidden = hiddenList.length > 0;

    const allLines = activeTab.lines;
    const result: ProcessedLogLine[] = [];

    if (filteredIndices !== null) {
      for (let k = 0; k < filteredIndices.length; k++) {
        const line = allLines[filteredIndices[k]];
        if (!line) continue;
        if (hasHidden && hiddenList.includes(line.podName)) continue;
        if (compiledFilters.hasAny && !matchesCompiledFilters(line.raw ?? line.line, line.lower, compiledFilters)) {
          continue;
        }
        result.push(line);
      }
    } else {
      for (let i = 0; i < allLines.length; i++) {
        const line = allLines[i];
        if (hasHidden && hiddenList.includes(line.podName)) continue;
        if (compiledFilters.hasAny && !matchesCompiledFilters(line.raw ?? line.line, line.lower, compiledFilters)) {
          continue;
        }
        result.push(line);
      }
    }

    return result;
  }, [activeTab, hiddenPodsByTab, filteredIndices]);

  // Pre-compile active color-coded highlight rules for the active tab
  const compiledHighlights = useMemo(
    () => compileHighlightRules(activeTab?.highlightRules || []),
    [activeTab?.highlightRules]
  );

  // Helper to show a brief drawer toast
  const showDrawerToast = useCallback(
    (msg: string) => {
      setDrawerToast(msg);
      onToast?.(msg);
      setTimeout(() => setDrawerToast(null), 3000);
    },
    [onToast]
  );

  // Restart active tab streams with a new quick time-range (Last 5m / 15m / 1h / Since restart)
  const handleSelectTimeRange = useCallback(
    async (nextRange: LogTimeRange) => {
      if (!activeTab || activeTab.kind === "Exec" || activeTab.isPrevious) return;

      const currentStreams = [...activeTab.activeStreams];
      // Stop existing streams cleanly without triggering container-gone beep
      activeStreamsRegistryRef.current.forEach(({ tabId, unsubscribe, stop }, sId) => {
        if (tabId === activeTab.id) {
          manualStopStreamIdsRef.current.add(sId);
          try {
            unsubscribe();
          } catch {}
          try {
            stop();
          } catch {}
          activeStreamsRegistryRef.current.delete(sId);
        }
      });

      incomingQueuesRef.current.delete(activeTab.id);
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
                  activeContainerOverride[activeTab.id] ||
                  activeTab.containerName ||
                  podContainers[activeTab.id]?.[0]?.name ||
                  "",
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
      const valid = restarted.filter((s): s is LogStreamTarget => s !== null);
      updateActiveTab((t) => ({
        ...t,
        activeStreams: valid,
        status: valid.length > 0 ? "streaming" : t.status,
      }));
      showDrawerToast(`Time range set to ${getTimeRangeOption(nextRange).label}`);
    },
    [
      activeTab,
      activeContainerOverride,
      podContainers,
      startStreamForPod,
      updateActiveTab,
      showDrawerToast,
    ]
  );

  // Jump-to-timestamp handler
  const handleJumpToTimestamp = useCallback(
    (rawInput: string) => {
      if (!activeTab || visibleLines.length === 0) {
        showDrawerToast("No log lines available to jump to");
        return;
      }
      const targetMs = parseJumpTimestamp(rawInput, visibleLines);
      if (targetMs === null) {
        showDrawerToast(`Could not parse timestamp "${rawInput}" (try 14:32:05 or -5m)`);
        return;
      }
      const rowIdx = findNearestLogRowByTimestamp(visibleLines, targetMs);
      if (rowIdx < 0) {
        showDrawerToast("No timestamped log lines found in current view");
        return;
      }
      const matchedLine = visibleLines[rowIdx];
      updateActiveTab((t) => ({ ...t, autoScroll: false }));
      setJumpHighlightLineId(matchedLine.id);
      setTimeout(() => {
        setJumpHighlightLineId((cur) => (cur === matchedLine.id ? null : cur));
      }, 2800);

      if (logContainerRef.current) {
        const targetScrollTop = Math.max(
          0,
          rowIdx * 26 - logContainerRef.current.clientHeight / 2
        );
        logContainerRef.current.scrollTo({ top: targetScrollTop, behavior: "smooth" });
      }
      showDrawerToast(
        `Jumped to line ${rowIdx + 1}${matchedLine.timestamp ? ` (${matchedLine.timestamp})` : ""}`
      );
    },
    [activeTab, visibleLines, updateActiveTab, showDrawerToast]
  );

  // Export current filtered/multiplexed log view to .log / .json / .txt
  const handleExportLogs = useCallback(
    async (format: LogExportFormat) => {
      if (!activeTab || visibleLines.length === 0) return;
      try {
        const content = formatLogsForExport(visibleLines, format, {
          showPrefixes: activeTab.showPrefixes || activeTab.activeStreams.length > 1,
          showTimestamps,
        });
        const defaultName = buildExportFilename(activeTab.targetName || activeTab.title, format);
        const savedPath = await kubeApi.exportLogsToFile(defaultName, format, content);
        if (savedPath) {
          const shortName = savedPath.split(/[\\/]/).pop() || savedPath;
          showDrawerToast(`Exported ${visibleLines.length} lines to ${shortName}`);
        }
      } catch (err: any) {
        showDrawerToast(`Export failed: ${err?.message || err}`);
      }
    },
    [activeTab, visibleLines, showTimestamps, showDrawerToast]
  );

  // Apply a saved preset to the active log tab
  const handleApplyPreset = useCallback(
    (preset: LogFilterPreset) => {
      updateActiveTab((t) => ({
        ...t,
        filterRules: preset.filterRules.map((r) => ({ ...r })),
        highlightRules: preset.highlightRules.map((h) => ({ ...h })),
        activePresetName: preset.name,
      }));
      showDrawerToast(`Applied preset "${preset.name}"`);
    },
    [updateActiveTab, showDrawerToast]
  );

  // Count search matches in visible lines and build match-to-row index map
  const { totalSearchMatches, matchRowIndices } = useMemo(() => {
    if (!activeTab || !isSearchOpen) return { totalSearchMatches: 0, matchRowIndices: [] };
    const q = deferredQuery.trim().toLowerCase();
    if (!q) return { totalSearchMatches: 0, matchRowIndices: [] };

    let count = 0;
    const rowIndices: number[] = [];
    const len = visibleLines.length;
    for (let r = 0; r < len; r++) {
      const lineLower = visibleLines[r].lower;
      let pos = 0;
      while ((pos = lineLower.indexOf(q, pos)) !== -1) {
        rowIndices.push(r);
        count++;
        pos += q.length;
      }
    }
    return { totalSearchMatches: count, matchRowIndices: rowIndices };
  }, [activeTab, isSearchOpen, deferredQuery, visibleLines]);

  useEffect(() => {
    if (activeMatchIndex >= totalSearchMatches && totalSearchMatches > 0) {
      setActiveMatchIndex(totalSearchMatches - 1);
    }
  }, [totalSearchMatches, activeMatchIndex]);

  useEffect(() => {
    if (isSearchOpen) {
      setTimeout(() => {
        searchInputRef.current?.focus();
        searchInputRef.current?.select();
      }, 50);
    }
  }, [isSearchOpen]);

  // Auto-scroll to active search match using virtual row position
  useEffect(() => {
    if (isSearchOpen && totalSearchMatches > 0 && matchRowIndices.length > 0) {
      const targetRow = matchRowIndices[activeMatchIndex];
      if (targetRow !== undefined && logContainerRef.current) {
        const rowHeight = 26;
        const targetScrollTop = Math.max(
          0,
          targetRow * rowHeight - logContainerRef.current.clientHeight / 2
        );
        logContainerRef.current.scrollTo({ top: targetScrollTop, behavior: "smooth" });
      }
    }
  }, [activeMatchIndex, isSearchOpen, totalSearchMatches, matchRowIndices]);

  // Determine which row and occurrence within that row is the active match
  const activeMatchRow = matchRowIndices[activeMatchIndex];
  const activeMatchOccurrenceInRow = useMemo(() => {
    if (activeMatchRow === undefined) return -1;
    let occurrence = 0;
    for (let i = 0; i < activeMatchIndex; i++) {
      if (matchRowIndices[i] === activeMatchRow) {
        occurrence++;
      }
    }
    return occurrence;
  }, [activeMatchRow, activeMatchIndex, matchRowIndices]);

  // Auto-scroll to bottom for new incoming log lines
  useEffect(() => {
    if (activeTab?.autoScroll && !isSearchOpen && logContainerRef.current) {
      logContainerRef.current.scrollTop = logContainerRef.current.scrollHeight;
    }
  }, [visibleLines, activeTab?.autoScroll, isSearchOpen]);

  // Scroll detection to toggle auto-scroll and update virtualizer scroll top
  const handleContainerScroll = useCallback((e: React.UIEvent<HTMLDivElement>) => {
    const target = e.currentTarget;
    const currentScrollTop = target.scrollTop;

    if (scrollRafRef.current !== null) {
      cancelAnimationFrame(scrollRafRef.current);
    }
    scrollRafRef.current = requestAnimationFrame(() => {
      setScrollTop(currentScrollTop);
    });

    if (!activeTab) return;
    const isAtBottom = target.scrollHeight - currentScrollTop - target.clientHeight < 40;
    if (!isAtBottom && activeTab.autoScroll) {
      updateActiveTab((t) => ({ ...t, autoScroll: false }));
    } else if (isAtBottom && !activeTab.autoScroll) {
      updateActiveTab((t) => ({ ...t, autoScroll: true }));
    }
  }, [activeTab, updateActiveTab]);

  const handleJumpToBottom = () => {
    updateActiveTab((t) => ({ ...t, autoScroll: true }));
    if (logContainerRef.current) {
      logContainerRef.current.scrollTop = logContainerRef.current.scrollHeight;
    }
  };

  const handlePopoutWindow = useCallback(async () => {
    if (!activeTab || activeTab.kind === "Exec") return;
    try {
      const activeStream = activeTab.activeStreams[0];
      const streamIdToUse = activeStream?.streamId || `tab-${activeTab.id}`;
      const podNameToUse = activeStream?.podName || activeTab.targetName;
      const namespaceToUse = activeStream?.namespace || activeTab.namespace;
      const containerToUse = activeStream?.containerName || activeTab.containerName || "";

      await AppService.OpenLogWindow(
        streamIdToUse,
        podNameToUse,
        namespaceToUse,
        containerToUse
      );
    } catch (err) {
      console.error("[LOGS] Failed to open dedicated log window:", err);
    }
  }, [activeTab]);

  const handleCopyAllLogs = async () => {
    if (!activeTab || visibleLines.length === 0) return;
    const filteredLines = visibleLines;
    const text = filteredLines.map((l) => l.raw ?? l.line).join("\n");
    const success = await copyText(text);
    if (success) {
      setCopiedLogs(true);
      const msg = `Copied ${filteredLines.length} lines to clipboard`;
      setDrawerToast(msg);
      if (onToast) {
        onToast(msg);
      }
      setTimeout(() => setCopiedLogs(false), 2000);
      setTimeout(() => setDrawerToast(null), 3000);
    }
  };

  const toggleLineExpanded = useCallback((lineId: string) => {
    setExpandedLines((prev) => {
      const next = new Set(prev);
      if (next.has(lineId)) {
        next.delete(lineId);
      } else {
        next.add(lineId);
      }
      return next;
    });
  }, []);

  const handleCopyJson = useCallback(async (lineId: string, jsonStr: string) => {
    const success = await copyText(jsonStr);
    if (success) {
      setCopiedJsonLineId(lineId);
      setDrawerToast("Copied JSON to clipboard");
      if (onToast) {
        onToast("Copied JSON to clipboard");
      }
      setTimeout(() => setCopiedJsonLineId(null), 2000);
      setTimeout(() => setDrawerToast(null), 3000);
    }
  }, [onToast]);

  const handleNextMatch = () => {
    if (totalSearchMatches === 0) return;
    setActiveMatchIndex((prev) => (prev + 1) % totalSearchMatches);
  };

  const handlePrevMatch = () => {
    if (totalSearchMatches === 0) return;
    setActiveMatchIndex((prev) => (prev - 1 + totalSearchMatches) % totalSearchMatches);
  };

  const handleCloseSearch = useCallback(() => {
    setIsSearchOpen(false);
    setSearchInput("");
    setWorkerFilteredIndices(null);
    updateActiveTab((t) => ({ ...t, searchQuery: "" }));
    setActiveMatchIndex(0);
  }, [updateActiveTab]);

  const handleSearchKeyDown = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (e.key === "Enter") {
      e.preventDefault();
      if (e.shiftKey) {
        handlePrevMatch();
      } else {
        handleNextMatch();
      }
    } else if (e.key === "Escape") {
      handleCloseSearch();
    }
  };

  // Keyboard shortcut: Ctrl+F or Cmd+F opens search
  useEffect(() => {
    const handleGlobalKeyDown = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "f") {
        if (activeTab && activeTab.kind !== "Exec") {
          e.preventDefault();
          setIsSearchOpen(true);
          setTimeout(() => {
            searchInputRef.current?.focus();
            searchInputRef.current?.select();
          }, 50);
        }
      }
    };
    window.addEventListener("keydown", handleGlobalKeyDown);
    return () => window.removeEventListener("keydown", handleGlobalKeyDown);
  }, [activeTab]);

  if (!tabs || tabs.length === 0 || !activeTab) return null;

  const currentContainers = (activeTab && podContainers[activeTab.id]) || [];
  const selectedContainer =
    (activeTab && activeContainerOverride[activeTab.id]) ||
    selectedContainerProp ||
    activeTab?.activeStreams[0]?.containerName ||
    "";

  const isAnyStreamLive = activeTab?.activeStreams.some((s) => s.status === "live");
  const hiddenPods = (activeTab && hiddenPodsByTab[activeTab.id]) || [];

  return (
    <div
      data-log-drawer="true"
      style={{ height: `${drawerHeightPx}px` }}
      className="log-container border-t border-slate-800 bg-slate-950 flex flex-col shadow-2xl relative z-30 flex-shrink-0 font-sans"
    >
      {/* Floating Visual Toast Notification Banner */}
      {drawerToast && (
        <div className="absolute top-12 right-6 z-50 px-3 py-1.5 rounded-md bg-slate-900/95 border border-cyan-500/50 text-cyan-300 text-xs shadow-xl flex items-center space-x-2 animate-in fade-in zoom-in-95 duration-150 pointer-events-none">
          <Check className="w-3.5 h-3.5 text-emerald-400 flex-shrink-0" />
          <span className="font-medium">{drawerToast}</span>
        </div>
      )}
      {/* Draggable Vertical Height Resizer Handle */}
      <div
        onMouseDown={handleHeightResizeStart}
        title="Drag up or down to resize log drawer height"
        className={`h-1.5 w-full cursor-row-resize border-t border-slate-700/80 transition-colors flex items-center justify-center relative z-40 group/resizer ${
          isDraggingHeight
            ? "bg-sky-500 border-sky-400"
            : "hover:bg-sky-500/60 hover:border-sky-400"
        }`}
      >
        <div
          className={`h-0.5 w-10 rounded-full transition-colors ${
            isDraggingHeight ? "bg-white" : "bg-zinc-600/70 group-hover/resizer:bg-white"
          }`}
        />
      </div>

      {/* 1. Header Tab Bar (Tabbed Architecture) */}
      <div className="bg-slate-900 border-b border-slate-800 flex items-center justify-between px-2 pt-1 gap-2 select-none flex-shrink-0 overflow-x-auto scrollbar-thin">
        {/* Scrollable Tabs List */}
        <div className="flex items-center space-x-1 min-w-0 overflow-x-auto py-0.5">
          {tabs.map((tab) => {
            const isActive = tab.id === activeTabId;
            const tabIsLive = tab.activeStreams.some((s) => s.status === "live");

            return (
              <div
                key={tab.id}
                onClick={() => setActiveTabId(tab.id)}
                onDoubleClick={(e) => handleStartRename(tab, e)}
                className={`group flex items-center space-x-2 px-3 py-1.5 rounded-t-md text-xs font-mono transition-all cursor-pointer border-t-2 ${
                  isActive
                    ? "bg-slate-950 text-cyan-300 border-cyan-400 shadow-sm font-semibold"
                    : "bg-slate-900/60 text-slate-400 hover:text-slate-200 hover:bg-slate-800/80 border-transparent"
                }`}
              >
                {/* Live / Paused / Error / Terminated Status Indicator */}
                {tab.status === "error" || tab.errorMessage ? (
                  <AlertTriangle className="w-3 h-3 text-rose-400 flex-shrink-0" />
                ) : tab.isTerminated ? (
                  <span className="w-2 h-2 rounded-full bg-slate-500 flex-shrink-0" title="Pod terminated" />
                ) : tab.isPrevious ? (
                  <History className="w-3 h-3 text-amber-400 flex-shrink-0" />
                ) : (tab.kind === "Exec" && tab.status === "live") || tabIsLive ? (
                  <span className="w-2 h-2 rounded-full bg-emerald-400 animate-pulse flex-shrink-0" />
                ) : (
                  <span className="w-2 h-2 rounded-full bg-slate-600 flex-shrink-0" />
                )}

                {/* Tab Icon */}
                {tab.kind === "Exec" ? (
                  <SquareTerminal className="w-3.5 h-3.5 text-emerald-400 flex-shrink-0" />
                ) : tab.kind === "Deployment" || tab.kind === "StatefulSet" || tab.kind === "DaemonSet" || tab.kind === "Job" || tab.kind === "Combined" ? (
                  <Layers className="w-3.5 h-3.5 text-cyan-400 flex-shrink-0" />
                ) : (
                  <FileText className="w-3.5 h-3.5 text-slate-400 flex-shrink-0" />
                )}

                {/* Tab Title */}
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
                    onClick={(e) => e.stopPropagation()}
                    onDoubleClick={(e) => e.stopPropagation()}
                    className="bg-slate-800 text-cyan-200 border border-cyan-500 rounded px-1.5 py-0.5 text-xs font-mono max-w-[140px] sm:max-w-[200px] outline-none"
                    autoFocus
                  />
                ) : (
                  <span
                    className="truncate max-w-[140px] sm:max-w-[200px]"
                    title={tab.title}
                    onDoubleClick={(e) => handleStartRename(tab, e)}
                  >
                    {tab.title}
                  </span>
                )}

                {/* Terminated Badge */}
                {tab.isTerminated && (
                  <span className="text-[9px] font-semibold px-1 py-0.2 rounded bg-slate-800 text-slate-400 border border-slate-700 font-sans flex-shrink-0">
                    [Terminated]
                  </span>
                )}

                {/* Stream Count Badge if multiplexed */}
                {tab.activeStreams.length > 1 && (
                  <span className="text-[10px] px-1 py-0.2 rounded bg-slate-800 text-slate-300 font-sans">
                    {tab.activeStreams.length}
                  </span>
                )}

                {/* Close Tab Button */}
                <button
                  type="button"
                  onClick={(e) => handleCloseTab(e, tab.id)}
                  onDoubleClick={(e) => e.stopPropagation()}
                  title="Close tab"
                  className="p-0.5 rounded-full text-slate-500 hover:text-rose-400 hover:bg-slate-800/80 transition-colors ml-1"
                >
                  <X className="w-3 h-3" />
                </button>
              </div>
            );
          })}
        </div>

        {/* Global Window Actions */}
        <div className="flex items-center space-x-1.5 pb-1 flex-shrink-0">
          {onTogglePin && (
            <button
              type="button"
              onClick={onTogglePin}
              title={isPinned ? "Unpin workload" : "Pin workload to sidebar"}
              className={`p-1 rounded transition-colors ${
                isPinned
                  ? "text-amber-400 bg-amber-950/60 border border-amber-800/80"
                  : "text-slate-400 hover:text-slate-200 hover:bg-slate-800"
              }`}
            >
              <Pin className={`w-3.5 h-3.5 ${isPinned ? "fill-amber-400" : ""}`} />
            </button>
          )}

          {/* Expand / Minimize Height */}
          <button
            type="button"
            onClick={handleToggleExpand}
            title={
              drawerHeightPx >= Math.round(window.innerHeight * 0.78)
                ? "Restore normal height"
                : "Expand drawer height"
            }
            className="p-1 rounded text-slate-400 hover:text-slate-200 hover:bg-slate-800 transition-colors"
          >
            {drawerHeightPx >= Math.round(window.innerHeight * 0.78) ? (
              <Minimize2 className="w-3.5 h-3.5" />
            ) : (
              <Maximize2 className="w-3.5 h-3.5" />
            )}
          </button>

          {/* Close Entire Drawer */}
          <button
            type="button"
            onClick={handleCloseAll}
            title="Close log viewer"
            className="p-1 rounded text-slate-400 hover:text-rose-400 hover:bg-slate-800 transition-colors"
          >
            <X className="w-3.5 h-3.5" />
          </button>
        </div>
      </div>

      {/* 2. Active Tab Sub-Toolbar: Multiplexing Controls & Tools */}
      <div className="px-4 py-1.5 bg-slate-900/90 border-b border-slate-800 flex items-center justify-between gap-2 select-none flex-shrink-0 flex-wrap">
        {/* Left: Stream Context & Multiplexing Chips */}
        <div className="flex items-center space-x-2 min-w-0 flex-1 py-0.5">
          {/* Status Badge */}
          {activeTab.kind === "Exec" ? (
            activeTab.status === "error" ? (
              <span className="inline-flex items-center space-x-1 text-[10px] font-semibold px-2 py-0.5 rounded-full bg-rose-950/80 text-rose-300 border border-rose-700/80 flex-shrink-0 whitespace-nowrap">
                <AlertTriangle className="w-3 h-3 text-rose-400" />
                <span>SHELL ERROR</span>
              </span>
            ) : activeTab.status === "ended" ? (
              <span className="inline-flex items-center space-x-1 text-[10px] font-semibold px-2 py-0.5 rounded-full bg-slate-800 text-slate-400 border border-slate-700 flex-shrink-0 whitespace-nowrap">
                <span>EXITED</span>
              </span>
            ) : activeTab.status === "live" ? (
              <span className="inline-flex items-center space-x-1 text-[10px] font-semibold px-2 py-0.5 rounded-full bg-emerald-950 text-emerald-400 border border-emerald-800 flex-shrink-0 whitespace-nowrap">
                <span className="w-1.5 h-1.5 rounded-full bg-emerald-400 animate-pulse" />
                <span>SHELL ACTIVE</span>
              </span>
            ) : (
              <span className="inline-flex items-center space-x-1 text-[10px] font-semibold px-2 py-0.5 rounded-full bg-cyan-950 text-cyan-300 border border-cyan-800 flex-shrink-0 whitespace-nowrap">
                <span className="w-1.5 h-1.5 rounded-full bg-cyan-400 animate-ping" />
                <span>CONNECTING</span>
              </span>
            )
          ) : activeTab.isTerminated ? (
            <span className="inline-flex items-center space-x-1 text-[10px] font-semibold px-2 py-0.5 rounded-full bg-slate-800 text-slate-400 border border-slate-700 flex-shrink-0 whitespace-nowrap">
              <span className="w-1.5 h-1.5 rounded-full bg-slate-500" />
              <span>TERMINATED</span>
            </span>
          ) : activeTab.status === "error" ? (
            <span className="inline-flex items-center space-x-1 text-[10px] font-semibold px-2 py-0.5 rounded-full bg-rose-950/80 text-rose-300 border border-rose-700/80 flex-shrink-0 whitespace-nowrap">
              <AlertTriangle className="w-3 h-3 text-rose-400" />
              <span>ERROR</span>
            </span>
          ) : activeTab.isPrevious ? (
            <span className="inline-flex items-center space-x-1 text-[10px] font-semibold px-2 py-0.5 rounded-full bg-amber-950/80 text-amber-300 border border-amber-600/80 flex-shrink-0 whitespace-nowrap">
              <History className="w-3 h-3 text-amber-400" />
              <span>PREVIOUS</span>
            </span>
          ) : isAnyStreamLive ? (
            <span className="inline-flex items-center space-x-1 text-[10px] font-semibold px-2 py-0.5 rounded-full bg-emerald-950 text-emerald-400 border border-emerald-800 flex-shrink-0 whitespace-nowrap">
              <span className="w-1.5 h-1.5 rounded-full bg-emerald-400 animate-pulse" />
              <span>LIVE ({activeTab.activeStreams.length} stream{activeTab.activeStreams.length === 1 ? "" : "s"})</span>
            </span>
          ) : (
            <span className="inline-flex items-center space-x-1 text-[10px] font-semibold px-2 py-0.5 rounded-full bg-slate-800 text-slate-400 border border-slate-700 flex-shrink-0 whitespace-nowrap">
              <span>PAUSED</span>
            </span>
          )}

          {/* Container Selector for single-pod or exec session */}
          {(activeTab.kind === "Pod" || activeTab.kind === "Exec") && currentContainers.length > 0 && (
            <div className="relative flex-shrink-0" ref={dropdownRef}>
              <button
                type="button"
                onClick={() => setContainerDropdownOpen(!containerDropdownOpen)}
                className="bg-slate-950 hover:bg-slate-800 border border-slate-700 rounded px-2 py-0.5 text-xs text-slate-200 flex items-center space-x-1.5 transition-colors font-mono"
                title="Select container"
              >
                <Box className="w-3 h-3 text-cyan-400 flex-shrink-0" />
                <span className="font-medium text-cyan-300">{selectedContainer || "Select..."}</span>
                <ChevronDown className="w-3 h-3 text-slate-400" />
              </button>

              {containerDropdownOpen && (
                <div className="absolute top-full left-0 mt-1 bg-slate-900 border border-slate-700 rounded shadow-xl z-50 py-1 min-w-[160px]">
                  <div className="px-2 py-1 text-[10px] text-slate-400 uppercase font-semibold border-b border-slate-800">
                    Containers ({currentContainers.length})
                  </div>
                  {currentContainers.map((c) => {
                    const isSelected = c.name === selectedContainer;
                    return (
                      <button
                        key={c.name}
                        type="button"
                        onClick={() => {
                          handleSelectContainer(c.name);
                          setContainerDropdownOpen(false);
                        }}
                        className={`w-full text-left px-2.5 py-1.5 text-xs flex items-center justify-between hover:bg-slate-800 font-mono ${
                          isSelected ? "bg-cyan-950 text-cyan-300 font-medium" : "text-slate-300"
                        }`}
                      >
                        <div className="flex items-center space-x-1.5 truncate">
                          <span>{c.name}</span>
                        </div>
                        {c.ready || c.state?.status === "running" ? (
                          <span className="w-1.5 h-1.5 rounded-full bg-emerald-400 flex-shrink-0" />
                        ) : (
                          <span className="w-1.5 h-1.5 rounded-full bg-amber-400 flex-shrink-0" />
                        )}
                      </button>
                    );
                  })}
                </div>
              )}
            </div>
          )}

          {/* Interactive Multiplexed Pod Stream Chips with Full Names & Overflow Popover (Log tabs only) */}
          {activeTab.kind !== "Exec" && (
            <StreamChipBar
              streams={activeTab.activeStreams}
              hiddenPods={hiddenPods}
              onTogglePodVisibility={togglePodVisibility}
              onRemoveStream={handleRemoveStream}
              canRemove={true}
              trailing={
                <div className="relative">
                  <button
                    type="button"
                    onClick={(e) => {
                      e.stopPropagation();
                      setAddStreamOpen((prev) => !prev);
                    }}
                    className="px-2 py-0.5 rounded text-[10px] font-semibold bg-cyan-950/80 hover:bg-cyan-900/90 text-cyan-300 border border-cyan-800 flex items-center space-x-1 transition-colors cursor-pointer shadow-xs whitespace-nowrap"
                    title="Add another pod stream to this tab"
                  >
                    <Plus className="w-3 h-3 text-cyan-400" />
                    <span>Stream</span>
                  </button>

                  <AddStreamPopover
                    isOpen={addStreamOpen}
                    onClose={() => setAddStreamOpen(false)}
                    allPods={allPods || []}
                    activeStreams={activeTab.activeStreams}
                    activeNamespace={activeTab.namespace}
                    onSelectPod={handleAddStream}
                  />
                </div>
              }
            />
          )}
        </div>

        {/* Right: Actions */}
        {activeTab.kind === "Exec" ? (
          <div className="flex items-center space-x-2 text-[11px] font-mono text-slate-400 flex-shrink-0">
            {onCopyFiles && (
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
                title="Upload or download files to/from this container (kubectl cp)"
                className="px-2 py-0.5 rounded bg-sky-950/70 hover:bg-sky-900/80 border border-sky-700/80 text-sky-200 font-sans text-[11px] font-medium flex items-center space-x-1.5 transition-colors cursor-pointer"
              >
                <FolderSync className="w-3.5 h-3.5 text-sky-400" />
                <span>Copy / Download Files</span>
              </button>
            )}
            <span className="inline-flex items-center space-x-1 text-slate-400">
              <SquareTerminal className="w-3.5 h-3.5 text-emerald-400" />
              <span>PTY Terminal</span>
            </span>
            <span className="text-slate-600">•</span>
            <span>xterm.js</span>
          </div>
        ) : (
          <div className="flex items-center space-x-1.5 flex-shrink-0">
          {/* Search Bar */}
          {isSearchOpen ? (
            <div className="flex items-center bg-slate-950 border border-cyan-500/70 rounded px-2 py-0.5 text-xs space-x-1 shadow-sm">
              <Search className="w-3 h-3 text-cyan-400 flex-shrink-0" />
              <HistoryInput
                ref={searchInputRef}
                historyKey="log-search"
                value={searchInput}
                onChange={(val) => {
                  setSearchInput(val);
                  setActiveMatchIndex(0);
                }}
                onKeyDown={handleSearchKeyDown}
                placeholder="Find in logs..."
                className="bg-transparent text-xs text-slate-100 placeholder-slate-500 focus:outline-none w-28 sm:w-40 font-mono"
              />
              <span className="text-[10px] font-mono text-slate-400 px-1 select-none flex-shrink-0">
                {searchInput.trim() === ""
                  ? ""
                  : totalSearchMatches === 0
                  ? "No matches"
                  : `${activeMatchIndex + 1}/${totalSearchMatches}`}
              </span>
              <button
                type="button"
                onClick={handlePrevMatch}
                disabled={totalSearchMatches === 0}
                title="Previous match (Shift + Enter)"
                className="p-0.5 text-slate-400 hover:text-slate-100 disabled:opacity-30 rounded hover:bg-slate-800"
              >
                <ChevronUp className="w-3 h-3" />
              </button>
              <button
                type="button"
                onClick={handleNextMatch}
                disabled={totalSearchMatches === 0}
                title="Next match (Enter)"
                className="p-0.5 text-slate-400 hover:text-slate-100 disabled:opacity-30 rounded hover:bg-slate-800"
              >
                <ChevronDown className="w-3 h-3" />
              </button>
              <button
                type="button"
                onClick={handleCloseSearch}
                title="Close search (Esc)"
                className="p-0.5 text-slate-400 hover:text-rose-400 rounded hover:bg-slate-800"
              >
                <X className="w-3 h-3" />
              </button>
            </div>
          ) : (
            <button
              type="button"
              onClick={() => setIsSearchOpen(true)}
              title="Search logs (Ctrl+F)"
              className="p-1 rounded bg-slate-950 border border-slate-800 text-slate-400 hover:text-slate-200 hover:bg-slate-800 transition-colors"
            >
              <Search className="w-3.5 h-3.5" />
            </button>
          )}

          {/* Filter & Highlight Rules Engine Button */}
          <button
            type="button"
            onClick={() => setFilterModalOpen(true)}
            title="Manage filter rules, capture highlights & saved presets"
            className={`p-1 rounded text-xs transition-colors border flex items-center space-x-1 cursor-pointer ${
              activeTab.filterRules.length > 0 || activeTab.highlightRules.length > 0
                ? "bg-cyan-950/80 border-cyan-700 text-cyan-300 font-medium"
                : "bg-slate-950 border-slate-800 text-slate-400 hover:text-slate-200 hover:bg-slate-800"
            }`}
          >
            <SlidersHorizontal className="w-3.5 h-3.5" />
            {(activeTab.filterRules.length > 0 || activeTab.highlightRules.length > 0) && (
              <span className="px-1 min-w-[14px] h-3.5 rounded-full bg-cyan-500 text-slate-950 text-[9px] font-bold flex items-center justify-center">
                {activeTab.filterRules.length + activeTab.highlightRules.length}
              </span>
            )}
          </button>

          {/* Saved Presets, Time Range, Jump-to-Timestamp & Export */}
          <LogToolbarExtras
            activeContext={activeContext}
            activeNamespace={activeTab.namespace}
            workloadName={activeTab.targetName}
            workloadKind={activeTab.kind}
            activePresetName={activeTab.activePresetName}
            onApplyPreset={handleApplyPreset}
            onOpenFilterModal={() => setFilterModalOpen(true)}
            timeRange={activeTab.timeRange}
            onSelectTimeRange={handleSelectTimeRange}
            disableTimeRange={Boolean(activeTab.isPrevious)}
            onJumpToTimestamp={handleJumpToTimestamp}
            visibleLineCount={visibleLines.length}
            onExportLogs={handleExportLogs}
          />

          {/* Pod/Container Prefixes Toggle */}
          <button
            type="button"
            onClick={togglePrefixes}
            title={activeTab.showPrefixes ? "Hide pod prefixes" : "Show pod/container prefixes"}
            className={`px-2 py-0.5 rounded text-xs transition-colors border flex items-center space-x-1 ${
              activeTab.showPrefixes
                ? "bg-cyan-950/80 border-cyan-700 text-cyan-300 font-medium"
                : "bg-slate-950 border-slate-800 text-slate-400 hover:text-slate-200 hover:bg-slate-800"
            }`}
          >
            <Tag className="w-3 h-3" />
            <span className="hidden sm:inline text-[10px]">Prefixes</span>
          </button>

          {/* Timestamps Toggle */}
          <button
            type="button"
            onClick={() => setShowTimestamps(!showTimestamps)}
            title={showTimestamps ? "Hide timestamps" : "Show timestamps"}
            className={`p-1 rounded text-xs transition-colors border ${
              showTimestamps
                ? "bg-cyan-950/60 border-cyan-800 text-cyan-400"
                : "bg-slate-950 border-slate-800 text-slate-400 hover:text-slate-200 hover:bg-slate-800"
            }`}
          >
            <Clock className="w-3.5 h-3.5" />
          </button>

          {/* Wrap Lines Toggle */}
          <button
            type="button"
            onClick={() => setWrapLines(!wrapLines)}
            title={wrapLines ? "Disable word wrap" : "Enable word wrap"}
            className={`p-1 rounded text-xs transition-colors border ${
              wrapLines
                ? "bg-cyan-950/60 border-cyan-800 text-cyan-400"
                : "bg-slate-950 border-slate-800 text-slate-400 hover:text-slate-200 hover:bg-slate-800"
            }`}
          >
            <WrapText className="w-3.5 h-3.5" />
          </button>

          {/* Auto-scroll Toggle */}
          <button
            type="button"
            onClick={toggleAutoScroll}
            disabled={activeTab.isPrevious || activeTab.isTerminated}
            title={
              activeTab.isTerminated
                ? "Pod no longer active"
                : activeTab.isPrevious
                ? "Auto-scroll disabled for terminated previous logs"
                : activeTab.autoScroll
                ? "Disable auto-scroll"
                : "Enable auto-scroll"
            }
            className={`px-2 py-0.5 rounded text-xs flex items-center space-x-1 transition-colors border ${
              activeTab.isPrevious || activeTab.isTerminated
                ? "bg-slate-950/60 border-slate-800/60 text-slate-600 cursor-not-allowed opacity-50"
                : activeTab.autoScroll
                ? "bg-emerald-950/60 border-emerald-800 text-emerald-400"
                : "bg-slate-950 border-slate-800 text-slate-400 hover:text-slate-200 hover:bg-slate-800"
            }`}
          >
            <ArrowDownCircle className="w-3 h-3" />
            <span className="hidden sm:inline text-[10px]">Auto-scroll</span>
          </button>

          {/* Jump to bottom */}
          {!activeTab.autoScroll && visibleLines.length > 0 && (
            <button
              type="button"
              onClick={handleJumpToBottom}
              title="Jump to latest logs and re-enable auto-scroll"
              className="px-2 py-0.5 rounded text-xs flex items-center space-x-1 bg-cyan-950 hover:bg-cyan-900 border border-cyan-700 text-cyan-300 transition-colors animate-pulse"
            >
              <ArrowDownCircle className="w-3 h-3" />
              <span className="hidden sm:inline text-[10px] font-medium">Bottom</span>
            </button>
          )}

          {/* Copy All */}
          <button
            type="button"
            onClick={handleCopyAllLogs}
            title="Copy logs to clipboard"
            className="p-1 rounded bg-slate-950 border border-slate-800 text-slate-400 hover:text-slate-200 hover:bg-slate-800 transition-colors"
          >
            {copiedLogs ? (
              <Check className="w-3.5 h-3.5 text-emerald-400" />
            ) : (
              <Copy className="w-3.5 h-3.5" />
            )}
          </button>

          {/* Clear logs for active tab */}
          <button
            type="button"
            onClick={handleClearActiveTabLogs}
            title="Clear logs for active tab"
            className="p-1 rounded bg-slate-950 border border-slate-800 text-slate-400 hover:text-rose-400 hover:bg-slate-800 transition-colors"
          >
            <Trash2 className="w-3.5 h-3.5" />
          </button>

          {/* Pop out to independent window */}
          <button
            type="button"
            onClick={handlePopoutWindow}
            title="Pop out logs into a new dedicated window"
            className="p-1 rounded bg-slate-950 border border-slate-800 text-slate-400 hover:text-cyan-300 hover:border-cyan-700 hover:bg-cyan-950/40 transition-colors cursor-pointer"
          >
            <ExternalLink className="w-3.5 h-3.5" />
          </button>
        </div>
      )}
    </div>

      {/* 3. Exec Terminal Sessions (Kept alive in DOM across tab switches) */}
      {tabs
        .filter((t) => t.kind === "Exec")
        .map((t) => (
          <div
            key={t.id}
            className={`flex-1 w-full h-full min-h-0 bg-[var(--terminal-bg)] relative ${
              t.id === activeTabId ? "flex flex-col" : "hidden"
            }`}
          >
            <ExecTerminalView
              namespace={t.namespace}
              podName={t.targetName}
              containerName={activeContainerOverride[t.id] || t.containerName}
              isActive={t.id === activeTabId}
              onStatusChange={(status, errMsg) => handleTabStatusChange(t.id, status, errMsg)}
            />
          </div>
        ))}

      {/* 3. Terminal Multiplexed Output Area (Log tabs) */}
      {activeTab.kind !== "Exec" && (
        <div
          ref={logContainerRef}
          data-log-drawer="true"
          onScroll={handleContainerScroll}
          style={{
            fontFamily: "var(--log-font-family, ui-monospace, monospace)",
            fontSize: "var(--log-font-size, 12px)",
          }}
          className="log-container flex-1 bg-[var(--terminal-bg)] text-slate-100 overflow-y-auto p-3 leading-5 select-text relative"
        >
          {visibleLines.length === 0 ? (
            <div className="h-full flex items-center justify-center text-slate-500 text-xs p-4">
              {activeTab.lines.length === 0 ? (
                activeTab.status === "error" || activeTab.errorMessage ? (
                  <div className="max-w-xl w-full p-4 rounded-lg bg-rose-950/20 border border-rose-900/50 text-left space-y-3 animate-in fade-in duration-150">
                    <div className="flex items-start space-x-2.5">
                      <AlertTriangle className="w-4 h-4 text-rose-400 mt-0.5 flex-shrink-0" />
                      <div className="space-y-1 min-w-0 flex-1">
                        <div className="text-rose-400 font-semibold text-xs tracking-wide">
                          [STREAM ERROR] Unable to open log stream for pod {activeTab.namespace}/{activeTab.targetName}:
                        </div>
                        <div
                          style={{
                            fontFamily: "var(--log-font-family, ui-monospace, monospace)",
                            fontSize: "var(--log-font-size, 12px)",
                          }}
                          className="text-slate-300 leading-relaxed break-words bg-black/40 p-2.5 rounded border border-rose-950/80 select-text"
                        >
                          {formatErrorMessage(activeTab.errorMessage)}
                        </div>
                      </div>
                    </div>

                    {(activeTab.isPrevious ||
                      /previous terminated container .* not found/i.test(activeTab.errorMessage || "")) && (
                      <div className="pt-2 border-t border-rose-900/30 flex flex-col sm:flex-row sm:items-center justify-between gap-3 text-xs">
                        <div className="text-amber-300/90 text-[11px] flex items-center space-x-1.5 font-sans">
                          <History className="w-3.5 h-3.5 text-amber-400 flex-shrink-0" />
                          <span>
                            This container has not restarted yet, so no previous execution history is available.
                          </span>
                        </div>
                        <button
                          type="button"
                          onClick={handleSwitchToLiveLogs}
                          className="px-3 py-1.5 rounded bg-cyan-600 hover:bg-cyan-500 text-white font-sans text-xs font-medium flex items-center space-x-1.5 transition-colors shadow-sm shadow-cyan-950/50 cursor-pointer flex-shrink-0"
                        >
                          <Radio className="w-3.5 h-3.5" />
                          <span>Switch to Live Logs</span>
                        </button>
                      </div>
                    )}
                  </div>
                ) : (
                  <div className="flex items-center space-x-2">
                    <span className="w-2 h-2 rounded-full bg-cyan-400 animate-ping" />
                    <span>Connecting to log stream session for {activeTab.title}...</span>
                  </div>
                )
              ) : (
                <div className="flex flex-col items-center space-y-2">
                  <SlidersHorizontal className="w-5 h-5 text-slate-600" />
                  <span>All {activeTab.lines.length} lines hidden by active filters or pod toggles.</span>
                  <button
                    type="button"
                    onClick={() => setFilterModalOpen(true)}
                    className="text-cyan-400 hover:underline text-xs cursor-pointer"
                  >
                    Adjust filter rules ({activeTab.filterRules.length} configured)
                  </button>
                </div>
              )}
            </div>
          ) : (
            (() => {
              const ROW_HEIGHT = 26;
              const OVERSCAN = 40;
              const totalCount = visibleLines.length;
              const shouldVirtualize =
                totalCount > 1000 && !wrapLines && expandedLines.size === 0;

              let startIndex = 0;
              let endIndex = totalCount;
              let topPadding = 0;
              let bottomPadding = 0;

              if (shouldVirtualize) {
                const visibleCount = Math.ceil(
                  Math.max(200, drawerHeightPx - 88) / ROW_HEIGHT
                );
                if (activeTab.autoScroll && !isSearchOpen) {
                  endIndex = totalCount;
                  startIndex = Math.max(0, totalCount - visibleCount - 2 * OVERSCAN);
                } else {
                  const rawStart = Math.max(0, Math.floor(scrollTop / ROW_HEIGHT) - OVERSCAN);
                  const maxStart = Math.max(0, totalCount - visibleCount - OVERSCAN);
                  startIndex = Math.min(rawStart, maxStart);
                  endIndex = Math.min(totalCount, startIndex + visibleCount + 2 * OVERSCAN);
                }
                topPadding = startIndex * ROW_HEIGHT;
                bottomPadding = Math.max(0, (totalCount - endIndex) * ROW_HEIGHT);
              }

              const renderedLines = visibleLines.slice(startIndex, endIndex);

              return (
                <div
                  className="space-y-0.5"
                  style={{
                    paddingTop: `${topPadding}px`,
                    paddingBottom: `${bottomPadding}px`,
                  }}
                >
                  {renderedLines.map((entry, localIdx) => {
                    const actualIndex = startIndex + localIdx;
                    const activeOccurrence =
                      actualIndex === activeMatchRow ? activeMatchOccurrenceInRow : -1;

                    return (
                      <LogLineItem
                        key={entry.id}
                        entry={entry}
                        searchQuery={isSearchOpen ? deferredQuery.trim().toLowerCase() : ""}
                        activeOccurrence={activeOccurrence}
                        compiledHighlights={compiledHighlights}
                        isJumpTarget={jumpHighlightLineId === entry.id}
                        showPrefixes={activeTab.showPrefixes}
                        showTimestamps={showTimestamps}
                        wrapLines={wrapLines}
                        isExpanded={expandedLines.has(entry.id)}
                        isJsonCopied={copiedJsonLineId === entry.id}
                        onToggleExpand={toggleLineExpanded}
                        onCopyJson={handleCopyJson}
                      />
                    );
                  })}
                  {activeTab.status === "error" && activeTab.errorMessage && (
                    <div
                      style={{
                        fontFamily: "var(--log-font-family, ui-monospace, monospace)",
                        fontSize: "var(--log-font-size, 12px)",
                      }}
                      className="mt-2 p-2 rounded bg-rose-950/40 border border-rose-800/80 text-rose-300 flex items-center space-x-2"
                    >
                      <AlertTriangle className="w-3.5 h-3.5 text-rose-400 flex-shrink-0" />
                      <span>[STREAM ERROR] {formatErrorMessage(activeTab.errorMessage)}</span>
                    </div>
                  )}
                  <div ref={bottomAnchorRef} />
                </div>
              );
            })()
          )}
        </div>
      )}

      {/* 4. Drawer Footer Status Bar */}
      <div className="px-4 py-1.5 bg-slate-900 border-t border-slate-800 text-[10px] text-slate-400 flex items-center justify-between flex-shrink-0">
        <div className="flex items-center space-x-3">
          {activeTab.kind === "Exec" ? (
            <div>
              <span className="text-slate-400 font-mono">
                Pod: <strong className="text-slate-200">{activeTab.targetName}</strong>
              </span>
              <span className="text-slate-500 mx-2">•</span>
              <span className="text-slate-400 font-mono">
                Container: <strong className="text-cyan-300">{activeContainerOverride[activeTab.id] || activeTab.containerName || "default"}</strong>
              </span>
            </div>
          ) : (
            <>
              <div>
                <span>Lines: </span>
                <span className="text-slate-200 font-mono">{visibleLines.length}</span>
                {activeTab.lines.length !== visibleLines.length && (
                  <span className="text-slate-500">
                    {" "}
                    (filtered from {activeTab.lines.length})
                  </span>
                )}
              </div>
              {isSearchOpen && searchInput.trim() !== "" && (
                <div className="text-cyan-400">
                  Matches: <span className="font-mono">{totalSearchMatches}</span>
                </div>
              )}
              {!activeTab.autoScroll && visibleLines.length > 0 && (
                <button
                  type="button"
                  onClick={handleJumpToBottom}
                  className="text-cyan-400 hover:text-cyan-300 underline font-medium cursor-pointer"
                >
                  ↓ Jump to bottom
                </button>
              )}
            </>
          )}
        </div>

        <div className="flex items-center space-x-3">
          {activeTab.kind === "Exec" ? (
            <span className="text-slate-400">
              Press <kbd className="px-1 py-0.2 rounded bg-slate-800 text-slate-300 font-mono text-[9px]">Ctrl+D</kbd> or type <code className="text-cyan-300 font-mono">exit</code> to disconnect
            </span>
          ) : (
            <>
              <span>
                Target: <span className="text-slate-300 font-mono">{activeTab.targetName}</span>
              </span>
              <span>
                Namespace: <span className="text-cyan-400 font-mono">{activeTab.namespace}</span>
              </span>
              <span className="text-slate-500">
                Tabs: <span className="text-slate-300 font-mono">{tabs.length}</span>
              </span>
            </>
          )}
        </div>
      </div>

      {/* Log Filter, Highlight & Preset Engine Modal */}
      <LogFilterModal
        isOpen={filterModalOpen}
        onClose={() => setFilterModalOpen(false)}
        rules={activeTab.filterRules}
        onAddRule={(type, pattern, isRegex = false) => {
          const newRule: FilterRule = {
            id: `rule-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
            type,
            pattern,
            isRegex,
            active: true,
          };
          updateActiveTab((t) => ({
            ...t,
            filterRules: [...t.filterRules, newRule],
            activePresetName: null,
          }));
        }}
        onUpdateRule={(id, updates) => {
          updateActiveTab((t) => ({
            ...t,
            filterRules: t.filterRules.map((r) => (r.id === id ? { ...r, ...updates } : r)),
            activePresetName: null,
          }));
        }}
        onToggleRule={(id) => {
          updateActiveTab((t) => ({
            ...t,
            filterRules: t.filterRules.map((r) => (r.id === id ? { ...r, active: !r.active } : r)),
          }));
        }}
        onDeleteRule={(id) => {
          updateActiveTab((t) => ({
            ...t,
            filterRules: t.filterRules.filter((r) => r.id !== id),
            activePresetName: null,
          }));
        }}
        onClearRules={() => {
          updateActiveTab((t) => ({ ...t, filterRules: [], activePresetName: null }));
        }}
        highlightRules={activeTab.highlightRules}
        onAddHighlightRule={(rule) => {
          const newRule: LogHighlightRule = {
            ...rule,
            id: `hl-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
          };
          updateActiveTab((t) => ({
            ...t,
            highlightRules: [...t.highlightRules, newRule],
            activePresetName: null,
          }));
        }}
        onUpdateHighlightRule={(id, updates) => {
          updateActiveTab((t) => ({
            ...t,
            highlightRules: t.highlightRules.map((r) => (r.id === id ? { ...r, ...updates } : r)),
            activePresetName: null,
          }));
        }}
        onToggleHighlightRule={(id) => {
          updateActiveTab((t) => ({
            ...t,
            highlightRules: t.highlightRules.map((r) =>
              r.id === id ? { ...r, active: !r.active } : r
            ),
          }));
        }}
        onDeleteHighlightRule={(id) => {
          updateActiveTab((t) => ({
            ...t,
            highlightRules: t.highlightRules.filter((r) => r.id !== id),
            activePresetName: null,
          }));
        }}
        onClearHighlightRules={() => {
          updateActiveTab((t) => ({ ...t, highlightRules: [], activePresetName: null }));
        }}
        onApplyPreset={handleApplyPreset}
        activeContext={activeContext}
        activeNamespace={activeTab.namespace}
        workloadName={activeTab.targetName}
        workloadKind={activeTab.kind}
      />
    </div>
  );
};
