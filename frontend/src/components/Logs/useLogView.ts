import { useCallback, useDeferredValue, useEffect, useMemo, useRef, useState } from "react";
import { kubeApi } from "../../services/kubeApi";
import { useCopy } from "../../hooks/useCopy";
import {
  LogFilterRule,
  LogHighlightRule,
  compileHighlightRules,
  extractFilterPatterns,
  matchesCompiledFilters,
} from "../../hooks/useLogFilters";
import {
  LogExportFormat,
  buildExportFilename,
  findNearestLogRowByTimestamp,
  formatLogsForExport,
  parseJumpTimestamp,
} from "../../utils/logExportAndTime";
import { ProcessedLogLine } from "../../utils/logParser";

export interface LogViewOptions {
  lines: ProcessedLogLine[];
  hiddenPods: string[];
  filterRules: LogFilterRule[];
  highlightRules: LogHighlightRule[];
  searchInput: string;
  onSearchInputChange: (value: string) => void;
  /** Whether the view stays at the newest line */
  following: boolean;
  onFollowingChange: (following: boolean) => void;
  showPrefixes: boolean;
  showTimestamps: boolean;
  wrapLines: boolean;
  exportName: string;
  /** Names the pod on every exported line, even when that is off on screen */
  exportPrefixes: boolean;
  /** Also gets the messages that the view shows itself */
  onToast?: (msg: string) => void;
  /** False while something else than a log is shown, so that Cmd/Ctrl+F is left alone */
  enabled?: boolean;
}

const NO_MATCHES: number[] = [];

