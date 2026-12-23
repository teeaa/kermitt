import React, { useLayoutEffect, useMemo, useRef } from "react";
import { Loader2, TriangleAlert } from "lucide-react";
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
      role="log"
      // Reading out every new line would drown everything else
      aria-live="off"
      aria-label={`Logs of ${target}`}
      tabIndex={0}
      style={LOG_FONT}
      className="log-container flex-1 min-h-0 bg-terminal text-slate-100 overflow-y-auto p-3 leading-5 select-text relative focus-visible:-outline-offset-2"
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
        <div className="h-full flex items-center justify-center p-4 font-sans text-xs text-slate-400">
          {view.lines.length > 0 ? (
            <div className="flex flex-col items-center gap-3">
              <span>
                {view.lines.length === 1 ? "The only line is" : `All ${view.lines.length.toLocaleString()} lines are`} hidden
                by filters or hidden pods
              </span>
              <button type="button" onClick={onAdjustFilters} className="btn">
                Edit filters
              </button>
            </div>
          ) : errorMessage ? (
            <div role="alert" className="max-w-xl w-full space-y-3">
              <div className="flex items-center gap-2 text-rose-400 font-medium">
                <TriangleAlert className="w-4 h-4 flex-shrink-0" aria-hidden />
                Could not open the logs of {target}
              </div>
              <div style={LOG_FONT} className="text-slate-200 break-words select-text">
                {formatErrorMessage(errorMessage)}
              </div>
              {errorAction}
            </div>
          ) : (
            <div role="status" className="flex items-center gap-2">
              <Loader2 className="w-4 h-4 animate-spin text-cyan-400" aria-hidden />
              {waitingText}
            </div>
          )}
        </div>
      )}
      {visibleLines.length > 0 && errorMessage && (
        <div role="alert" className="mt-2 p-2 rounded-md bg-rose-950 text-rose-300 flex items-center gap-2 font-sans text-xs">
          <TriangleAlert className="w-4 h-4 flex-shrink-0" aria-hidden />
          <span>The logs stopped: {formatErrorMessage(errorMessage)}</span>
        </div>
      )}
    </div>
  );
};
