import React, {
  useState,
  useEffect,
  useRef,
  useCallback,
  useMemo,
  useDeferredValue,
} from "react";
import {
  ArrowDownCircle,
  Search,
  ChevronDown,
  ChevronUp,
  X,
  WrapText,
  Copy,
  Check,
  Trash2,
  Box,
  Clock,
  SlidersHorizontal,
  Tag,
  Plus,
  AlertTriangle,
} from "lucide-react";
import { ipc } from "../../../wailsjs/go/models";
import { kubeApi, LogPayload } from "../../services/kubeApi";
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
import { ProcessedLogLine, createProcessedLogLine } from "../../utils/logParser";
import { logFilterWorkerClient } from "../../utils/logFilterWorkerClient";
import { LogFilterModal } from "./LogFilterModal";
import { LogToolbarExtras } from "./LogToolbarExtras";
import { AddStreamPopover } from "./AddStreamPopover";
import { StreamChipBar } from "./StreamChipBar";
import { HistoryInput } from "../Common/HistoryInput";
import {
  LogLineItem,
  STREAM_COLORS,
  getDeterministicColor,
  formatErrorMessage,
} from "./LogLineItem";
import appIcon from "../../assets/images/appicon.png";

interface DedicatedStreamTarget {
  streamId: string;
  namespace: string;
  podName: string;
  containerName: string;
  color: string;
  status: "connecting" | "live" | "ended" | "error";
  errorMessage?: string;
}

const MAX_BUFFER_LINES = 10000;
const ROW_HEIGHT = 26;
const OVERSCAN = 40;

