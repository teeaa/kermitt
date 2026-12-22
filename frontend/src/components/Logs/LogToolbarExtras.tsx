import React, { useState, useRef, useEffect, useMemo } from "react";
import {
  ArrowDownCircle,
  ChevronDown,
  Copy,
  Download,
  ExternalLink,
  History,
  Check,
  MoreHorizontal,
  SlidersHorizontal,
  Trash2,
  Box,
  Layers,
  Globe,
} from "lucide-react";
import {
  LogFilterPreset,
  useLogFilterPresets,
  scorePresetRelevance,
  deriveWorkloadKey,
} from "../../hooks/useLogFilters";
import {
  LogTimeRange,
  LOG_TIME_RANGE_OPTIONS,
  getTimeRangeOption,
  LogExportFormat,
} from "../../utils/logExportAndTime";
import { HistoryInput } from "../Common/HistoryInput";

/** Borderless when idle; colour only when something is on. Shared by both log toolbars. */
export const logToolbarButtonClass = (active = false) =>
  `px-1.5 py-1 rounded text-[11px] flex items-center space-x-1 whitespace-nowrap transition-colors cursor-pointer ${
    active
      ? "bg-cyan-950/80 text-cyan-300 font-medium"
      : "text-slate-400 hover:text-slate-200 hover:bg-slate-800"
  }`;

const MENU_CLASS =
  "absolute right-0 bg-slate-900 border border-slate-700 rounded-lg shadow-2xl z-50 py-1 text-xs text-slate-200";
const MENU_HEADING_CLASS =
  "px-2.5 py-1 text-[10px] font-semibold uppercase tracking-wider text-slate-400";
const MENU_ITEM_CLASS =
  "w-full text-left px-2.5 py-1.5 flex items-center space-x-2 hover:bg-slate-800 transition-colors cursor-pointer disabled:opacity-40 disabled:pointer-events-none";

interface LogToolbarExtrasProps {
  // Filter rules & presets
  ruleCount: number;
  activeContext?: string;
  activeNamespace?: string;
  workloadName?: string;
  workloadKind?: string;
  activePresetName?: string | null;
  onApplyPreset: (preset: LogFilterPreset) => void;
  onOpenFilterModal: () => void;

  // Time Range
  timeRange: LogTimeRange;
  onSelectTimeRange: (range: LogTimeRange) => void;
  disableTimeRange?: boolean;

  // Jump to Timestamp
  onJumpToTimestamp: (rawInput: string) => void;

  // Follow
  following: boolean;
  /** Previous or terminated logs get no new lines, so the button only jumps to the end */
  ended?: boolean;
  onStopFollowing: () => void;
  onJumpToBottom: () => void;

  // Display
  showTimestamps: boolean;
  onToggleTimestamps: () => void;
  wrapLines: boolean;
  onToggleWrapLines: () => void;
  showPrefixes: boolean;
  onTogglePrefixes: () => void;

  // Actions
  visibleLineCount: number;
  onExportLogs: (format: LogExportFormat) => void;
  onCopyLogs: () => void;
  onClearLogs: () => void;
  onPopout?: () => void;
}