/** Searching, filtering, copying and exporting log lines, for the log drawer and the log windows */
export function useLogView(options: LogViewOptions) {
  const { lines, hiddenPods, filterRules, highlightRules, searchInput, enabled = true } = options;
  const { onSearchInputChange, onFollowingChange } = options;

  const [isSearchOpen, setIsSearchOpen] = useState(false);
  const [matchIndex, setMatchIndex] = useState(0);
  const [expandedLines, setExpandedLines] = useState<Set<string>>(new Set());
  const [jumpLineId, setJumpLineId] = useState<string | null>(null);
  // A new object for every request, so that asking for the same row twice scrolls twice
  const [scrollTarget, setScrollTarget] = useState<{ row: number } | null>(null);
  const searchInputRef = useRef<HTMLInputElement>(null);

  const [toast, setToast] = useState<string | null>(null);
  const toastTimer = useRef<ReturnType<typeof setTimeout>>(undefined);
  const onToastRef = useRef(options.onToast);
  onToastRef.current = options.onToast;
  const showToast = useCallback((msg: string) => {
    setToast(msg);
    onToastRef.current?.(msg);
    clearTimeout(toastTimer.current);
    toastTimer.current = setTimeout(() => setToast(null), 3000);
  }, []);
  const { copiedItem, copy } = useCopy(showToast);

  const deferredInput = useDeferredValue(searchInput);
  const query = isSearchOpen ? deferredInput.trim().toLowerCase() : "";

  const visibleLines = useMemo(() => {
    const filters = extractFilterPatterns(filterRules);
    return lines.filter(
      (line) =>
        (!query || line.lower.includes(query)) &&
        !hiddenPods.includes(line.podName) &&
        (!filters.hasAny || matchesCompiledFilters(line.raw ?? line.line, line.lower, filters))
    );
  }, [lines, hiddenPods, filterRules, query]);

  const compiledHighlights = useMemo(() => compileHighlightRules(highlightRules), [highlightRules]);

  // The row of every match; a row with several matches is listed several times
  const matchRows = useMemo(() => {
    if (!query) return NO_MATCHES;
    const rows: number[] = [];
    visibleLines.forEach(({ lower }, row) => {
      for (let pos = lower.indexOf(query); pos !== -1; pos = lower.indexOf(query, pos + query.length)) {
        rows.push(row);
      }
    });
    return rows;
  }, [query, visibleLines]);

  const matchCount = matchRows.length;
  // Matches disappear when old lines leave the buffer
  const activeMatch = Math.max(0, Math.min(matchIndex, matchCount - 1));
  const activeRow = matchRows[activeMatch];
  let activeOccurrence = 0;
  while (activeOccurrence < activeMatch && matchRows[activeMatch - activeOccurrence - 1] === activeRow) {
    activeOccurrence++;
  }

  const hasMatches = matchCount > 0;
  useEffect(() => {
    if (hasMatches) setScrollTarget({ row: activeRow });
    // oxlint-disable-next-line react-hooks/exhaustive-deps -- not on activeRow: new lines must not scroll the view back
  }, [query, activeMatch, hasMatches]);

  const openSearch = useCallback(() => {
    setIsSearchOpen(true);
    setTimeout(() => {
      searchInputRef.current?.focus();
      searchInputRef.current?.select();
    }, 50);
  }, []);

  const closeSearch = () => {
    setIsSearchOpen(false);
    onSearchInputChange("");
    setMatchIndex(0);
  };

  const changeSearch = (value: string) => {
    onSearchInputChange(value);
    setMatchIndex(0);
  };

  const moveMatch = (step: 1 | -1) => {
    if (matchCount > 0) setMatchIndex((activeMatch + step + matchCount) % matchCount);
  };

  useEffect(() => {
    if (!enabled) return;
    const handleKeyDown = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "f") {
        e.preventDefault();
        openSearch();
      }
    };
    window.addEventListener("keydown", handleKeyDown);
    return () => window.removeEventListener("keydown", handleKeyDown);
  }, [enabled, openSearch]);

  const jumpToTimestamp = (rawInput: string) => {
    if (visibleLines.length === 0) {
      showToast("No log lines available to jump to");
      return;
    }
    const targetMs = parseJumpTimestamp(rawInput, visibleLines);
    if (targetMs === null) {
      showToast(`Could not parse timestamp "${rawInput}" (try 14:32:05 or -5m)`);
      return;
    }
    const row = findNearestLogRowByTimestamp(visibleLines, targetMs);
    if (row < 0) {
      showToast("No timestamped log lines found in current view");
      return;
    }
    const { id, timestamp } = visibleLines[row];
    onFollowingChange(false);
    setScrollTarget({ row });
    setJumpLineId(id);
    setTimeout(() => setJumpLineId((current) => (current === id ? null : current)), 2800);
    showToast(`Jumped to line ${row + 1}${timestamp ? ` (${timestamp})` : ""}`);
  };

  const jumpToEnd = () => {
    onFollowingChange(true);
    setScrollTarget({ row: visibleLines.length - 1 });
  };

  const exportLogs = async (format: LogExportFormat) => {
    if (visibleLines.length === 0) return;
    try {
      const content = formatLogsForExport(visibleLines, format, {
        showPrefixes: options.showPrefixes || options.exportPrefixes,
        showTimestamps: options.showTimestamps,
      });
      const savedPath = await kubeApi.exportLogsToFile(
        buildExportFilename(options.exportName, format),
        format,
        content
      );
      if (savedPath) {
        showToast(`Exported ${visibleLines.length} lines to ${savedPath.split(/[\\/]/).pop() || savedPath}`);
      }
    } catch (err: any) {
      showToast(`Export failed: ${err?.message || err}`);
    }
  };

  const copyLogs = () => {
    if (visibleLines.length === 0) return;
    copy(
      visibleLines.map((l) => l.raw ?? l.line).join("\n"),
      `Copied ${visibleLines.length} lines to clipboard`,
      "all"
    );
  };

  const copyJson = useCallback(
    (lineId: string, json: string) => {
      copy(json, "Copied JSON to clipboard", lineId);
    },
    [copy]
  );

  const toggleExpanded = useCallback((lineId: string) => {
    setExpandedLines((prev) => {
      const next = new Set(prev);
      if (!next.delete(lineId)) next.add(lineId);
      return next;
    });
  }, []);

  return {
    ...options,
    toast,
    showToast,
    visibleLines,
    compiledHighlights,
    query,
    isSearchOpen,
    searchInputRef,
    openSearch,
    closeSearch,
    changeSearch,
    moveMatch,
    matchCount,
    activeMatch,
    activeRow,
    activeOccurrence,
    scrollTarget,
    jumpLineId,
    jumpToTimestamp,
    jumpToEnd,
    exportLogs,
    copyLogs,
    copyJson,
    copiedItem,
    expandedLines,
    toggleExpanded,
  };
}

export type LogView = ReturnType<typeof useLogView>;
