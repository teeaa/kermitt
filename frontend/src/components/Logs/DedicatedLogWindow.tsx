import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { AlertTriangle, Box, History } from "lucide-react";
import { ipc } from "../../../wailsjs/go/models";
import { kubeApi } from "../../services/kubeApi";
import { LogRules, logRuleHandlers, presetRules } from "../../hooks/useLogFilters";
import { LogTimeRange, getTimeRangeOption } from "../../utils/logExportAndTime";
import { playLogContainerGoneBeep } from "../../utils/sound";
import { ProcessedLogLine } from "../../utils/logParser";
import { AddStreamButton, ContainerSelect, LogCounts, LogSearch, LogToast } from "./LogControls";
import { LogFilterModal } from "./LogFilterModal";
import { STREAM_COLORS, getDeterministicColor } from "./LogLineItem";
import { LogOutput } from "./LogOutput";
import { LogToolbarExtras } from "./LogToolbarExtras";
import { LogSource, isPodGone, podGoneLine, startLogStream } from "./logStreams";
import { StreamChipBar } from "./StreamChipBar";
import { useLogView } from "./useLogView";
import appIcon from "../../assets/images/appicon.png";

interface WindowStream extends LogSource {
  streamId: string;
  status: "live" | "ended" | "error";
}

const MAX_BUFFER_LINES = 10000;

/** What App.OpenLogWindow put in the address: the title, the streams, and which logs to show */
function readWindowParams() {
  const params = new URLSearchParams(window.location.search);
  let sources: LogSource[] = [];
  try {
    const streams: Omit<LogSource, "color">[] = JSON.parse(params.get("streams") || "[]");
    sources = streams.map((s, i) => ({
      ...s,
      color: streams.length === 1 ? getDeterministicColor(s.podName) : STREAM_COLORS[i % STREAM_COLORS.length],
    }));
  } catch (err) {
    console.error("[LOG-WIN] Unreadable streams parameter:", err);
  }
  return {
    sources,
    title: params.get("title") || sources[0]?.podName || "Logs",
    previous: params.get("previous") === "true",
  };
}