export const LogToolbarExtras: React.FC<LogToolbarExtrasProps> = ({
  ruleCount,
  activeContext,
  activeNamespace,
  workloadName,
  workloadKind,
  activePresetName,
  onApplyPreset,
  onOpenFilterModal,
  timeRange,
  onSelectTimeRange,
  disableTimeRange = false,
  onJumpToTimestamp,
  following,
  ended = false,
  onStopFollowing,
  onJumpToBottom,
  showTimestamps,
  onToggleTimestamps,
  wrapLines,
  onToggleWrapLines,
  showPrefixes,
  onTogglePrefixes,
  visibleLineCount,
  onExportLogs,
  onCopyLogs,
  onClearLogs,
  onPopout,
}) => {
  const { presets } = useLogFilterPresets();
  const [openMenu, setOpenMenu] = useState<"filter" | "time" | "more" | null>(null);
  const [openUp, setOpenUp] = useState(false);
  const [jumpInput, setJumpInput] = useState("");
  const containerRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    const handleOutside = (e: MouseEvent) => {
      if (containerRef.current && !containerRef.current.contains(e.target as Node)) {
        setOpenMenu(null);
      }
    };
    const handleEscape = (e: KeyboardEvent) => {
      if (e.key === "Escape") setOpenMenu(null);
    };
    document.addEventListener("mousedown", handleOutside);
    document.addEventListener("keydown", handleEscape);
    return () => {
      document.removeEventListener("mousedown", handleOutside);
      document.removeEventListener("keydown", handleEscape);
    };
  }, []);

  const workloadKey = useMemo(
    () => deriveWorkloadKey(workloadName || "", workloadKind),
    [workloadName, workloadKind]
  );

  const sortedPresets = useMemo(() => {
    return [...presets].sort((a, b) => {
      const sb = scorePresetRelevance(b, activeContext, activeNamespace, workloadKey);
      const sa = scorePresetRelevance(a, activeContext, activeNamespace, workloadKey);
      if (sb !== sa) return sb - sa;
      return b.updatedAt - a.updatedAt;
    });
  }, [presets, activeContext, activeNamespace, workloadKey]);

  const toggleMenu = (e: React.MouseEvent, menu: "filter" | "time" | "more") => {
    // The drawer sits at the bottom of the window, where a menu opening downward is cut off
    setOpenUp(e.currentTarget.getBoundingClientRect().top > window.innerHeight / 2);
    setOpenMenu((m) => (m === menu ? null : menu));
  };
  const menuClass = `${MENU_CLASS} ${openUp ? "bottom-full mb-1" : "top-full mt-1"}`;
  const runAndClose = (action: () => void) => {
    setOpenMenu(null);
    action();
  };

  const hasPresets = presets.length > 0;
  const isFollowing = following && !ended;
  const displayOptions = [
    { label: "Timestamps", checked: showTimestamps, onToggle: onToggleTimestamps },
    { label: "Wrap lines", checked: wrapLines, onToggle: onToggleWrapLines },
    { label: "Pod prefixes", checked: showPrefixes, onToggle: onTogglePrefixes },
  ];

  const handleJumpSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    if (!jumpInput.trim()) return;
    onJumpToTimestamp(jumpInput.trim());
    setOpenMenu(null);
  };

  return (
    <div ref={containerRef} className="flex items-center space-x-1 flex-shrink-0">
      {/* 1. Filter rules & saved presets */}
      <div className="relative">
        <button
          type="button"
          onClick={(e) => (hasPresets ? toggleMenu(e, "filter") : runAndClose(onOpenFilterModal))}
          aria-haspopup={hasPresets ? "true" : "dialog"}
          aria-expanded={hasPresets ? openMenu === "filter" : undefined}
          title="Filter rules, highlights & saved presets"
          className={logToolbarButtonClass(ruleCount > 0)}
        >
          <SlidersHorizontal className="w-3.5 h-3.5" />
          <span className="max-w-[90px] truncate">{activePresetName || "Filter"}</span>
          {ruleCount > 0 && (
            <span className="px-1 min-w-[14px] h-3.5 rounded-full bg-cyan-500 text-slate-950 text-[9px] font-bold flex items-center justify-center">
              {ruleCount}
            </span>
          )}
          {hasPresets && <ChevronDown className="w-2.5 h-2.5 opacity-70" />}
        </button>

        {openMenu === "filter" && hasPresets && (
          <div className={`${menuClass} w-64`}>
            <div className={MENU_HEADING_CLASS}>Saved Presets ({sortedPresets.length})</div>
            <div className="max-h-56 overflow-y-auto py-0.5">
              {sortedPresets.map((preset) => {
                const isCurrent = activePresetName === preset.name;
                return (
                  <button
                    key={preset.id}
                    type="button"
                    onClick={() => {
                      onApplyPreset(preset);
                      setOpenMenu(null);
                    }}
                    className={`w-full text-left px-2.5 py-1.5 hover:bg-slate-800 flex items-center justify-between gap-2 transition-colors cursor-pointer ${
                      isCurrent ? "bg-emerald-950/40 text-emerald-200" : "text-slate-200"
                    }`}
                  >
                    <div className="min-w-0 flex-1">
                      <div className="font-medium truncate">{preset.name}</div>
                      <div className="text-[10px] text-slate-400 flex items-center space-x-1.5 mt-0.5">
                        <span className="inline-flex items-center space-x-0.5">
                          {preset.scope === "workload" ? (
                            <Box className="w-2.5 h-2.5 text-cyan-400" />
                          ) : preset.scope === "workspace" ? (
                            <Layers className="w-2.5 h-2.5 text-violet-400" />
                          ) : (
                            <Globe className="w-2.5 h-2.5 text-slate-400" />
                          )}
                          <span>{preset.scope}</span>
                        </span>
                        <span>•</span>
                        <span>
                          {preset.filterRules.length}F / {preset.highlightRules.length}H
                        </span>
                      </div>
                    </div>
                    {isCurrent && <Check className="w-3.5 h-3.5 text-emerald-400 flex-shrink-0" />}
                  </button>
                );
              })}
            </div>
            <button
              type="button"
              onClick={() => runAndClose(onOpenFilterModal)}
              className={`${MENU_ITEM_CLASS} border-t border-slate-800 mt-1`}
            >
              <SlidersHorizontal className="w-3.5 h-3.5 text-slate-400" />
              <span>Edit rules…</span>
            </button>
          </div>
        )}
      </div>

      {/* 2. Time range & jump to time */}
      <div className="relative">
        <button
          type="button"
          onClick={(e) => toggleMenu(e, "time")}
          aria-haspopup="true"
          aria-expanded={openMenu === "time"}
          title="Time range & jump to time"
          className={logToolbarButtonClass(!disableTimeRange && timeRange !== "default")}
        >
          <History className="w-3.5 h-3.5" />
          <span>{disableTimeRange ? "Jump" : getTimeRangeOption(timeRange).shortLabel}</span>
          <ChevronDown className="w-2.5 h-2.5 opacity-70" />
        </button>

        {openMenu === "time" && (
          <div className={`${menuClass} w-72`}>
            {!disableTimeRange && (
              <>
                <div className={MENU_HEADING_CLASS}>Time Range</div>
                {LOG_TIME_RANGE_OPTIONS.map((opt) => {
                  const isSelected = timeRange === opt.id;
                  return (
                    <button
                      key={opt.id}
                      type="button"
                      title={opt.description}
                      onClick={() => runAndClose(() => onSelectTimeRange(opt.id))}
                      className={`${MENU_ITEM_CLASS} justify-between ${
                        isSelected ? "bg-cyan-950/50 text-cyan-300 font-medium" : ""
                      }`}
                    >
                      <span>{opt.label}</span>
                      {isSelected && <Check className="w-3.5 h-3.5 text-cyan-400 flex-shrink-0" />}
                    </button>
                  );
                })}
                <div className="border-t border-slate-800 my-1" />
              </>
            )}
            <div className={MENU_HEADING_CLASS}>Jump to Time</div>
            <div className="px-2.5 pt-1 pb-1.5 space-y-2">
              <form onSubmit={handleJumpSubmit} className="flex items-center space-x-1.5">
                <div className="flex-1 min-w-0">
                  <HistoryInput
                    historyKey="log-jump-timestamp"
                    value={jumpInput}
                    onChange={setJumpInput}
                    onCommit={(val) => {
                      onJumpToTimestamp(val);
                      setOpenMenu(null);
                    }}
                    aria-label="Jump to time"
                    placeholder="14:32:05, -5m, or ISO..."
                    className="w-full bg-slate-950 border border-slate-700 focus:border-cyan-500 rounded px-2.5 py-1 text-xs font-mono text-slate-100 placeholder-slate-500 focus:outline-none"
                  />
                </div>
                <button
                  type="submit"
                  disabled={!jumpInput.trim()}
                  className="px-2.5 py-1 rounded bg-cyan-600 hover:bg-cyan-500 disabled:opacity-40 text-white text-xs font-medium cursor-pointer flex-shrink-0"
                >
                  Go
                </button>
              </form>
              <div className="flex items-center justify-between text-[10px] text-slate-500">
                <span>Quick jump:</span>
                <div className="flex items-center space-x-1">
                  {["-1m", "-5m", "-15m", "-1h"].map((rel) => (
                    <button
                      key={rel}
                      type="button"
                      onClick={() => {
                        setJumpInput(rel);
                        onJumpToTimestamp(rel);
                        setOpenMenu(null);
                      }}
                      className="px-1.5 py-0.5 rounded bg-slate-950 hover:bg-slate-800 border border-slate-800 text-slate-300 font-mono cursor-pointer"
                    >
                      {rel}
                    </button>
                  ))}
                </div>
              </div>
            </div>
          </div>
        )}
      </div>

      {/* 3. Follow */}
      <button
        type="button"
        onClick={isFollowing ? onStopFollowing : onJumpToBottom}
        aria-pressed={ended ? undefined : isFollowing}
        title={
          ended
            ? "Jump to the last line"
            : isFollowing
            ? "Following new lines. Click to stop"
            : "Jump to the latest line and follow new ones"
        }
        className={logToolbarButtonClass(isFollowing)}
      >
        <ArrowDownCircle className="w-3.5 h-3.5" />
        <span>{ended ? "Bottom" : "Follow"}</span>
      </button>

      {/* 4. Display options & actions */}
      <div className="relative">
        <button
          type="button"
          onClick={(e) => toggleMenu(e, "more")}
          aria-haspopup="true"
          aria-expanded={openMenu === "more"}
          aria-label="More log options"
          title="Display options, copy, export & clear"
          className={logToolbarButtonClass()}
        >
          <MoreHorizontal className="w-3.5 h-3.5" />
        </button>

        {openMenu === "more" && (
          <div className={`${menuClass} w-52`}>
            <div className={MENU_HEADING_CLASS}>Display</div>
            {displayOptions.map(({ label, checked, onToggle }) => (
              <label key={label} className={MENU_ITEM_CLASS}>
                <input
                  type="checkbox"
                  checked={checked}
                  onChange={onToggle}
                  className="accent-cyan-500 cursor-pointer"
                />
                <span>{label}</span>
              </label>
            ))}
            <div className="border-t border-slate-800 my-1" />
            <button
              type="button"
              disabled={visibleLineCount === 0}
              onClick={() => runAndClose(onCopyLogs)}
              className={MENU_ITEM_CLASS}
            >
              <Copy className="w-3.5 h-3.5 text-slate-400" />
              <span>Copy {visibleLineCount.toLocaleString()} lines</span>
            </button>
            <div className="px-2.5 py-1 flex items-center space-x-2">
              <Download className="w-3.5 h-3.5 text-slate-400" />
              <span className="flex-1">Export</span>
              {(["log", "json", "txt"] as LogExportFormat[]).map((fmt) => (
                <button
                  key={fmt}
                  type="button"
                  disabled={visibleLineCount === 0}
                  onClick={() => runAndClose(() => onExportLogs(fmt))}
                  title={`Export visible lines as .${fmt}`}
                  className="px-1 py-0.5 rounded font-mono text-[10px] text-slate-300 hover:bg-slate-800 hover:text-cyan-300 disabled:opacity-40 disabled:pointer-events-none cursor-pointer"
                >
                  .{fmt}
                </button>
              ))}
            </div>
            {onPopout && (
              <button
                type="button"
                onClick={() => runAndClose(onPopout)}
                className={MENU_ITEM_CLASS}
              >
                <ExternalLink className="w-3.5 h-3.5 text-slate-400" />
                <span>Open in new window</span>
              </button>
            )}
            <div className="border-t border-slate-800 my-1" />
            <button
              type="button"
              onClick={() => runAndClose(onClearLogs)}
              className={`${MENU_ITEM_CLASS} hover:text-rose-400`}
            >
              <Trash2 className="w-3.5 h-3.5 text-slate-400" />
              <span>Clear logs</span>
            </button>
          </div>
        )}
      </div>
    </div>
  );
};
