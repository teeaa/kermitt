import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { ipc } from "../../../wailsjs/go/models";
import { kubeApi } from "../../services/kubeApi";
import { LogRules, logRuleHandlers, presetRules } from "../../hooks/useLogFilters";
import { LogTimeRange, getTimeRangeOption } from "../../utils/logExportAndTime";
import { playLogContainerGoneBeep } from "../../utils/sound";
import { ProcessedLogLine } from "../../utils/logParser";
import { AddStreamButton, ContainerSelect, LogCounts, LogSearch, LogStatus } from "./LogControls";
import { LogFilterModal } from "./LogFilterModal";
import { STREAM_COLORS, getDeterministicColor } from "./LogLineItem";
import { LogOutput } from "./LogOutput";
import { LogToolbarExtras } from "./LogToolbarExtras";
import { LogSource, isPodGone, podGoneLine, startLogStream } from "./logStreams";
import { StreamChipBar } from "./StreamChipBar";
import { useLogView } from "./useLogView";

interface WindowStream extends LogSource {
  streamId: string;
  status: "live" | "ended" | "error";
}

const MAX_BUFFER_LINES = 10000;

/** What App.OpenLogWindow put in the address: the context the logs are in, the title, the streams, and which logs to show */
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
    contextName: params.get("context") || "",
    title: params.get("title") || sources[0]?.podName || "Logs",
    previous: params.get("previous") === "true",
  };
}

export function DedicatedLogWindow() {
  const { sources, contextName, title, previous } = useMemo(() => readWindowParams(), []);
  const namespace = sources[0]?.namespace || "default";
  const isSinglePodWindow = sources.length === 1;

  // The backend starts streams only in the active context, which the main window can switch
  const [activeContext, setActiveContext] = useState(contextName);
  const isAway = activeContext !== contextName;
  useEffect(() => kubeApi.subscribeToContextChanges(setActiveContext), []);

  // Streams & lines state
  const [activeStreams, setActiveStreams] = useState<WindowStream[]>([]);
  const [lines, setLines] = useState<ProcessedLogLine[]>([]);
  const [connecting, setConnecting] = useState(true);
  const [errorMessage, setErrorMessage] = useState<string | null>(null);

  // Container switcher & multiplexing state
  const [containers, setContainers] = useState<ipc.ContainerDetail[]>([]);
  const [selectedContainer, setSelectedContainer] = useState(sources[0]?.containerName || "");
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

  // Containers to choose from
  useEffect(() => {
    if (!isSinglePodWindow) return;
    kubeApi
      .getContainerDetails(namespace, sources[0].podName)
      .then((details) => {
        const list = details || [];
        setContainers(list);
        setSelectedContainer((prev) => prev || list[0]?.name || "");
      })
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
          { contextName, previous, timeRange: range },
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
          setErrorMessage(err?.message || String(err) || `Could not open the logs of ${source.podName}`);
        }
        return null;
      }
    },
    [contextName, previous]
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
      setErrorMessage("This window was opened without a pod. Close it and open the logs again.");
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
        // Another cluster can have a pod with the same name
        if (event.context !== contextName || !isPodGone(event)) return;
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
    [contextName, stopStream]
  );

  /** Restarting would end the streams that still run, and the backend would refuse the new ones */
  const refuseWhileAway = () => {
    if (isAway) showToast(`These logs are in the context "${contextName}". Switch to it in the main window first.`);
    return isAway;
  };

  const handleSelectContainer = (containerName: string) => {
    if (refuseWhileAway()) return;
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
    if (refuseWhileAway()) return;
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
    <div className="h-screen w-screen flex flex-col bg-slate-950 text-slate-100 text-xs overflow-hidden relative">
      <div role="status" className="fixed bottom-10 left-1/2 -translate-x-1/2 z-[60] max-w-[80vw] pointer-events-none">
        {view.toast && (
          <div className="bg-slate-800 border border-slate-600 rounded-lg shadow-2xl px-4 py-2 break-words">
            {view.toast}
          </div>
        )}
      </div>

      <header className="px-3 py-1.5 bg-slate-900 border-b border-slate-800 flex items-center justify-between gap-2 flex-shrink-0 flex-wrap select-none">
        <div className="flex items-center gap-3 min-w-0 flex-1">
          <h1 className="font-semibold truncate max-w-80 flex-shrink-0" title={title}>
            {title}
          </h1>
          <LogStatus
            state={
              errorMessage
                ? "error"
                : previous
                ? "previous"
                : activeStreams.some((s) => s.status === "live")
                ? "live"
                : connecting
                ? "connecting"
                : "ended"
            }
          />

          {isSinglePod && containers.length > 0 ? (
            <ContainerSelect
              containers={containers}
              selected={selectedContainer}
              onSelect={handleSelectContainer}
            />
          ) : isSinglePodWindow && selectedContainer ? (
            <span className="font-mono text-slate-400">{selectedContainer}</span>
          ) : null}

          <StreamChipBar
            streams={activeStreams}
            hiddenPods={hiddenPods}
            onTogglePodVisibility={togglePodVisibility}
            onRemoveStream={handleRemoveStream}
            canRemove={activeStreams.length > 1}
            namedElsewhere={title}
            trailing={
              // It lists the pods of the active context
              !isAway && <AddStreamButton activeStreams={activeStreams} onSelectPod={handleAddStream} />
            }
          />
        </div>

        <div className="flex items-center gap-0.5 flex-shrink-0">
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
        waitingText={connecting ? `Connecting to ${title}…` : "Waiting for new lines…"}
        onAdjustFilters={() => setFilterModalOpen(true)}
      />

      <footer className="px-3 h-7 bg-slate-900 border-t border-slate-800 text-[11px] text-slate-400 flex items-center justify-between flex-shrink-0">
        <LogCounts view={view} />
        <span className="truncate" title={contextName}>
          Context: {contextName} · Namespace: {namespace}
        </span>
      </footer>

      {filterModalOpen && (
        <LogFilterModal
          {...presetTarget}
          {...logRuleHandlers((change) => setRules((prev) => ({ ...prev, ...change(prev) })))}
          onClose={() => setFilterModalOpen(false)}
          rules={rules.filterRules}
          highlightRules={rules.highlightRules}
        />
      )}
    </div>
  );
}
