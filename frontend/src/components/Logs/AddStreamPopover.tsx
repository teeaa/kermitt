import React, { useState, useRef, useEffect, useLayoutEffect, useMemo } from "react";
import { ipc } from "../../../wailsjs/go/models";
import { useVirtualRows } from "../../hooks/useVirtualRows";
import { kubeApi } from "../../services/kubeApi";

export interface AddStreamPopoverProps {
  /** Pods of the selected namespace, or of all of them. Loaded here if missing or empty. */
  allPods?: ipc.PodSummary[];
  activeStreams: { namespace: string; podName: string }[];
  onSelectPod: (pod: ipc.PodSummary) => void;
}

const podKey = (namespace: string, name: string) => `${namespace}/${name}`;

/** Pods of the namespace selected in the main window, which a log window knows only from the settings */
async function loadSelectedPods(): Promise<ipc.PodSummary[]> {
  const { lastContext, lastNamespace, contextNamespaces } = await kubeApi.getAppSettings();
  // lastContext is unset until the first switch; after one, lastNamespace can be the previous context's
  const namespace = lastContext ? contextNamespaces?.[lastContext] : lastNamespace;
  return kubeApi.getPods(namespace || "all");
}

export const AddStreamPopover: React.FC<AddStreamPopoverProps> = ({
  allPods,
  activeStreams,
  onSelectPod,
}) => {
  const [searchQuery, setSearchQuery] = useState("");
  const [loadedPods, setLoadedPods] = useState<ipc.PodSummary[] | null>(null);
  const [loadFailed, setLoadFailed] = useState(false);
  const [positionStyle, setPositionStyle] = useState<{ left: number; maxWidth?: number }>({ left: 0 });
  const popoverRef = useRef<HTMLDivElement>(null);
  const listRef = useRef<HTMLDivElement>(null);

  const mustLoad = !allPods?.length;
  useEffect(() => {
    if (!mustLoad) return;
    let isCurrent = true;
    setLoadedPods(null);
    setLoadFailed(false);
    loadSelectedPods()
      .then((pods) => isCurrent && setLoadedPods(pods))
      .catch((err) => {
        console.error("[LOGS] Failed to load the pods to add:", err);
        if (isCurrent) setLoadFailed(true);
      });
    return () => {
      isCurrent = false;
    };
  }, [mustLoad]);

  const pool = mustLoad ? loadedPods : allPods;
  const candidatePods = useMemo(() => {
    const shown = new Set(activeStreams.map((s) => podKey(s.namespace, s.podName)));
    const query = searchQuery.toLowerCase().trim();
    return (pool ?? []).filter((pod) => {
      const key = podKey(pod.namespace, pod.name);
      return !shown.has(key) && key.toLowerCase().includes(query);
    });
  }, [pool, activeStreams, searchQuery]);

  const rows = useVirtualRows({
    containerRef: listRef,
    keys: useMemo(() => candidatePods.map((pod) => podKey(pod.namespace, pod.name)), [candidatePods]),
    estimate: 32,
  });

  // Keep popover within viewport horizontally as its width adapts to full pod names
  useLayoutEffect(() => {
    const updatePosition = () => {
      const el = popoverRef.current;
      const parent = el?.parentElement;
      if (!el || !parent) return;

      const margin = 16;
      const parentRect = parent.getBoundingClientRect();
      const initialRect = el.getBoundingClientRect();
      const scale = el.offsetWidth > 0 ? initialRect.width / el.offsetWidth : 1;

      const viewportMaxWidth = Math.max(240, Math.floor((window.innerWidth - margin * 2) / scale));
      el.style.maxWidth = `${viewportMaxWidth}px`;

      const elRect = el.getBoundingClientRect();
      const overflowRight = parentRect.left + elRect.width - (window.innerWidth - margin);
      const shiftViewportPx =
        overflowRight > 0 ? -Math.min(overflowRight, Math.max(0, parentRect.left - margin)) : 0;
      const nextLeft = Math.round(shiftViewportPx / scale);

      setPositionStyle((prev) =>
        prev.left === nextLeft && prev.maxWidth === viewportMaxWidth
          ? prev
          : { left: nextLeft, maxWidth: viewportMaxWidth }
      );
    };

    updatePosition();
    window.addEventListener("resize", updatePosition);
    return () => window.removeEventListener("resize", updatePosition);
  }, [candidatePods]);

  return (
    <div
      ref={popoverRef}
      role="dialog"
      aria-label="Add a pod"
      style={{
        left: `${positionStyle.left}px`,
        maxWidth: positionStyle.maxWidth ? `${positionStyle.maxWidth}px` : undefined,
      }}
      className="absolute top-full mt-1 z-50 w-max min-w-80 bg-slate-900 border border-slate-700 rounded-lg shadow-2xl p-2 text-xs"
    >
      <input
        type="text"
        value={searchQuery}
        onChange={(e) => setSearchQuery(e.target.value)}
        aria-label="Search pods"
        placeholder="Search pods"
        className="field mb-1"
        autoFocus
      />

      <div ref={listRef} className="max-h-52 overflow-y-auto [scrollbar-gutter:stable]">
        {candidatePods.length === 0 ? (
          <p role="status" className="text-slate-400 py-3 text-center">
            {loadFailed
              ? "Could not load the pods"
              : !pool
              ? "Loading pods…"
              : searchQuery.trim()
              ? `No pod matches "${searchQuery.trim()}"`
              : "There are no other pods to add"}
          </p>
        ) : (
          <>
            <div style={{ height: rows.padTop }} />
            {candidatePods.slice(rows.start, rows.end).map((pod, i) => (
              <button
                key={podKey(pod.namespace, pod.name)}
                data-row-index={rows.start + i}
                type="button"
                onClick={() => onSelectPod(pod)}
                className="w-full min-h-8 px-2 py-1 rounded-md text-left flex items-center justify-between gap-4 cursor-pointer hover:bg-slate-800 focus-visible:-outline-offset-2"
              >
                <span className="min-w-0 break-words font-mono text-slate-100">
                  <span className="text-slate-400">{pod.namespace}/</span>
                  {pod.name}
                </span>
                <span className={`flex-shrink-0 ${pod.status === "Running" ? "text-slate-400" : "text-amber-400"}`}>
                  {pod.status}
                </span>
              </button>
            ))}
            <div style={{ height: rows.padBottom }} />
          </>
        )}
      </div>
    </div>
  );
};