export function DedicatedLogWindow() {
  const { sources, title, previous } = useMemo(() => readWindowParams(), []);
  const namespace = sources[0]?.namespace || "default";
  const isSinglePodWindow = sources.length === 1;

  // Streams & lines state
  const [activeStreams, setActiveStreams] = useState<WindowStream[]>([]);
  const [lines, setLines] = useState<ProcessedLogLine[]>([]);
  const [connecting, setConnecting] = useState(true);
  const [errorMessage, setErrorMessage] = useState<string | null>(null);

  // Container switcher & multiplexing state
  const [containers, setContainers] = useState<ipc.ContainerDetail[]>([]);
  const [selectedContainer, setSelectedContainer] = useState(sources[0]?.containerName || "");
  const [allPods, setAllPods] = useState<ipc.PodSummary[]>([]);
  const [hiddenPods, setHiddenPods] = useState<string[]>([]);

  // Display & viewer toggles
  const [following, setFollowing] = useState(!previous);
  const [wrapLines, setWrapLines] = useState(false);
  const [showTimestamps, setShowTimestamps] = useState(true);
  const [showPrefixes, setShowPrefixes] = useState(sources.length > 1);

  const [rules, setRules] = useState<LogRules>({ filterRules: [], highlightRules: [] });
  const [timeRange, setTimeRange] = useState<LogTimeRange>("default");
  const [filterModalOpen, setFilterModalOpen] = useState(false);
  const [searchInput, setSearchInput] = useState("");

  const incomingQueueRef = useRef<ProcessedLogLine[]>([]);
  const registryRef = useRef<Map<string, { unsubscribe: () => void; stop: () => void }>>(new Map());

  const view = useLogView({
    lines,
    hiddenPods,
    filterRules: rules.filterRules,
    highlightRules: rules.highlightRules,
    searchInput,
    onSearchInputChange: setSearchInput,
    following,
    onFollowingChange: setFollowing,
    showPrefixes,
    showTimestamps,
    wrapLines,
    exportName: title,
    exportPrefixes: activeStreams.length > 1,
  });
  const { showToast } = view;

  // Containers and pods to choose from
  useEffect(() => {
    if (isSinglePodWindow) {
      kubeApi
        .getContainerDetails(namespace, sources[0].podName)
        .then((details) => {
          const list = details || [];
          setContainers(list);
          setSelectedContainer((prev) => prev || list[0]?.name || "");
        })
        .catch(() => {});
    }

    kubeApi
      .getPods(namespace)
      .then((pods) => setAllPods(pods || []))
      .catch(() => {});
  }, [isSinglePodWindow, namespace, sources]);

  // High-throughput stream ingestion batching: flush queued logs every 60ms
  useEffect(() => {
    const interval = setInterval(() => {
      if (incomingQueueRef.current.length === 0) return;
      const drained = incomingQueueRef.current.splice(0);
      setLines((prev) => prev.concat(drained).slice(-MAX_BUFFER_LINES));
    }, 60);
    return () => clearInterval(interval);
  }, []);

  // Counts calls to stopAllStreams, so a stream that was still connecting can tell it is not wanted
  const generationRef = useRef(0);

  /** Starts a stream; resolves to null if it failed or is no longer wanted */
  const startStream = useCallback(
    async (source: LogSource, range: LogTimeRange): Promise<WindowStream | null> => {
      const generation = generationRef.current;
      const isStale = () => generationRef.current !== generation;
      const stream: WindowStream = { ...source, streamId: "", status: "live" };
      const finish = (status: "ended" | "error", streamId?: string) => {
        // A short stream can end before it is added to the list
        stream.status = status;
        setActiveStreams((prev) =>
          prev.map((s) => (s.streamId === streamId && s.status !== "error" ? { ...s, status } : s))
        );
      };

      try {
        const { streamId, unsubscribe } = await startLogStream(
          source,
          { previous, timeRange: range },
          {
            line: (line) => {
              if (!isStale()) incomingQueueRef.current.push(line);
            },
            end: (reason, sid) => {
              if (isStale()) return;
              if (!previous && reason === "eof") playLogContainerGoneBeep();
              if (stream.status !== "error") finish("ended", sid);
            },
            error: (message, sid) => {
              if (isStale()) return;
              console.warn("[LOG-WIN] Stream error:", { streamId: sid, message });
              setErrorMessage(message);
              finish("error", sid);
            },
          }
        );
        const stop = () => {
          kubeApi.stopLogStream(streamId).catch(() => {});
        };
        if (isStale()) {
          unsubscribe();
          stop();
          return null;
        }
        registryRef.current.set(streamId, { unsubscribe, stop });
        stream.streamId = streamId;
        return stream;
      } catch (err: any) {
        if (!isStale()) {
          setErrorMessage(err?.message || String(err) || `Failed to start log stream for ${source.podName}`);
        }
        return null;
      }
    },
    [previous]
  );

  const stopStream = useCallback((streamId: string) => {
    const entry = registryRef.current.get(streamId);
    registryRef.current.delete(streamId);
    entry?.unsubscribe();
    entry?.stop();
  }, []);

  const stopAllStreams = useCallback(() => {
    generationRef.current++;
    [...registryRef.current.keys()].forEach(stopStream);
  }, [stopStream]);

  /** Replaces all streams, and everything shown, by the given ones */
  const restart = useCallback(
    async (targets: LogSource[], range: LogTimeRange) => {
      stopAllStreams();
      const generation = generationRef.current;
      incomingQueueRef.current = [];
      setLines([]);
      setActiveStreams([]);
      setErrorMessage(null);
      setConnecting(true);

      const results = await Promise.all(targets.map((t) => startStream(t, range)));
      if (generationRef.current !== generation) return;
      const started = results.filter((s) => s !== null);
      setActiveStreams(started);
      setConnecting(false);
      if (started.length > 0 && started.length < targets.length) {
        // The error of a pod that is gone must not cover the streams that work
        setErrorMessage(null);
        showToast(`${targets.length - started.length} of ${targets.length} log streams could not be started`);
      }
    },
    [showToast, startStream, stopAllStreams]
  );

  // Start the first streams on mount and clean up on unmount / window close
  useEffect(() => {
    if (sources.length === 0) {
      setConnecting(false);
      setErrorMessage("No pod specified for dedicated log window.");
      return;
    }
    restart(sources, "default");
    window.addEventListener("beforeunload", stopAllStreams);
    return () => {
      window.removeEventListener("beforeunload", stopAllStreams);
      stopAllStreams();
    };
  }, [restart, sources, stopAllStreams]);

  // Listen for pod deletion/termination of any streamed container in this log window
  const activeStreamsRef = useRef(activeStreams);
  activeStreamsRef.current = activeStreams;
  useEffect(
    () =>
      kubeApi.subscribeToResourceChanges((event) => {
        if (!isPodGone(event)) return;
        const gone = activeStreamsRef.current.filter(
          (s) =>
            s.podName === event.name &&
            (!event.namespace || s.namespace === event.namespace) &&
            s.status !== "ended"
        );
        if (gone.length === 0) return;

        playLogContainerGoneBeep();
        gone.forEach((s) => stopStream(s.streamId));
        incomingQueueRef.current.push(podGoneLine(gone[0].namespace, event.name, gone[0]));
        const goneIds = gone.map((s) => s.streamId);
        setActiveStreams((prev) =>
          prev.map((s) => (goneIds.includes(s.streamId) ? { ...s, status: "ended" } : s))
        );
      }),
    [stopStream]
  );

  const handleSelectContainer = (containerName: string) => {
    setSelectedContainer(containerName);
    restart([{ ...sources[0], containerName }], timeRange);
  };

  const handleAddStream = async (pod: ipc.PodSummary) => {
    const usedColors = new Set(activeStreams.map((s) => s.color));
    const stream = await startStream(
      {
        namespace: pod.namespace,
        podName: pod.name,
        containerName: pod.containers?.[0] || "",
        color: STREAM_COLORS.find((c) => !usedColors.has(c)) || getDeterministicColor(pod.name),
      },
      timeRange
    );
    if (stream) {
      setActiveStreams((prev) => [...prev, stream]);
      setShowPrefixes(true);
    }
  };

  const handleRemoveStream = (streamId: string) => {
    stopStream(streamId);
    setActiveStreams((prev) => prev.filter((s) => s.streamId !== streamId));
  };

  const togglePodVisibility = (podName: string) =>
    setHiddenPods((prev) =>
      prev.includes(podName) ? prev.filter((p) => p !== podName) : [...prev, podName]
    );

  const handleSelectTimeRange = async (nextRange: LogTimeRange) => {
    setTimeRange(nextRange);
    setFollowing(true);
    const targets =
      activeStreams.length > 0
        ? activeStreams
        : isSinglePodWindow
        ? [{ ...sources[0], containerName: selectedContainer }]
        : sources;
    await restart(targets, nextRange);
    showToast(`Time range set to ${getTimeRangeOption(nextRange).label}`);
  };

  const isAnyStreamLive = activeStreams.some((s) => s.status === "live");
  const isSinglePod = isSinglePodWindow && activeStreams.length <= 1;
  const presetTarget = {
    activeNamespace: namespace,
    workloadName: title,
    workloadKind: isSinglePodWindow ? "Pod" : "Combined",
    onApplyPreset: (preset: Parameters<typeof presetRules>[0]) => {
      setRules(presetRules(preset));
      showToast(`Applied preset "${preset.name}"`);
    },
  };

  return (
    <div className="h-screen w-screen flex flex-col bg-slate-950 text-slate-100 font-sans select-none overflow-hidden relative">
      <LogToast message={view.toast} />

      {/* Header Toolbar */}
      <header className="px-3 py-1.5 bg-slate-900/95 border-b border-slate-800 flex items-center justify-between gap-2 flex-shrink-0 flex-wrap">
        {/* Left: Brand, Status, Container Selector, Stream Chips & + Stream */}
        <div className="flex items-center space-x-2 min-w-0 flex-1 py-0.5">
          <img src={appIcon} alt="Kermitt" className="w-4 h-4 flex-shrink-0" />

          {/* Status Badge */}
          {errorMessage ? (
            <span className="inline-flex items-center space-x-1 text-[10px] font-semibold px-2 py-0.5 rounded-full bg-rose-950/80 text-rose-300 border border-rose-700/80 flex-shrink-0 whitespace-nowrap">
              <AlertTriangle className="w-3 h-3 text-rose-400" />
              <span>ERROR</span>
            </span>
          ) : previous ? (
            <span className="inline-flex items-center space-x-1 text-[10px] font-semibold px-2 py-0.5 rounded-full bg-amber-950/80 text-amber-300 border border-amber-600/80 flex-shrink-0 whitespace-nowrap">
              <History className="w-3 h-3 text-amber-400" />
              <span>PREVIOUS</span>
            </span>
          ) : isAnyStreamLive ? (
            <span
              role="img"
              aria-label="Live"
              title="Live"
              className="w-2 h-2 rounded-full bg-emerald-400 animate-pulse flex-shrink-0"
            />
          ) : connecting ? (
            <span className="inline-flex items-center space-x-1 text-[10px] font-semibold px-2 py-0.5 rounded-full bg-cyan-950 text-cyan-300 border border-cyan-800 flex-shrink-0 whitespace-nowrap">
              <span className="w-1.5 h-1.5 rounded-full bg-cyan-400 animate-ping" />
              <span>CONNECTING</span>
            </span>
          ) : (
            <span className="inline-flex items-center space-x-1 text-[10px] font-semibold px-2 py-0.5 rounded-full bg-slate-800 text-slate-400 border border-slate-700 flex-shrink-0 whitespace-nowrap">
              <span>ENDED</span>
            </span>
          )}

          {isSinglePod && containers.length > 0 ? (
            <ContainerSelect
              containers={containers}
              selected={selectedContainer}
              onSelect={handleSelectContainer}
            />
          ) : isSinglePodWindow && selectedContainer ? (
            <span className="text-[10px] px-1.5 py-0.5 rounded bg-cyan-950/80 text-cyan-300 border border-cyan-800/80 font-mono flex items-center space-x-1 flex-shrink-0 whitespace-nowrap">
              <Box className="w-2.5 h-2.5" />
              <span>{selectedContainer}</span>
            </span>
          ) : null}

          {activeStreams.length === 0 && (
            <span className="font-semibold text-xs text-white truncate font-mono">{title}</span>
          )}
          <StreamChipBar
            streams={activeStreams}
            hiddenPods={hiddenPods}
            onTogglePodVisibility={togglePodVisibility}
            onRemoveStream={handleRemoveStream}
            canRemove={activeStreams.length > 1}
            namedElsewhere={title}
            trailing={
              <AddStreamButton
                allPods={allPods}
                activeStreams={activeStreams}
                activeNamespace={namespace}
                onSelectPod={handleAddStream}
              />
            }
          />
        </div>

        {/* Right: Search, Filters, Display & Utility Controls */}
        <div className="flex items-center space-x-1 flex-shrink-0">
          <LogSearch view={view} />
          <LogToolbarExtras
            {...presetTarget}
            ruleCount={rules.filterRules.length + rules.highlightRules.length}
            activePresetName={rules.activePresetName}
            onOpenFilterModal={() => setFilterModalOpen(true)}
            timeRange={timeRange}
            onSelectTimeRange={handleSelectTimeRange}
            disableTimeRange={previous}
            onJumpToTimestamp={view.jumpToTimestamp}
            following={following}
            ended={previous}
            onStopFollowing={() => setFollowing(false)}
            onJumpToBottom={view.jumpToEnd}
            showTimestamps={showTimestamps}
            onToggleTimestamps={() => setShowTimestamps((prev) => !prev)}
            wrapLines={wrapLines}
            onToggleWrapLines={() => setWrapLines((prev) => !prev)}
            showPrefixes={showPrefixes}
            onTogglePrefixes={() => setShowPrefixes((prev) => !prev)}
            visibleLineCount={view.visibleLines.length}
            onExportLogs={view.exportLogs}
            onCopyLogs={view.copyLogs}
            onClearLogs={() => {
              incomingQueueRef.current = [];
              setLines([]);
            }}
          />
        </div>
      </header>

      <LogOutput
        view={view}
        errorMessage={errorMessage}
        target={sources.length > 1 ? title : `${namespace}/${title}`}
        waitingText={
          connecting
            ? `Connecting to log stream session for ${title}...`
            : "Waiting for incoming log entries..."
        }
        onAdjustFilters={() => setFilterModalOpen(true)}
      />

      {/* Footer Status Bar */}
      <footer className="px-4 py-1.5 bg-slate-900 border-t border-slate-800 text-[10px] text-slate-400 flex items-center justify-between flex-shrink-0">
        <div className="flex items-center space-x-3">
          <LogCounts view={view} />
        </div>

        <div className="flex items-center space-x-3">
          <span>
            Target: <span className="text-slate-300 font-mono">{title}</span>
          </span>
          <span>
            Namespace: <span className="text-cyan-400 font-mono">{namespace}</span>
          </span>
          <span className="text-slate-500">
            Streams: <span className="text-slate-300 font-mono">{activeStreams.length}</span>
          </span>
        </div>
      </footer>

      <LogFilterModal
        {...presetTarget}
        {...logRuleHandlers((change) => setRules((prev) => ({ ...prev, ...change(prev) })))}
        isOpen={filterModalOpen}
        onClose={() => setFilterModalOpen(false)}
        rules={rules.filterRules}
        highlightRules={rules.highlightRules}
      />
    </div>
  );
}
