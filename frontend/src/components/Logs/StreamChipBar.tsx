import React, { useState, useRef, useEffect, useLayoutEffect, useCallback } from "react";
import { X, ChevronDown } from "lucide-react";
import { useDismissableMenu } from "../../hooks/useDismissableMenu";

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
  const popoverRef = useRef<HTMLDivElement>(null);

  const [visibleCount, setVisibleCount] = useState<number>(streams.length);
  const [allowSingleShrink, setAllowSingleShrink] = useState<boolean>(false);
  const [popoverOpen, setPopoverOpen] = useState<boolean>(false);
  const overflowWrapperRef = useDismissableMenu(popoverOpen, () => setPopoverOpen(false));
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

  /** Name of a pod, which shows and hides its lines, and a button to remove it */
  const renderStream = (stream: StreamChipItem, truncated: boolean) => {
    const isHidden = hiddenPods.includes(stream.podName);
    return (
      <>
        <button
          type="button"
          onClick={() => onTogglePodVisibility(stream.podName)}
          aria-pressed={!isHidden}
          title={
            stream.isTerminated
              ? `Pod ${stream.podName} is terminated`
              : isHidden
              ? `Show logs for ${stream.podName}`
              : `Hide logs for ${stream.podName}`
          }
          className={`h-full flex items-center gap-1.5 text-left cursor-pointer rounded ${truncated ? "min-w-0" : ""}`}
        >
          <span
            className={`w-2 h-2 rounded-full flex-shrink-0 ${isHidden ? "opacity-40" : ""}`}
            style={{ backgroundColor: stream.isTerminated ? "var(--border-control)" : stream.color }}
          />
          <span
            className={`font-mono ${truncated ? "truncate" : "whitespace-nowrap"} ${
              isHidden ? "line-through text-slate-500" : stream.isTerminated ? "text-slate-400" : "text-slate-200"
            }`}
          >
            {stream.podName}
          </span>
          {stream.isTerminated && <span className="text-slate-400 flex-shrink-0">terminated</span>}
        </button>
        {canRemove && (
          <button
            type="button"
            onClick={() => onRemoveStream(stream.streamId)}
            aria-label={`Remove ${stream.podName}`}
            title={`Remove ${stream.podName}`}
            className="w-5 h-5 flex items-center justify-center flex-shrink-0 rounded cursor-pointer text-slate-400 hover:text-slate-100 hover:bg-slate-700"
          >
            <X className="w-3 h-3" />
          </button>
        )}
      </>
    );
  };

  const chipClass = "inline-flex items-center gap-1 h-[26px] pl-2 pr-1 rounded-md text-[11px] border border-slate-700";

  const overflowLabel =
    visibleStreams.length === 0
      ? `${overflowStreams.length} ${overflowStreams.length === 1 ? "pod" : "pods"}`
      : `+ ${overflowStreams.length} more ${overflowStreams.length === 1 ? "pod" : "pods"}`;

  return (
    <div ref={containerRef} className="relative flex items-center gap-1.5 flex-1 min-w-0">
      {/* Hidden off-flow measurement row for computing exact natural full-name chip widths */}
      <div
        ref={measureRowRef}
        aria-hidden="true"
        className="invisible pointer-events-none absolute top-0 left-0 flex items-center gap-1.5 whitespace-nowrap overflow-hidden max-w-full"
      >
        {streams.map((stream) => (
          <div key={stream.streamId} data-measure-chip className={`${chipClass} flex-shrink-0`}>
            {/* The same boxes as in renderStream, without anything to press */}
            <span className="flex items-center gap-1.5">
              <span className="w-2 h-2" />
              <span className="font-mono whitespace-nowrap">{stream.podName}</span>
              {stream.isTerminated && <span>terminated</span>}
            </span>
            {canRemove && <span className="w-5" />}
          </div>
        ))}
        <div
          ref={measureBadgeRef}
          className="btn btn-sm"
        >
          + {Math.max(streams.length, 1)} more {streams.length === 1 ? "pod" : "pods"}
          <ChevronDown />
        </div>
      </div>

      {/* Visible full-name stream chips */}
      {visibleStreams.map((stream, idx) => {
        const truncated = allowSingleShrink && idx === 0 && visibleStreams.length === 1;
        return (
          <div key={stream.streamId} className={`${chipClass} ${truncated ? "min-w-0 max-w-full" : "flex-shrink-0"}`}>
            {renderStream(stream, truncated)}
          </div>
        );
      })}

      {/* Overflow "+ N more pods" trigger & popover */}
      {overflowStreams.length > 0 && (
        <div ref={overflowWrapperRef} className="relative flex-shrink-0">
          <button
            type="button"
            onClick={() => setPopoverOpen((prev) => !prev)}
            aria-haspopup="dialog"
            aria-expanded={popoverOpen}
            className="btn btn-sm"
          >
            {overflowLabel}
            <ChevronDown aria-hidden />
          </button>

          {popoverOpen && (
            <div
              ref={popoverRef}
              role="dialog"
              aria-label="More pods"
              style={{
                left: `${popoverPos.left}px`,
                maxWidth: popoverPos.maxWidth ? `${popoverPos.maxWidth}px` : undefined,
              }}
              className="absolute top-full mt-1 z-50 w-max min-w-56 max-h-64 overflow-auto bg-slate-900 border border-slate-700 rounded-lg shadow-2xl p-1 text-xs"
            >
              {overflowStreams.map((stream) => (
                <div
                  key={stream.streamId}
                  className="h-8 px-2 flex items-center justify-between gap-3 rounded-md hover:bg-slate-800"
                >
                  {renderStream(stream, false)}
                </div>
              ))}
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
