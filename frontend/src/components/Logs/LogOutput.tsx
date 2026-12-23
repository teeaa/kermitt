import React, { useLayoutEffect, useMemo, useRef } from "react";
import { AlertTriangle, SlidersHorizontal } from "lucide-react";
import { useVirtualRows } from "../../hooks/useVirtualRows";
import { LogLineItem, formatErrorMessage } from "./LogLineItem";
import { LogView } from "./useLogView";

// One unwrapped line at the default font size: leading-5 and the padding around it
const LINE_HEIGHT = 26;

const LOG_FONT: React.CSSProperties = {
  fontFamily: "var(--log-font-family, ui-monospace, monospace)",
  fontSize: "var(--log-font-size, 12px)",
};

interface LogOutputProps {
  view: LogView;
  /** Set while the stream is in error */
  errorMessage?: string | null;
  /** namespace/pod, for the error text */
  target: string;
  waitingText: string;
  onAdjustFilters: () => void;
  /** Shown below the error when there are no lines */
  errorAction?: React.ReactNode;
}

/** The scrolling log text. Give it a `key` per log, so that each has its own scroll position. */
export const LogOutput: React.FC<LogOutputProps> = ({
  view,
  errorMessage,
  target,
  waitingText,
  onAdjustFilters,
  errorAction,
}) => {
  const { visibleLines, following, onFollowingChange, scrollTarget } = view;
  const containerRef = useRef<HTMLDivElement>(null);
  const keys = useMemo(() => visibleLines.map((l) => l.id), [visibleLines]);
  const rows = useVirtualRows({
    containerRef,
    keys,
    estimate: LINE_HEIGHT,
    stickToBottom: following && !view.isSearchOpen,
  });

  const handledTarget = useRef(scrollTarget);
  useLayoutEffect(() => {
    if (scrollTarget === handledTarget.current) return;
    handledTarget.current = scrollTarget;
    if (scrollTarget) rows.scrollToIndex(scrollTarget.row);
  });

  const handleScroll = (e: React.UIEvent<HTMLDivElement>) => {
    const { scrollHeight, scrollTop, clientHeight } = e.currentTarget;
    const isAtBottom = scrollHeight - scrollTop - clientHeight < 40;
    if (isAtBottom !== following) onFollowingChange(isAtBottom);
  };

  return (
    <div
      ref={containerRef}
      onScroll={handleScroll}
      style={LOG_FONT}
      className="log-container flex-1 min-h-0 bg-terminal text-slate-100 overflow-y-auto p-3 leading-5 select-text relative"
    >
      {visibleLines.length > 0 ? (
        <div style={{ paddingTop: rows.padTop, paddingBottom: rows.padBottom }}>
          {visibleLines.slice(rows.start, rows.end).map((entry, i) => {
            const row = rows.start + i;
            return (
              // flow-root and padding, not margins, so that the measured height is the full one
              <div key={entry.id} data-row-index={row} className="flow-root pb-0.5">
                <LogLineItem
                  entry={entry}
                  searchQuery={view.query}
                  activeOccurrence={row === view.activeRow ? view.activeOccurrence : -1}
                  compiledHighlights={view.compiledHighlights}
                  isJumpTarget={view.jumpLineId === entry.id}
                  showPrefixes={view.showPrefixes}
                  showTimestamps={view.showTimestamps}
                  wrapLines={view.wrapLines}
                  isExpanded={view.expandedLines.has(entry.id)}
                  isJsonCopied={view.copiedItem === entry.id}
                  onToggleExpand={view.toggleExpanded}
                  onCopyJson={view.copyJson}
                />
              </div>
            );
          })}
        </div>
      ) : (
        <div className="h-full flex items-center justify-center text-slate-500 text-xs p-4 select-none">
          {view.lines.length > 0 ? (
            <div className="flex flex-col items-center space-y-2">
              <SlidersHorizontal className="w-5 h-5 text-slate-600" />
              <span>All {view.lines.length} lines hidden by active filters or pod toggles.</span>
              <button
                type="button"
                onClick={onAdjustFilters}
                className="text-cyan-400 hover:underline text-xs cursor-pointer"
              >
                Adjust filter rules ({view.filterRules.length} configured)
              </button>
            </div>
          ) : errorMessage ? (
            <div className="max-w-xl w-full p-4 rounded-lg bg-rose-950/20 border border-rose-900/50 text-left space-y-3 animate-in fade-in duration-150">
              <div className="flex items-start space-x-2.5">
                <AlertTriangle className="w-4 h-4 text-rose-400 mt-0.5 flex-shrink-0" />
                <div className="space-y-1 min-w-0 flex-1">
                  <div className="text-rose-400 font-semibold text-xs tracking-wide">
                    [STREAM ERROR] Unable to open log stream for pod {target}:
                  </div>
                  <div
                    style={LOG_FONT}
                    className="text-slate-300 leading-relaxed break-words bg-black/40 p-2.5 rounded border border-rose-950/80 select-text"
                  >
                    {formatErrorMessage(errorMessage)}
                  </div>
                </div>
              </div>
              {errorAction}
            </div>
          ) : (
            <div className="flex items-center space-x-2">
              <span className="w-2 h-2 rounded-full bg-cyan-400 animate-ping" />
              <span>{waitingText}</span>
            </div>
          )}
        </div>
      )}
      {visibleLines.length > 0 && errorMessage && (
        <div className="mt-2 p-2 rounded bg-rose-950/40 border border-rose-800/80 text-rose-300 flex items-center space-x-2">
          <AlertTriangle className="w-3.5 h-3.5 text-rose-400 flex-shrink-0" />
          <span>[STREAM ERROR] {formatErrorMessage(errorMessage)}</span>
        </div>
      )}
    </div>
  );
};