export function DedicatedLogWindow() {
  const params = useMemo(() => new URLSearchParams(window.location.search), []);
  const podName = params.get("podName") || "unknown-pod";
  const namespace = params.get("namespace") || "default";
  const initialContainer =
    params.get("container") || params.get("containerName") || "";

  // Streams & lines state
  const [activeStreams, setActiveStreams] = useState<DedicatedStreamTarget[]>([]);
  const [lines, setLines] = useState<ProcessedLogLine[]>([]);
  const [status, setStatus] = useState<"connecting" | "live" | "ended" | "error">("connecting");
  const [errorMessage, setErrorMessage] = useState<string | null>(null);

  // Container switcher & multiplexing state
  const [containers, setContainers] = useState<ipc.ContainerDetail[]>([]);
  const [selectedContainer, setSelectedContainer] = useState<string>(initialContainer);
  const [containerDropdownOpen, setContainerDropdownOpen] = useState<boolean>(false);
  const [allPods, setAllPods] = useState<ipc.PodSummary[]>([]);
  const [addStreamOpen, setAddStreamOpen] = useState<boolean>(false);
  const [hiddenPods, setHiddenPods] = useState<string[]>([]);

  // Display & viewer toggles
  const [autoScroll, setAutoScroll] = useState<boolean>(true);
  const [wrapLines, setWrapLines] = useState<boolean>(false);
  const [showTimestamps, setShowTimestamps] = useState<boolean>(true);
  const [showPrefixes, setShowPrefixes] = useState<boolean>(false);

  // JSON pretty-print expansion & clipboard feedback
  const [expandedLines, setExpandedLines] = useState<Set<string>>(new Set());
  const [copiedJsonLineId, setCopiedJsonLineId] = useState<string | null>(null);
  const [copiedLogs, setCopiedLogs] = useState<boolean>(false);
  const [windowToast, setWindowToast] = useState<string | null>(null);

  // Filter, highlight, preset, time-range & jump state
  const [filterRules, setFilterRules] = useState<LogFilterRule[]>([]);
  const [highlightRules, setHighlightRules] = useState<LogHighlightRule[]>([]);
  const [activePresetName, setActivePresetName] = useState<string | null>(null);
  const [timeRange, setTimeRange] = useState<LogTimeRange>("default");
  const [jumpHighlightLineId, setJumpHighlightLineId] = useState<string | null>(null);
  const [filterModalOpen, setFilterModalOpen] = useState<boolean>(false);

  // Search state (deferred query + Web Worker off-thread filtering)
  const [isSearchOpen, setIsSearchOpen] = useState<boolean>(false);
  const [searchInput, setSearchInput] = useState<string>("");
  const deferredQuery = useDeferredValue(searchInput);
  const [workerFilteredIndices, setWorkerFilteredIndices] = useState<number[] | null>(null);
  const [activeMatchIndex, setActiveMatchIndex] = useState<number>(0);

  // Virtualized scroll tracking
  const [scrollTop, setScrollTop] = useState<number>(0);
  const [viewportHeight, setViewportHeight] = useState<number>(() =>
    typeof window !== "undefined" ? Math.max(200, window.innerHeight - 110) : 520
  );

  // Refs
  const logContainerRef = useRef<HTMLDivElement>(null);
  const searchInputRef = useRef<HTMLInputElement>(null);
  const dropdownRef = useRef<HTMLDivElement>(null);
  const scrollRafRef = useRef<number | null>(null);
  const toastTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const incomingQueueRef = useRef<ProcessedLogLine[]>([]);
  const activeStreamsRegistryRef = useRef<
    Map<string, { unsubscribe: () => void; stop: () => void }>
  >(new Map());
  const manualStopStreamIdsRef = useRef<Set<string>>(new Set());

  const showToast = useCallback((msg: string) => {
    setWindowToast(msg);
    if (toastTimerRef.current) {
      clearTimeout(toastTimerRef.current);
    }
    toastTimerRef.current = setTimeout(() => {
      setWindowToast(null);
      toastTimerRef.current = null;
    }, 3000);
  }, []);

  // Cleanup toast timer and scroll RAF on unmount
  useEffect(() => {
    return () => {
      if (toastTimerRef.current) clearTimeout(toastTimerRef.current);
      if (scrollRafRef.current !== null) cancelAnimationFrame(scrollRafRef.current);
    };
  }, []);

  // Track log container viewport height for accurate virtualization
  useEffect(() => {
    const el = logContainerRef.current;
    if (!el) return;

    const updateHeight = () => {
      setViewportHeight(Math.max(200, el.clientHeight));
    };
    updateHeight();

    if (typeof ResizeObserver !== "undefined") {
      const observer = new ResizeObserver(updateHeight);
      observer.observe(el);
      return () => observer.disconnect();
    }

    window.addEventListener("resize", updateHeight);
    return () => window.removeEventListener("resize", updateHeight);
  }, []);

  // Close container dropdown on outside click
  useEffect(() => {
    const handleClickOutside = (e: MouseEvent) => {
      if (dropdownRef.current && !dropdownRef.current.contains(e.target as Node)) {
        setContainerDropdownOpen(false);
      }
    };
    document.addEventListener("mousedown", handleClickOutside);
    return () => document.removeEventListener("mousedown", handleClickOutside);
  }, []);

  // Fetch pod container metadata & sibling pods for container switcher and + Stream popover
  useEffect(() => {
    if (podName && podName !== "unknown-pod") {
      kubeApi
        .getContainerDetails(namespace, podName)
        .then((details) => {
          const list = details || [];
          setContainers(list);
          setSelectedContainer((prev) => prev || list[0]?.name || "");
        })
        .catch(() => {});
    }

    kubeApi
      .getPods(namespace && namespace !== "all" ? namespace : "")
      .then((pods) => setAllPods(pods || []))
      .catch(() => {});
  }, [namespace, podName]);

  // High-throughput stream ingestion batching: flush queued logs every 60ms
  useEffect(() => {
    const interval = setInterval(() => {
      if (incomingQueueRef.current.length === 0) return;
      const drained = incomingQueueRef.current.splice(0, incomingQueueRef.current.length);

      setLines((prev) => {
        const combined = prev.concat(drained);
        return combined.length > MAX_BUFFER_LINES
          ? combined.slice(combined.length - MAX_BUFFER_LINES)
          : combined;
      });
      setStatus((prev) => (prev === "connecting" ? "live" : prev));
    }, 60);

    return () => clearInterval(interval);
  }, []);

  // Helper to convert incoming LogPayload into ProcessedLogLine
  const buildProcessedLine = useCallback(
    (
      payload: LogPayload,
      streamId: string,
      targetNamespace: string,
      targetPodName: string,
      targetContainerName: string,
      color: string
    ): ProcessedLogLine => {
      let timestamp = payload.timestamp;
      let message = payload.line.replace(/\r?\n$/, "");

      if (!timestamp) {
        const match = message.match(
          /^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2}))\s+(.*)$/
        );
        if (match) {
          timestamp = match[1];
          message = match[2];
        }
      }

      return createProcessedLogLine({
        streamId,
        namespace: targetNamespace,
        podName: payload.podName || targetPodName,
        containerName: payload.containerName || targetContainerName,
        timestamp,
        line: message,
        raw: message,
        isStderr: payload.isStderr,
        color,
      });
    },
    []
  );

  // Start an independent backend stream and register it
  const startStreamForPod = useCallback(
    async (
      targetNamespace: string,
      targetPodName: string,
      targetContainerName: string,
      color: string,
      isAborted?: () => boolean,
      range: LogTimeRange = "default"
    ): Promise<DedicatedStreamTarget | null> => {
      const rangeOpt = getTimeRangeOption(range);
      try {
        const { streamId: createdId, unsubscribe } =
          await kubeApi.startAndSubscribeLogStream(
            new ipc.LogStreamRequest({
              namespace: targetNamespace,
              podName: targetPodName,
              containerName: targetContainerName,
              follow: true,
              previous: false,
              timestamps: true,
              sinceSeconds: rangeOpt.sinceSeconds ? rangeOpt.sinceSeconds : undefined,
              allLines: Boolean(rangeOpt.allLines),
            }),
            (payload: LogPayload) => {
              if (isAborted?.()) return;
              const processed = buildProcessedLine(
                payload,
                payload.streamId,
                targetNamespace,
                targetPodName,
                targetContainerName,
                color
              );
              incomingQueueRef.current.push(processed);
            },
            (reason, sid) => {
              if (isAborted?.()) return;
              const wasManualStop = sid ? manualStopStreamIdsRef.current.has(sid) : false;
              if (sid && wasManualStop) {
                manualStopStreamIdsRef.current.delete(sid);
              }
              console.info("[LOG-WIN] Stream ended:", { streamId: sid, reason, wasManualStop });
              if (!wasManualStop && reason === "eof") {
                playLogContainerGoneBeep();
              }
              setActiveStreams((prev) => {
                const updated = prev.map((s) =>
                  s.streamId === sid ? { ...s, status: "ended" as const } : s
                );
                const anyLive = updated.some((s) => s.status === "live");
                if (!anyLive) {
                  setStatus("ended");
                }
                return updated;
              });
            },
            (err, sid) => {
              if (isAborted?.()) return;
              console.warn("[LOG-WIN] Stream error:", { streamId: sid, err });
              const errMsg =
                err?.error || err?.message || String(err) || "Stream connection lost";
              setErrorMessage(errMsg);
              setStatus("error");
              setActiveStreams((prev) =>
                prev.map((s) =>
                  s.streamId === sid
                    ? { ...s, status: "error" as const, errorMessage: errMsg }
                    : s
                )
              );
            }
          );

        if (isAborted?.()) {
          unsubscribe();
          kubeApi.stopLogStream(createdId).catch(() => {});
          return null;
        }

        const stop = () => {
          kubeApi.stopLogStream(createdId).catch(() => {});
        };

        activeStreamsRegistryRef.current.set(createdId, { unsubscribe, stop });

        return {
          streamId: createdId,
          namespace: targetNamespace,
          podName: targetPodName,
          containerName: targetContainerName,
          color,
          status: "live",
        };
      } catch (err: any) {
        if (isAborted?.()) return null;
        const errMsg =
          err?.message || String(err) || `Failed to start log stream for ${targetPodName}`;
        setStatus("error");
        setErrorMessage(errMsg);
        return null;
      }
    },
    [buildProcessedLine]
  );

  // Stop all active streams helper
  const stopAllStreams = useCallback(() => {
    activeStreamsRegistryRef.current.forEach(({ unsubscribe, stop }, sid) => {
      manualStopStreamIdsRef.current.add(sid);
      try {
        unsubscribe();
      } catch {}
      try {
        stop();
      } catch {}
    });
    activeStreamsRegistryRef.current.clear();
  }, []);

  // Listen for pod deletion/termination of any streamed container in this log window
  useEffect(() => {
    const unsub = kubeApi.subscribeToResourceChanges((event) => {
      if (event.resourceType !== "pod") return;
      const isGone =
        event.action === "delete" ||
        event.phase === "Terminated" ||
        event.phase === "Failed" ||
        event.phase === "Completed";
      if (!isGone) return;

      setActiveStreams((prev) => {
        const matches = prev.filter(
          (s) =>
            s.podName === event.name &&
            (!event.namespace || s.namespace === event.namespace) &&
            s.status !== "ended"
        );
        if (matches.length === 0) return prev;

        playLogContainerGoneBeep();
        matches.forEach((s) => {
          manualStopStreamIdsRef.current.add(s.streamId);
          const entry = activeStreamsRegistryRef.current.get(s.streamId);
          if (entry) {
            entry.unsubscribe();
            entry.stop();
            activeStreamsRegistryRef.current.delete(s.streamId);
          }
        });

        const nowIso = new Date().toISOString();
        incomingQueueRef.current.push(
          createProcessedLogLine({
            streamId: matches[0].streamId,
            namespace: event.namespace || namespace,
            podName: event.name,
            containerName: matches[0].containerName || "system",
            timestamp: nowIso,
            line: `[SYSTEM] Pod "${event.name}" terminated / deleted from cluster. Log stream disconnected at ${nowIso}.`,
            raw: `[SYSTEM] Pod "${event.name}" terminated / deleted from cluster. Log stream disconnected at ${nowIso}.`,
            isStderr: false,
            color: "#f59e0b",
            isSystemBanner: true,
          })
        );

        const next = prev.map((s) =>
          s.podName === event.name && (!event.namespace || s.namespace === event.namespace)
            ? { ...s, status: "ended" as const }
            : s
        );
        if (!next.some((s) => s.status === "live")) {
          setStatus("ended");
        }
        return next;
      });
    });
    return unsub;
  }, [namespace]);

  // Initialize initial pod stream on mount and clean up on unmount / window close
  useEffect(() => {
    let aborted = false;

    async function init() {
      if (!podName || podName === "unknown-pod") {
        setStatus("error");
        setErrorMessage("No pod specified for dedicated log window.");
        return;
      }

      setStatus("connecting");
      setErrorMessage(null);
      const stream = await startStreamForPod(
        namespace,
        podName,
        initialContainer,
        getDeterministicColor(podName),
        () => aborted
      );

      if (!aborted && stream) {
        setActiveStreams([stream]);
        setStatus("live");
      }
    }

    init();

    const handleBeforeUnload = () => {
      stopAllStreams();
    };
    window.addEventListener("beforeunload", handleBeforeUnload);

    return () => {
      aborted = true;
      window.removeEventListener("beforeunload", handleBeforeUnload);
      stopAllStreams();
    };
  }, [namespace, podName, initialContainer, startStreamForPod, stopAllStreams]);

  // Switch container for single-pod view
  const handleSelectContainer = useCallback(
    async (nextContainer: string) => {
      setSelectedContainer(nextContainer);
      setContainerDropdownOpen(false);
      stopAllStreams();
      incomingQueueRef.current = [];
      setLines([]);
      setExpandedLines(new Set());
      setActiveStreams([]);
      setStatus("connecting");
      setErrorMessage(null);

      const newStream = await startStreamForPod(
        namespace,
        podName,
        nextContainer,
        getDeterministicColor(podName)
      );
      if (newStream) {
        setActiveStreams([newStream]);
        setStatus("live");
      }
    },
    [namespace, podName, startStreamForPod, stopAllStreams]
  );

  // Add another pod stream (multiplexing)
  const handleAddStream = useCallback(
    async (targetPod: ipc.PodSummary) => {
      setAddStreamOpen(false);
      const usedColors = new Set(activeStreams.map((s) => s.color));
      const chosenColor =
        STREAM_COLORS.find((c) => !usedColors.has(c)) ||
        getDeterministicColor(targetPod.name);
      const defaultContainer = targetPod.containers?.[0] || targetPod.name;

      const streamTarget = await startStreamForPod(
        targetPod.namespace,
        targetPod.name,
        defaultContainer,
        chosenColor
      );

      if (streamTarget) {
        setActiveStreams((prev) => [...prev, streamTarget]);
        setShowPrefixes(true);
        setStatus("live");
      }
    },
    [activeStreams, startStreamForPod]
  );

  // Remove a stream from multiplexed view
  const handleRemoveStream = useCallback((streamIdToRemove: string) => {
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

    setActiveStreams((prev) => {
      const remaining = prev.filter((s) => s.streamId !== streamIdToRemove);
      if (remaining.length === 0) {
        setStatus("ended");
      }
      return remaining;
    });
  }, []);

  // Toggle visibility of a pod in multiplexed timeline
  const togglePodVisibility = useCallback((targetPodName: string) => {
    setHiddenPods((prev) =>
      prev.includes(targetPodName)
        ? prev.filter((p) => p !== targetPodName)
        : [...prev, targetPodName]
    );
  }, []);

  // Web Worker off-thread filtering for buffers >= 2,000 lines
  useEffect(() => {
    const q = deferredQuery.trim().toLowerCase();
    if (!q || !isSearchOpen) {
      setWorkerFilteredIndices(null);
      return;
    }

    if (lines.length >= 2000) {
      let subscribed = true;
      const lowerLines = lines.map((l) => l.lower);
      logFilterWorkerClient.filter(q, lowerLines).then((indices) => {
        if (subscribed) {
          setWorkerFilteredIndices(indices);
        }
      });
      return () => {
        subscribed = false;
      };
    } else {
      setWorkerFilteredIndices(null);
    }
  }, [deferredQuery, isSearchOpen, lines]);

  // Filtered indices for search query
  const filteredIndices = useMemo<number[] | null>(() => {
    if (!isSearchOpen) return null;
    const q = deferredQuery.trim().toLowerCase();
    if (!q) return null;

    if (lines.length >= 2000) {
      return workerFilteredIndices;
    }

    const matches: number[] = [];
    for (let i = 0; i < lines.length; i++) {
      if (lines[i].lower.includes(q)) {
        matches.push(i);
      }
    }
    return matches;
  }, [lines, isSearchOpen, deferredQuery, workerFilteredIndices]);

  // Visible lines after search, hidden pods, and compiled include/exclude filter rules
  const visibleLines = useMemo<ProcessedLogLine[]>(() => {
    const compiledFilters = extractFilterPatterns(filterRules);
    const hasHidden = hiddenPods.length > 0;
    const result: ProcessedLogLine[] = [];

    if (filteredIndices !== null) {
      for (let k = 0; k < filteredIndices.length; k++) {
        const line = lines[filteredIndices[k]];
        if (!line) continue;
        if (hasHidden && hiddenPods.includes(line.podName)) continue;
        if (compiledFilters.hasAny && !matchesCompiledFilters(line.raw ?? line.line, line.lower, compiledFilters)) {
          continue;
        }
        result.push(line);
      }
    } else {
      for (let i = 0; i < lines.length; i++) {
        const line = lines[i];
        if (hasHidden && hiddenPods.includes(line.podName)) continue;
        if (compiledFilters.hasAny && !matchesCompiledFilters(line.raw ?? line.line, line.lower, compiledFilters)) {
          continue;
        }
        result.push(line);
      }
    }

    return result;
  }, [lines, hiddenPods, filterRules, filteredIndices]);

  const compiledHighlights = useMemo(
    () => compileHighlightRules(highlightRules),
    [highlightRules]
  );

  // Switch quick time-range (restarts active streams cleanly)
  const handleSelectTimeRange = useCallback(
    async (nextRange: LogTimeRange) => {
      setTimeRange(nextRange);
      const targets =
        activeStreams.length > 0
          ? [...activeStreams]
          : [
              {
                streamId: "",
                namespace,
                podName,
                containerName: selectedContainer,
                color: getDeterministicColor(podName),
                status: "connecting" as const,
              },
            ];
      stopAllStreams();
      incomingQueueRef.current = [];
      setLines([]);
      setExpandedLines(new Set());
      setActiveStreams([]);
      setStatus("connecting");
      setErrorMessage(null);
      setAutoScroll(true);

      const restarted = await Promise.all(
        targets.map((s) =>
          startStreamForPod(
            s.namespace,
            s.podName,
            s.containerName,
            s.color,
            undefined,
            nextRange
          )
        )
      );
      const valid = restarted.filter((s): s is DedicatedStreamTarget => s !== null);
      if (valid.length > 0) {
        setActiveStreams(valid);
        setStatus("live");
      }
      showToast(`Time range set to ${getTimeRangeOption(nextRange).label}`);
    },
    [activeStreams, namespace, podName, selectedContainer, stopAllStreams, startStreamForPod, showToast]
  );

  const handleJumpToTimestamp = useCallback(
    (rawInput: string) => {
      if (visibleLines.length === 0) {
        showToast("No log lines available to jump to");
        return;
      }
      const targetMs = parseJumpTimestamp(rawInput, visibleLines);
      if (targetMs === null) {
        showToast(`Could not parse timestamp "${rawInput}" (try 14:32:05 or -5m)`);
        return;
      }
      const rowIdx = findNearestLogRowByTimestamp(visibleLines, targetMs);
      if (rowIdx < 0) {
        showToast("No timestamped log lines found");
        return;
      }
      const matchedLine = visibleLines[rowIdx];
      setAutoScroll(false);
      setJumpHighlightLineId(matchedLine.id);
      setTimeout(() => {
        setJumpHighlightLineId((cur) => (cur === matchedLine.id ? null : cur));
      }, 2800);

      if (logContainerRef.current) {
        const targetScrollTop = Math.max(
          0,
          rowIdx * ROW_HEIGHT - logContainerRef.current.clientHeight / 2
        );
        logContainerRef.current.scrollTo({ top: targetScrollTop, behavior: "smooth" });
      }
      showToast(
        `Jumped to line ${rowIdx + 1}${matchedLine.timestamp ? ` (${matchedLine.timestamp})` : ""}`
      );
    },
    [visibleLines, showToast]
  );

  const handleExportLogs = useCallback(
    async (format: LogExportFormat) => {
      if (visibleLines.length === 0) return;
      try {
        const content = formatLogsForExport(visibleLines, format, {
          showPrefixes: showPrefixes || activeStreams.length > 1,
          showTimestamps,
        });
        const defaultName = buildExportFilename(podName, format);
        const savedPath = await kubeApi.exportLogsToFile(defaultName, format, content);
        if (savedPath) {
          const shortName = savedPath.split(/[\\/]/).pop() || savedPath;
          showToast(`Exported ${visibleLines.length} lines to ${shortName}`);
        }
      } catch (err: any) {
        showToast(`Export failed: ${err?.message || err}`);
      }
    },
    [visibleLines, showPrefixes, activeStreams.length, showTimestamps, podName, showToast]
  );

  const handleApplyPreset = useCallback(
    (preset: LogFilterPreset) => {
      setFilterRules(preset.filterRules.map((r) => ({ ...r })));
      setHighlightRules(preset.highlightRules.map((h) => ({ ...h })));
      setActivePresetName(preset.name);
      showToast(`Applied preset "${preset.name}"`);
    },
    [showToast]
  );

  // Count search matches in visible lines and map each match to its row
  const { totalSearchMatches, matchRowIndices } = useMemo(() => {
    if (!isSearchOpen) return { totalSearchMatches: 0, matchRowIndices: [] };
    const q = deferredQuery.trim().toLowerCase();
    if (!q) return { totalSearchMatches: 0, matchRowIndices: [] };

    let count = 0;
    const rowIndices: number[] = [];
    for (let r = 0; r < visibleLines.length; r++) {
      const lineLower = visibleLines[r].lower;
      let pos = 0;
      while ((pos = lineLower.indexOf(q, pos)) !== -1) {
        rowIndices.push(r);
        count++;
        pos += q.length;
      }
    }
    return { totalSearchMatches: count, matchRowIndices: rowIndices };
  }, [isSearchOpen, deferredQuery, visibleLines]);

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

  // Scroll to active search match
  useEffect(() => {
    if (isSearchOpen && totalSearchMatches > 0 && matchRowIndices.length > 0) {
      const targetRow = matchRowIndices[activeMatchIndex];
      if (targetRow !== undefined && logContainerRef.current) {
        const targetScrollTop = Math.max(
          0,
          targetRow * ROW_HEIGHT - logContainerRef.current.clientHeight / 2
        );
        logContainerRef.current.scrollTo({ top: targetScrollTop, behavior: "smooth" });
      }
    }
  }, [activeMatchIndex, isSearchOpen, totalSearchMatches, matchRowIndices]);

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

  // Auto-scroll to bottom on new incoming lines
  useEffect(() => {
    if (autoScroll && !isSearchOpen && logContainerRef.current) {
      logContainerRef.current.scrollTop = logContainerRef.current.scrollHeight;
    }
  }, [visibleLines, autoScroll, isSearchOpen]);

  const handleContainerScroll = useCallback(
    (e: React.UIEvent<HTMLDivElement>) => {
      const target = e.currentTarget;
      const currentScrollTop = target.scrollTop;

      if (scrollRafRef.current !== null) {
        cancelAnimationFrame(scrollRafRef.current);
      }
      scrollRafRef.current = requestAnimationFrame(() => {
        setScrollTop(currentScrollTop);
      });

      const isAtBottom = target.scrollHeight - currentScrollTop - target.clientHeight < 40;
      if (!isAtBottom && autoScroll) {
        setAutoScroll(false);
      } else if (isAtBottom && !autoScroll) {
        setAutoScroll(true);
      }
    },
    [autoScroll]
  );

  const handleJumpToBottom = useCallback(() => {
    setAutoScroll(true);
    if (logContainerRef.current) {
      logContainerRef.current.scrollTop = logContainerRef.current.scrollHeight;
    }
  }, []);

  // JSON expand / copy handlers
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

  const handleCopyJson = useCallback(
    async (lineId: string, jsonStr: string) => {
      const success = await copyText(jsonStr);
      if (success) {
        setCopiedJsonLineId(lineId);
        showToast("Copied JSON to clipboard");
        setTimeout(() => setCopiedJsonLineId(null), 2000);
      }
    },
    [showToast]
  );

  const handleCopyAllLogs = useCallback(async () => {
    if (visibleLines.length === 0) return;
    const text = visibleLines.map((l) => l.raw ?? l.line).join("\n");
    const success = await copyText(text);
    if (success) {
      setCopiedLogs(true);
      showToast(`Copied ${visibleLines.length} lines to clipboard`);
      setTimeout(() => setCopiedLogs(false), 2000);
    }
  }, [visibleLines, showToast]);

  const handleClearLogs = useCallback(() => {
    incomingQueueRef.current = [];
    setLines([]);
    setExpandedLines(new Set());
  }, []);

  // Search navigation handlers
  const handleNextMatch = useCallback(() => {
    if (totalSearchMatches === 0) return;
    setActiveMatchIndex((prev) => (prev + 1) % totalSearchMatches);
  }, [totalSearchMatches]);

  const handlePrevMatch = useCallback(() => {
    if (totalSearchMatches === 0) return;
    setActiveMatchIndex((prev) => (prev - 1 + totalSearchMatches) % totalSearchMatches);
  }, [totalSearchMatches]);

  const handleCloseSearch = useCallback(() => {
    setIsSearchOpen(false);
    setSearchInput("");
    setWorkerFilteredIndices(null);
    setActiveMatchIndex(0);
  }, []);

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

  // Global Ctrl+F / Cmd+F
  useEffect(() => {
    const handleKeyDown = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "f") {
        e.preventDefault();
        setIsSearchOpen(true);
        setTimeout(() => {
          searchInputRef.current?.focus();
          searchInputRef.current?.select();
        }, 50);
      }
    };
    window.addEventListener("keydown", handleKeyDown);
    return () => window.removeEventListener("keydown", handleKeyDown);
  }, []);

  const isAnyStreamLive = activeStreams.some((s) => s.status === "live");
  const isSinglePod = activeStreams.length <= 1;
  const activeSearchQuery = isSearchOpen ? deferredQuery.trim().toLowerCase() : "";

  return (
    <div className="h-screen w-screen flex flex-col bg-slate-950 text-slate-100 font-sans select-none overflow-hidden relative">
      {/* Floating Visual Toast Notification */}
      {windowToast && (
        <div className="absolute top-12 right-6 z-50 px-3 py-1.5 rounded-md bg-slate-900/95 border border-cyan-500/50 text-cyan-300 text-xs shadow-xl flex items-center space-x-2 animate-in fade-in zoom-in-95 duration-150 pointer-events-none">
          <Check className="w-3.5 h-3.5 text-emerald-400 flex-shrink-0" />
          <span className="font-medium">{windowToast}</span>
        </div>
      )}

      {/* Header Toolbar */}
      <header className="px-3 py-1.5 bg-slate-900/95 border-b border-slate-800 flex items-center justify-between gap-2 flex-shrink-0 flex-wrap">
        {/* Left: Brand, Status, Container Selector, Stream Chips & + Stream */}
        <div className="flex items-center space-x-2 min-w-0 flex-1 py-0.5">
          <img src={appIcon} alt="Kermitt" className="w-4 h-4 flex-shrink-0" />

          {/* Status Badge */}
          {status === "error" ? (
            <span className="inline-flex items-center space-x-1 text-[10px] font-semibold px-2 py-0.5 rounded-full bg-rose-950/80 text-rose-300 border border-rose-700/80 flex-shrink-0 whitespace-nowrap">
              <AlertTriangle className="w-3 h-3 text-rose-400" />
              <span>ERROR</span>
            </span>
          ) : isAnyStreamLive ? (
            <span className="inline-flex items-center space-x-1 text-[10px] font-semibold px-2 py-0.5 rounded-full bg-emerald-950 text-emerald-400 border border-emerald-800 flex-shrink-0 whitespace-nowrap">
              <span className="w-1.5 h-1.5 rounded-full bg-emerald-400 animate-pulse" />
              <span>
                LIVE ({activeStreams.length} stream{activeStreams.length === 1 ? "" : "s"})
              </span>
            </span>
          ) : status === "connecting" ? (
            <span className="inline-flex items-center space-x-1 text-[10px] font-semibold px-2 py-0.5 rounded-full bg-cyan-950 text-cyan-300 border border-cyan-800 flex-shrink-0 whitespace-nowrap">
              <span className="w-1.5 h-1.5 rounded-full bg-cyan-400 animate-ping" />
              <span>CONNECTING</span>
            </span>
          ) : (
            <span className="inline-flex items-center space-x-1 text-[10px] font-semibold px-2 py-0.5 rounded-full bg-slate-800 text-slate-400 border border-slate-700 flex-shrink-0 whitespace-nowrap">
              <span>ENDED</span>
            </span>
          )}

          {/* Container Selector for Single-Pod View */}
          {isSinglePod && containers.length > 0 ? (
            <div className="relative flex-shrink-0" ref={dropdownRef}>
              <button
                type="button"
                onClick={() => setContainerDropdownOpen((prev) => !prev)}
                className="bg-slate-950 hover:bg-slate-800 border border-slate-700 rounded px-2 py-0.5 text-xs text-slate-200 flex items-center space-x-1.5 transition-colors font-mono cursor-pointer"
                title="Select container"
              >
                <Box className="w-3 h-3 text-cyan-400 flex-shrink-0" />
                <span className="font-medium text-cyan-300">
                  {selectedContainer || "Select..."}
                </span>
                <ChevronDown className="w-3 h-3 text-slate-400" />
              </button>

              {containerDropdownOpen && (
                <div className="absolute top-full left-0 mt-1 bg-slate-900 border border-slate-700 rounded shadow-xl z-50 py-1 min-w-[160px]">
                  <div className="px-2 py-1 text-[10px] text-slate-400 uppercase font-semibold border-b border-slate-800">
                    Containers ({containers.length})
                  </div>
                  {containers.map((c) => {
                    const isSelected = c.name === selectedContainer;
                    return (
                      <button
                        key={c.name}
                        type="button"
                        onClick={() => handleSelectContainer(c.name)}
                        className={`w-full text-left px-2.5 py-1.5 text-xs flex items-center justify-between hover:bg-slate-800 font-mono cursor-pointer ${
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
          ) : selectedContainer ? (
            <span className="text-[10px] px-1.5 py-0.5 rounded bg-cyan-950/80 text-cyan-300 border border-cyan-800/80 font-mono flex items-center space-x-1 flex-shrink-0 whitespace-nowrap">
              <Box className="w-2.5 h-2.5" />
              <span>{selectedContainer}</span>
            </span>
          ) : null}

          {/* Interactive Multiplexed Pod Stream Chips with Full Names & Overflow Popover */}
          {activeStreams.length > 0 ? (
            <StreamChipBar
              streams={activeStreams}
              hiddenPods={hiddenPods}
              onTogglePodVisibility={togglePodVisibility}
              onRemoveStream={handleRemoveStream}
              canRemove={activeStreams.length > 1}
              trailing={
                <div className="relative">
                  <button
                    type="button"
                    onClick={(e) => {
                      e.stopPropagation();
                      setAddStreamOpen((prev) => !prev);
                    }}
                    className="px-2 py-0.5 rounded text-[10px] font-semibold bg-cyan-950/80 hover:bg-cyan-900/90 text-cyan-300 border border-cyan-800 flex items-center space-x-1 transition-colors cursor-pointer shadow-xs whitespace-nowrap"
                    title="Add another pod stream to this window"
                  >
                    <Plus className="w-3 h-3 text-cyan-400" />
                    <span>Stream</span>
                  </button>

                  <AddStreamPopover
                    isOpen={addStreamOpen}
                    onClose={() => setAddStreamOpen(false)}
                    allPods={allPods}
                    activeStreams={activeStreams}
                    activeNamespace={namespace}
                    onSelectPod={handleAddStream}
                  />
                </div>
              }
            />
          ) : (
            <>
              <span className="font-semibold text-xs text-white truncate font-mono">{podName}</span>
              <div className="relative flex-shrink-0">
                <button
                  type="button"
                  onClick={(e) => {
                    e.stopPropagation();
                    setAddStreamOpen((prev) => !prev);
                  }}
                  className="px-2 py-0.5 rounded text-[10px] font-semibold bg-cyan-950/80 hover:bg-cyan-900/90 text-cyan-300 border border-cyan-800 flex items-center space-x-1 transition-colors cursor-pointer shadow-xs whitespace-nowrap"
                  title="Add another pod stream to this window"
                >
                  <Plus className="w-3 h-3 text-cyan-400" />
                  <span>Stream</span>
                </button>

                <AddStreamPopover
                  isOpen={addStreamOpen}
                  onClose={() => setAddStreamOpen(false)}
                  allPods={allPods}
                  activeStreams={activeStreams}
                  activeNamespace={namespace}
                  onSelectPod={handleAddStream}
                />
              </div>
            </>
          )}
        </div>

        {/* Right: Search, Filters, Display & Utility Controls */}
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
              className="p-1 rounded bg-slate-950 border border-slate-800 text-slate-400 hover:text-slate-200 hover:bg-slate-800 transition-colors cursor-pointer"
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
              filterRules.length > 0 || highlightRules.length > 0
                ? "bg-cyan-950/80 border-cyan-700 text-cyan-300 font-medium"
                : "bg-slate-950 border-slate-800 text-slate-400 hover:text-slate-200 hover:bg-slate-800"
            }`}
          >
            <SlidersHorizontal className="w-3.5 h-3.5" />
            {(filterRules.length > 0 || highlightRules.length > 0) && (
              <span className="px-1 min-w-[14px] h-3.5 rounded-full bg-cyan-500 text-slate-950 text-[9px] font-bold flex items-center justify-center">
                {filterRules.length + highlightRules.length}
              </span>
            )}
          </button>

          {/* Saved Presets, Time Range, Jump-to-Timestamp & Export */}
          <LogToolbarExtras
            activeNamespace={namespace}
            workloadName={podName}
            workloadKind="Pod"
            activePresetName={activePresetName}
            onApplyPreset={handleApplyPreset}
            onOpenFilterModal={() => setFilterModalOpen(true)}
            timeRange={timeRange}
            onSelectTimeRange={handleSelectTimeRange}
            onJumpToTimestamp={handleJumpToTimestamp}
            visibleLineCount={visibleLines.length}
            onExportLogs={handleExportLogs}
          />

          {/* Pod/Container Prefixes Toggle */}
          <button
            type="button"
            onClick={() => setShowPrefixes((prev) => !prev)}
            title={showPrefixes ? "Hide pod prefixes" : "Show pod/container prefixes"}
            className={`px-2 py-0.5 rounded text-xs transition-colors border flex items-center space-x-1 cursor-pointer ${
              showPrefixes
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
            onClick={() => setShowTimestamps((prev) => !prev)}
            title={showTimestamps ? "Hide timestamps" : "Show timestamps"}
            className={`p-1 rounded text-xs transition-colors border cursor-pointer ${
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
            onClick={() => setWrapLines((prev) => !prev)}
            title={wrapLines ? "Disable word wrap" : "Enable word wrap"}
            className={`p-1 rounded text-xs transition-colors border cursor-pointer ${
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
            onClick={() => setAutoScroll((prev) => !prev)}
            title={autoScroll ? "Disable auto-scroll" : "Enable auto-scroll"}
            className={`px-2 py-0.5 rounded text-xs flex items-center space-x-1 transition-colors border cursor-pointer ${
              autoScroll
                ? "bg-emerald-950/60 border-emerald-800 text-emerald-400"
                : "bg-slate-950 border-slate-800 text-slate-400 hover:text-slate-200 hover:bg-slate-800"
            }`}
          >
            <ArrowDownCircle className="w-3 h-3" />
            <span className="hidden sm:inline text-[10px]">Auto-scroll</span>
          </button>

          {/* Jump to bottom */}
          {!autoScroll && visibleLines.length > 0 && (
            <button
              type="button"
              onClick={handleJumpToBottom}
              title="Jump to latest logs and re-enable auto-scroll"
              className="px-2 py-0.5 rounded text-xs flex items-center space-x-1 bg-cyan-950 hover:bg-cyan-900 border border-cyan-700 text-cyan-300 transition-colors animate-pulse cursor-pointer"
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
            className="p-1 rounded bg-slate-950 border border-slate-800 text-slate-400 hover:text-slate-200 hover:bg-slate-800 transition-colors cursor-pointer"
          >
            {copiedLogs ? (
              <Check className="w-3.5 h-3.5 text-emerald-400" />
            ) : (
              <Copy className="w-3.5 h-3.5" />
            )}
          </button>

          {/* Clear Logs */}
          <button
            type="button"
            onClick={handleClearLogs}
            title="Clear logs"
            className="p-1 rounded bg-slate-950 border border-slate-800 text-slate-400 hover:text-rose-400 hover:bg-slate-800 transition-colors cursor-pointer"
          >
            <Trash2 className="w-3.5 h-3.5" />
          </button>
        </div>
      </header>

      {/* Main Virtualized Terminal Output Area */}
      <main
        ref={logContainerRef}
        onScroll={handleContainerScroll}
        style={{
          fontFamily: "var(--log-font-family, ui-monospace, monospace)",
          fontSize: "var(--log-font-size, 12px)",
        }}
        className="log-container flex-1 bg-[var(--terminal-bg)] text-slate-100 overflow-y-auto p-3 leading-5 select-text relative"
      >
        {visibleLines.length === 0 ? (
          <div className="h-full flex items-center justify-center text-slate-500 text-xs p-4 select-none">
            {lines.length === 0 ? (
              status === "error" || errorMessage ? (
                <div className="max-w-xl w-full p-4 rounded-lg bg-rose-950/20 border border-rose-900/50 text-left space-y-2 animate-in fade-in duration-150">
                  <div className="flex items-start space-x-2.5">
                    <AlertTriangle className="w-4 h-4 text-rose-400 mt-0.5 flex-shrink-0" />
                    <div className="space-y-1 min-w-0 flex-1">
                      <div className="text-rose-400 font-semibold text-xs tracking-wide">
                        [STREAM ERROR] Unable to open log stream for pod {namespace}/{podName}:
                      </div>
                      <div
                        style={{
                          fontFamily: "var(--log-font-family, ui-monospace, monospace)",
                          fontSize: "var(--log-font-size, 12px)",
                        }}
                        className="text-slate-300 leading-relaxed break-words bg-black/40 p-2.5 rounded border border-rose-950/80 select-text"
                      >
                        {formatErrorMessage(errorMessage || undefined)}
                      </div>
                    </div>
                  </div>
                </div>
              ) : (
                <div className="flex items-center space-x-2">
                  <span className="w-2 h-2 rounded-full bg-cyan-400 animate-ping" />
                  <span>
                    {status === "connecting"
                      ? `Connecting to log stream session for ${podName}...`
                      : "Waiting for incoming log entries..."}
                  </span>
                </div>
              )
            ) : (
              <div className="flex flex-col items-center space-y-2">
                <SlidersHorizontal className="w-5 h-5 text-slate-600" />
                <span>All {lines.length} lines hidden by active filters or pod toggles.</span>
                <button
                  type="button"
                  onClick={() => setFilterModalOpen(true)}
                  className="text-cyan-400 hover:underline text-xs cursor-pointer"
                >
                  Adjust filter rules ({filterRules.length} configured)
                </button>
              </div>
            )}
          </div>
        ) : (
          (() => {
            const totalCount = visibleLines.length;
            const shouldVirtualize =
              totalCount > 1000 && !wrapLines && expandedLines.size === 0;

            let startIndex = 0;
            let endIndex = totalCount;
            let topPadding = 0;
            let bottomPadding = 0;

            if (shouldVirtualize) {
              const visibleCount = Math.ceil(Math.max(200, viewportHeight) / ROW_HEIGHT);
              if (autoScroll && !isSearchOpen) {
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
                      searchQuery={activeSearchQuery}
                      activeOccurrence={activeOccurrence}
                      compiledHighlights={compiledHighlights}
                      isJumpTarget={jumpHighlightLineId === entry.id}
                      showPrefixes={showPrefixes}
                      showTimestamps={showTimestamps}
                      wrapLines={wrapLines}
                      isExpanded={expandedLines.has(entry.id)}
                      isJsonCopied={copiedJsonLineId === entry.id}
                      onToggleExpand={toggleLineExpanded}
                      onCopyJson={handleCopyJson}
                    />
                  );
                })}
                {status === "error" && errorMessage && (
                  <div
                    style={{
                      fontFamily: "var(--log-font-family, ui-monospace, monospace)",
                      fontSize: "var(--log-font-size, 12px)",
                    }}
                    className="mt-2 p-2 rounded bg-rose-950/40 border border-rose-800/80 text-rose-300 flex items-center space-x-2"
                  >
                    <AlertTriangle className="w-3.5 h-3.5 text-rose-400 flex-shrink-0" />
                    <span>[STREAM ERROR] {formatErrorMessage(errorMessage)}</span>
                  </div>
                )}
              </div>
            );
          })()
        )}
      </main>

      {/* Footer Status Bar */}
      <footer className="px-4 py-1.5 bg-slate-900 border-t border-slate-800 text-[10px] text-slate-400 flex items-center justify-between flex-shrink-0">
        <div className="flex items-center space-x-3">
          <div>
            <span>Lines: </span>
            <span className="text-slate-200 font-mono">{visibleLines.length}</span>
            {lines.length !== visibleLines.length && (
              <span className="text-slate-500"> (filtered from {lines.length})</span>
            )}
          </div>
          {isSearchOpen && searchInput.trim() !== "" && (
            <div className="text-cyan-400">
              Matches: <span className="font-mono">{totalSearchMatches}</span>
            </div>
          )}
          {!autoScroll && visibleLines.length > 0 && (
            <button
              type="button"
              onClick={handleJumpToBottom}
              className="text-cyan-400 hover:text-cyan-300 underline font-medium cursor-pointer"
            >
              ↓ Jump to bottom
            </button>
          )}
        </div>

        <div className="flex items-center space-x-3">
          <span>
            Target: <span className="text-slate-300 font-mono">{podName}</span>
          </span>
          <span>
            Namespace: <span className="text-cyan-400 font-mono">{namespace}</span>
          </span>
          <span className="text-slate-500">
            Streams: <span className="text-slate-300 font-mono">{activeStreams.length}</span>
          </span>
        </div>
      </footer>

      {/* Log Filter, Highlight & Preset Engine Modal */}
      <LogFilterModal
        isOpen={filterModalOpen}
        onClose={() => setFilterModalOpen(false)}
        rules={filterRules}
        onAddRule={(type, pattern, isRegex = false) => {
          const newRule: LogFilterRule = {
            id: `rule-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
            type,
            pattern,
            isRegex,
            active: true,
          };
          setFilterRules((prev) => [...prev, newRule]);
          setActivePresetName(null);
        }}
        onUpdateRule={(id, updates) => {
          setFilterRules((prev) =>
            prev.map((r) => (r.id === id ? { ...r, ...updates } : r))
          );
          setActivePresetName(null);
        }}
        onToggleRule={(id) => {
          setFilterRules((prev) =>
            prev.map((r) => (r.id === id ? { ...r, active: !r.active } : r))
          );
        }}
        onDeleteRule={(id) => {
          setFilterRules((prev) => prev.filter((r) => r.id !== id));
          setActivePresetName(null);
        }}
        onClearRules={() => {
          setFilterRules([]);
          setActivePresetName(null);
        }}
        highlightRules={highlightRules}
        onAddHighlightRule={(rule) => {
          const newRule: LogHighlightRule = {
            ...rule,
            id: `hl-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
          };
          setHighlightRules((prev) => [...prev, newRule]);
          setActivePresetName(null);
        }}
        onUpdateHighlightRule={(id, updates) => {
          setHighlightRules((prev) =>
            prev.map((r) => (r.id === id ? { ...r, ...updates } : r))
          );
          setActivePresetName(null);
        }}
        onToggleHighlightRule={(id) => {
          setHighlightRules((prev) =>
            prev.map((r) => (r.id === id ? { ...r, active: !r.active } : r))
          );
        }}
        onDeleteHighlightRule={(id) => {
          setHighlightRules((prev) => prev.filter((r) => r.id !== id));
          setActivePresetName(null);
        }}
        onClearHighlightRules={() => {
          setHighlightRules([]);
          setActivePresetName(null);
        }}
        onApplyPreset={handleApplyPreset}
        activeNamespace={namespace}
        workloadName={podName}
        workloadKind="Pod"
      />
    </div>
  );
}
