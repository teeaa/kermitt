import React, { useState, useRef, useEffect, useLayoutEffect, useCallback } from "react";
import { X, ChevronDown } from "lucide-react";

export interface StreamChipItem {
  streamId: string;
  podName: string;
  color: string;
  isTerminated?: boolean;
}

export interface StreamChipBarProps {
  streams: StreamChipItem[];
  hiddenPods: string[];
  onTogglePodVisibility: (podName: string) => void;
  onRemoveStream: (streamId: string) => void;
  canRemove?: boolean;
  /** Pod already named by the tab or window; its chip is hidden while it is the only, unmuted stream */
  namedElsewhere?: string;
  /** Optional trailing element (e.g. [+ Stream] button) placed snug next to the chips */
  trailing?: React.ReactNode;
}

const CHIP_GAP_PX = 6; // Tailwind gap-1.5

export const StreamChipBar: React.FC<StreamChipBarProps> = ({
  streams: allStreams,
  hiddenPods,
  onTogglePodVisibility,
  onRemoveStream,
  canRemove = true,
  namedElsewhere,
  trailing,
}) => {
  const isRedundant =
    allStreams.length === 1 &&
    allStreams[0].podName === namedElsewhere &&
    !hiddenPods.includes(allStreams[0].podName);
  const streams = isRedundant ? [] : allStreams;
  const containerRef = useRef<HTMLDivElement>(null);
  const measureRowRef = useRef<HTMLDivElement>(null);
  const measureBadgeRef = useRef<HTMLDivElement>(null);
  const trailingRef = useRef<HTMLDivElement>(null);
  const overflowWrapperRef = useRef<HTMLDivElement>(null);
  const popoverRef = useRef<HTMLDivElement>(null);

  const [visibleCount, setVisibleCount] = useState<number>(streams.length);
  const [allowSingleShrink, setAllowSingleShrink] = useState<boolean>(false);
  const [popoverOpen, setPopoverOpen] = useState<boolean>(false);
  const [popoverPos, setPopoverPos] = useState<{ left: number; maxWidth?: number }>({ left: 0 });

  const streamsSignature = streams
    .map((s) => `${s.streamId}:${s.podName}:${s.isTerminated ? 1 : 0}`)
    .join("|");

  const recalculate = useCallback(() => {
    const container = containerRef.current;
    const measureRow = measureRowRef.current;
    if (!container || !measureRow || streams.length === 0) {
      setVisibleCount(streams.length);
      setAllowSingleShrink(false);
      return;
    }

    const containerWidth = container.clientWidth;
    if (containerWidth <= 0) return;

    const trailingWidth = trailingRef.current
      ? trailingRef.current.offsetWidth + CHIP_GAP_PX
      : 0;
    const available = Math.max(0, containerWidth - trailingWidth);

    const chipEls = measureRow.querySelectorAll<HTMLElement>("[data-measure-chip]");
    const chipWidths = Array.from(chipEls).map((el) => el.offsetWidth);
    if (chipWidths.length !== streams.length) return;

    const totalAll =
      chipWidths.reduce((sum, w) => sum + w, 0) +
      CHIP_GAP_PX * Math.max(0, chipWidths.length - 1);

    if (totalAll <= available) {
      setVisibleCount(streams.length);
      setAllowSingleShrink(false);
      return;
    }

    const badgeWidth = measureBadgeRef.current?.offsetWidth ?? 112;

    let used = 0;
    let count = 0;
    for (let i = 0; i < chipWidths.length; i++) {
      const needed = (count > 0 ? CHIP_GAP_PX : 0) + chipWidths[i];
      const remainingAfter = chipWidths.length - (count + 1);
      const overflowReserve = remainingAfter > 0 ? CHIP_GAP_PX + badgeWidth : 0;

      if (used + needed + overflowReserve <= available) {
        used += needed;
        count++;
      } else {
        break;
      }
    }

    if (count === 0) {
      if (streams.length === 1) {
        setVisibleCount(1);
        setAllowSingleShrink(true);
      } else {
        setVisibleCount(0);
        setAllowSingleShrink(false);
      }
      return;
    }

    setVisibleCount(count);
    setAllowSingleShrink(false);
  }, [streams.length]);

  useLayoutEffect(() => {
    recalculate();
  }, [recalculate, streamsSignature, canRemove]);

  useEffect(() => {
    const container = containerRef.current;
    if (!container || typeof ResizeObserver === "undefined") return;

    const observer = new ResizeObserver(() => {
      recalculate();
    });
    observer.observe(container);
    if (trailingRef.current) {
      observer.observe(trailingRef.current);
    }

    return () => observer.disconnect();
  }, [recalculate, trailing]);

  const visibleStreams = streams.slice(0, visibleCount);
  const overflowStreams = streams.slice(visibleCount);

  // Close popover automatically if all streams now fit inline
  useEffect(() => {
    if (overflowStreams.length === 0 && popoverOpen) {
      setPopoverOpen(false);
    }
  }, [overflowStreams.length, popoverOpen]);

  // Dismiss popover on outside click or Escape key
  useEffect(() => {
    if (!popoverOpen) return;

    const handleMouseDown = (e: MouseEvent) => {
      if (
        overflowWrapperRef.current &&
        !overflowWrapperRef.current.contains(e.target as Node)
      ) {
        setPopoverOpen(false);
      }
    };

    const handleKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.stopPropagation();
        setPopoverOpen(false);
      }
    };

    document.addEventListener("mousedown", handleMouseDown);
    window.addEventListener("keydown", handleKeyDown);
    return () => {
      document.removeEventListener("mousedown", handleMouseDown);
      window.removeEventListener("keydown", handleKeyDown);
    };
  }, [popoverOpen]);

  // Clamp overflow popover within viewport horizontally (accounting for app zoom scale)
  useLayoutEffect(() => {
    if (!popoverOpen) return;

    const updatePopoverPosition = () => {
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
        overflowRight > 0
          ? -Math.min(overflowRight, Math.max(0, parentRect.left - margin))
          : 0;
      const nextLeft = Math.round(shiftViewportPx / scale);

      setPopoverPos((prev) =>
        prev.left === nextLeft && prev.maxWidth === viewportMaxWidth
          ? prev
          : { left: nextLeft, maxWidth: viewportMaxWidth }
      );
    };

    updatePopoverPosition();
    window.addEventListener("resize", updatePopoverPosition);
    return () => window.removeEventListener("resize", updatePopoverPosition);
  }, [popoverOpen, overflowStreams.length, streamsSignature]);

  const renderChip = (stream: StreamChipItem, shrinkable: boolean) => {
    const isHidden = hiddenPods.includes(stream.podName);
    return (
      <div
        key={stream.streamId}
        className={`inline-flex items-center space-x-1 px-2 py-0.5 rounded-full text-[10px] font-mono border transition-all ${
          shrinkable ? "min-w-0 max-w-full" : "flex-shrink-0"
        } ${
          stream.isTerminated
            ? "bg-slate-900/60 border-slate-700 text-slate-400"
            : isHidden
            ? "bg-slate-900/40 border-slate-800 text-slate-500 line-through opacity-60"
            : "bg-slate-950/80 border-slate-700 text-slate-200"
        }`}
      >
        <button
          type="button"
          onClick={() => onTogglePodVisibility(stream.podName)}
          title={
            stream.isTerminated
              ? `Pod ${stream.podName} is terminated`
              : isHidden
              ? `Show logs for ${stream.podName}`
              : `Hide logs for ${stream.podName}`
          }
          className={`inline-flex items-center space-x-1 cursor-pointer focus:outline-none ${
            shrinkable ? "min-w-0" : ""
          }`}
        >
          <span
            className={`w-1.5 h-1.5 rounded-full flex-shrink-0 ${
              stream.isTerminated ? "bg-slate-500" : ""
            }`}
            style={{ backgroundColor: stream.isTerminated ? undefined : stream.color }}
          />
          <span className={shrinkable ? "truncate" : "whitespace-nowrap"}>
            {stream.podName}
          </span>
          {stream.isTerminated && (
            <span className="text-[9px] text-slate-400 bg-slate-800 px-1 rounded border border-slate-700 ml-1 flex-shrink-0">
              [Offline]
            </span>
          )}
        </button>
        {canRemove && (
          <button
            type="button"
            onClick={(e) => {
              e.stopPropagation();
              onRemoveStream(stream.streamId);
            }}
            title={`Remove stream for ${stream.podName}`}
            className="ml-0.5 text-slate-400 hover:text-rose-400 p-0.5 rounded transition-colors cursor-pointer flex-shrink-0"
          >
            <X className="w-2.5 h-2.5" />
          </button>
        )}
      </div>
    );
  };

  const overflowLabel =
    visibleStreams.length === 0
      ? `${overflowStreams.length} ${overflowStreams.length === 1 ? "pod" : "pods"}`
      : `+ ${overflowStreams.length} more ${overflowStreams.length === 1 ? "pod" : "pods"}`;

  return (
    <div ref={containerRef} className="relative flex items-center gap-1.5 flex-1 min-w-0 py-0.5">
      {/* Hidden off-flow measurement row for computing exact natural full-name chip widths */}
      <div
        ref={measureRowRef}
        aria-hidden="true"
        className="invisible pointer-events-none absolute top-0 left-0 flex items-center gap-1.5 whitespace-nowrap overflow-hidden max-w-full"
      >
        {streams.map((stream) => (
          <div
            key={stream.streamId}
            data-measure-chip
            className="inline-flex items-center space-x-1 px-2 py-0.5 rounded-full text-[10px] font-mono border flex-shrink-0"
          >
            <span className="inline-flex items-center space-x-1">
              <span className="w-1.5 h-1.5 rounded-full flex-shrink-0" />
              <span className="whitespace-nowrap">{stream.podName}</span>
              {stream.isTerminated && (
                <span className="text-[9px] px-1 rounded border ml-1">[Offline]</span>
              )}
            </span>
            {canRemove && (
              <span className="ml-0.5 p-0.5 inline-flex">
                <X className="w-2.5 h-2.5" />
              </span>
            )}
          </div>
        ))}
        <div
          ref={measureBadgeRef}
          className="inline-flex items-center space-x-1 px-2 py-0.5 rounded-full text-[10px] font-mono font-medium border flex-shrink-0 whitespace-nowrap"
        >
          <span>
            + {Math.max(streams.length, 1)} more {streams.length === 1 ? "pod" : "pods"}
          </span>
          <ChevronDown className="w-2.5 h-2.5" />
        </div>
      </div>

      {/* Visible full-name stream chips */}
      {visibleStreams.map((stream, idx) =>
        renderChip(stream, allowSingleShrink && idx === 0 && visibleStreams.length === 1)
      )}

      {/* Overflow "+ N more pods" trigger & popover */}
      {overflowStreams.length > 0 && (
        <div ref={overflowWrapperRef} className="relative flex-shrink-0">
          <button
            type="button"
            onClick={(e) => {
              e.stopPropagation();
              setPopoverOpen((prev) => !prev);
            }}
            className={`inline-flex items-center space-x-1 px-2 py-0.5 rounded-full text-[10px] font-mono font-medium border transition-colors cursor-pointer whitespace-nowrap ${
              popoverOpen
                ? "bg-cyan-950/80 border-cyan-500/70 text-cyan-200"
                : "bg-slate-800/90 hover:bg-slate-700/90 border-slate-600/80 text-slate-200"
            }`}
            title={`Show ${overflowStreams.length} more streaming ${
              overflowStreams.length === 1 ? "pod" : "pods"
            }`}
          >
            <span>{overflowLabel}</span>
            <ChevronDown
              className={`w-2.5 h-2.5 text-slate-400 transition-transform ${
                popoverOpen ? "rotate-180 text-cyan-300" : ""
              }`}
            />
          </button>

          {popoverOpen && (
            <div
              ref={popoverRef}
              onClick={(e) => e.stopPropagation()}
              onMouseDown={(e) => e.stopPropagation()}
              style={{
                left: `${popoverPos.left}px`,
                maxWidth: popoverPos.maxWidth ? `${popoverPos.maxWidth}px` : undefined,
              }}
              className="absolute top-full mt-1.5 z-50 w-max min-w-56 max-w-[calc(100vw-2rem)] bg-slate-900 border border-slate-700 rounded-lg shadow-2xl py-1.5 select-none"
            >
              <div className="px-2.5 pb-1.5 mb-1 border-b border-slate-800 flex items-center justify-between gap-4 text-[10px] font-semibold uppercase tracking-wider text-slate-400">
                <span>
                  {visibleStreams.length === 0
                    ? `Streaming Pods (${overflowStreams.length})`
                    : `More Streaming Pods (${overflowStreams.length})`}
                </span>
                <span className="font-normal normal-case text-slate-500">
                  Click pod to mute/unmute
                </span>
              </div>

              <div className="max-h-64 overflow-y-auto overflow-x-auto px-1.5 space-y-0.5">
                {overflowStreams.map((stream) => {
                  const isHidden = hiddenPods.includes(stream.podName);
                  return (
                    <div
                      key={stream.streamId}
                      className={`flex items-center justify-between gap-2 px-2 py-1 rounded-md text-xs font-mono transition-colors ${
                        stream.isTerminated
                          ? "text-slate-400 hover:bg-slate-800/70"
                          : isHidden
                          ? "text-slate-500 line-through opacity-70 hover:bg-slate-800/60"
                          : "text-slate-200 hover:bg-slate-800/90"
                      }`}
                    >
                      <button
                        type="button"
                        onClick={() => onTogglePodVisibility(stream.podName)}
                        title={
                          stream.isTerminated
                            ? `Pod ${stream.podName} is terminated`
                            : isHidden
                            ? `Show logs for ${stream.podName}`
                            : `Hide logs for ${stream.podName}`
                        }
                        className="flex items-center space-x-2 text-left cursor-pointer focus:outline-none whitespace-nowrap flex-1"
                      >
                        <span
                          className={`w-2 h-2 rounded-full flex-shrink-0 ${
                            stream.isTerminated ? "bg-slate-500" : ""
                          }`}
                          style={{
                            backgroundColor: stream.isTerminated ? undefined : stream.color,
                          }}
                        />
                        <span>{stream.podName}</span>
                        {stream.isTerminated && (
                          <span className="text-[9px] text-slate-400 bg-slate-800 px-1 rounded border border-slate-700">
                            [Offline]
                          </span>
                        )}
                      </button>

                      {canRemove && (
                        <button
                          type="button"
                          onClick={(e) => {
                            e.stopPropagation();
                            onRemoveStream(stream.streamId);
                          }}
                          title={`Remove stream for ${stream.podName}`}
                          className="text-slate-400 hover:text-rose-400 hover:bg-slate-700/70 p-0.5 rounded transition-colors cursor-pointer flex-shrink-0"
                        >
                          <X className="w-3 h-3" />
                        </button>
                      )}
                    </div>
                  );
                })}
              </div>
            </div>
          )}
        </div>
      )}

      {/* Trailing controls (e.g. [+ Stream] button) placed snug right after chips/overflow badge */}
      {trailing && (
        <div ref={trailingRef} className="flex-shrink-0">
          {trailing}
        </div>
      )}
    </div>
  );
};
