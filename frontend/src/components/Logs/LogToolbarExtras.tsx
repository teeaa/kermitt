import React, { useState, useMemo } from "react";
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
import { useDismissableMenu } from "../../hooks/useDismissableMenu";
import { HistoryInput } from "../Common/HistoryInput";

/** Borderless when idle; colour only when something is on. Shared by both log toolbars. */
export const logToolbarButtonClass = (active = false) =>
  `btn btn-sm btn-quiet ${active ? "!bg-cyan-950 !text-cyan-300" : ""}`;

const MENU_CLASS =
  "absolute right-0 bg-slate-900 border border-slate-700 rounded-lg shadow-2xl z-50 p-1 text-xs text-slate-200";
const MENU_HEADING_CLASS = "px-2 py-1.5 text-[11px] text-slate-400";
const MENU_ITEM_CLASS =
  "w-full min-h-7 text-left px-2 py-1 rounded-md flex items-center gap-2.5 hover:bg-slate-800 cursor-pointer disabled:opacity-50 disabled:pointer-events-none focus-visible:-outline-offset-2 [&>svg]:w-4 [&>svg]:h-4 [&>svg]:flex-shrink-0 [&>svg]:text-slate-400";

const count = (n: number, word: string) => `${n} ${word}${n === 1 ? "" : "s"}`;

/** What is in a preset, for example "3 filters, 1 highlight" */
export const presetSummary = (preset: Pick<LogFilterPreset, "filterRules" | "highlightRules">) =>
  [
    preset.filterRules.length > 0 && count(preset.filterRules.length, "filter"),
    preset.highlightRules.length > 0 && count(preset.highlightRules.length, "highlight"),
  ]
    .filter(Boolean)
    .join(", ") || "Empty";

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
  const containerRef = useDismissableMenu(openMenu !== null, () => setOpenMenu(null));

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
    { label: "Pod names", checked: showPrefixes, onToggle: onTogglePrefixes },
  ];

  const handleJumpSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    if (!jumpInput.trim()) return;
    onJumpToTimestamp(jumpInput.trim());
    setOpenMenu(null);
  };

  return (
    <div ref={containerRef} className="flex items-center gap-0.5 flex-shrink-0">
      {/* 1. Filter rules & saved presets */}
      <div className="relative">
        <button
          type="button"
          onClick={(e) => (hasPresets ? toggleMenu(e, "filter") : runAndClose(onOpenFilterModal))}
          aria-haspopup={hasPresets ? undefined : "dialog"}
          aria-expanded={hasPresets ? openMenu === "filter" : undefined}
          title="Filters and highlights"
          className={logToolbarButtonClass(ruleCount > 0)}
        >
          <SlidersHorizontal />
          <span className="max-w-32 truncate">{activePresetName || "Filter"}</span>
          {ruleCount > 0 && <span className="tabular-nums">({ruleCount})</span>}
          {hasPresets && <ChevronDown aria-hidden />}
        </button>

        {openMenu === "filter" && hasPresets && (
          <div role="group" aria-label="Presets" className={`${menuClass} w-64`}>
            <div className={MENU_HEADING_CLASS}>Presets</div>
            <div className="max-h-56 overflow-y-auto">
              {sortedPresets.map((preset) => {
                const isCurrent = activePresetName === preset.name;
                return (
                  <button
                    key={preset.id}
                    type="button"
                    aria-pressed={isCurrent}
                    onClick={() => runAndClose(() => onApplyPreset(preset))}
                    className={`${MENU_ITEM_CLASS} justify-between`}
                  >
                    <span className="min-w-0">
                      <span className="block truncate">{preset.name}</span>
                      <span className="block text-[11px] text-slate-400">{presetSummary(preset)}</span>
                    </span>
                    {isCurrent && <Check aria-hidden />}
                  </button>
                );
              })}
            </div>
            <div className="border-t border-slate-800 my-1" />
            <button type="button" onClick={() => runAndClose(onOpenFilterModal)} className={MENU_ITEM_CLASS}>
              <SlidersHorizontal />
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
          aria-expanded={openMenu === "time"}
          title="Time range"
          className={logToolbarButtonClass(!disableTimeRange && timeRange !== "default")}
        >
          <History />
          <span>{disableTimeRange ? "Jump" : getTimeRangeOption(timeRange).shortLabel}</span>
          <ChevronDown aria-hidden />
        </button>

        {openMenu === "time" && (
          <div role="group" aria-label="Time" className={`${menuClass} w-72`}>
            {!disableTimeRange && (
              <>
                <div className={MENU_HEADING_CLASS}>Time range</div>
                {LOG_TIME_RANGE_OPTIONS.map((opt) => {
                  const isSelected = timeRange === opt.id;
                  return (
                    <button
                      key={opt.id}
                      type="button"
                      title={opt.description}
                      onClick={() => runAndClose(() => onSelectTimeRange(opt.id))}
                      aria-pressed={isSelected}
                      className={`${MENU_ITEM_CLASS} justify-between`}
                    >
                      <span>{opt.label}</span>
                      {isSelected && <Check aria-hidden />}
                    </button>
                  );
                })}
                <div className="border-t border-slate-800 my-1" />
              </>
            )}
            <div className={MENU_HEADING_CLASS}>Jump to time</div>
            <div className="px-2 pb-2 space-y-2">
              <form onSubmit={handleJumpSubmit} className="flex items-center gap-2">
                <HistoryInput
                  historyKey="log-jump-timestamp"
                  value={jumpInput}
                  onChange={setJumpInput}
                  onCommit={(val) => {
                    onJumpToTimestamp(val);
                    setOpenMenu(null);
                  }}
                  aria-label="Jump to time"
                  placeholder="14:32:05 or -5m"
                  containerClassName="flex-1 min-w-0"
                  className="field"
                />
                <button type="submit" disabled={!jumpInput.trim()} className="btn">
                  Jump
                </button>
              </form>
              <div className="flex gap-1">
                {["-1m", "-5m", "-15m", "-1h"].map((rel) => (
                  <button
                    key={rel}
                    type="button"
                    onClick={() => runAndClose(() => onJumpToTimestamp(rel))}
                    className="btn btn-sm flex-1"
                  >
                    {rel}
                  </button>
                ))}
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
        <ArrowDownCircle />
        <span>{ended ? "Bottom" : "Follow"}</span>
      </button>

      {/* 4. Display options & actions */}
      <div className="relative">
        <button
          type="button"
          onClick={(e) => toggleMenu(e, "more")}
          aria-expanded={openMenu === "more"}
          aria-label="More log options"
          title="Display options, copy, export and clear"
          className="icon-btn icon-btn-sm"
        >
          <MoreHorizontal />
        </button>

        {openMenu === "more" && (
          <div role="group" aria-label="More log options" className={`${menuClass} w-56`}>
            <div className={MENU_HEADING_CLASS}>Display</div>
            {displayOptions.map(({ label, checked, onToggle }) => (
              <label key={label} className={MENU_ITEM_CLASS}>
                <input
                  type="checkbox"
                  checked={checked}
                  onChange={onToggle}
                  className="w-4 h-4"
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
              <Copy />
              <span>Copy {visibleLineCount.toLocaleString()} lines</span>
            </button>
            <div className="pl-2 h-7 flex items-center gap-2.5 [&>svg]:w-4 [&>svg]:h-4 [&>svg]:text-slate-400">
              <Download />
              <span className="flex-1">Export</span>
              {(["log", "json", "txt"] as LogExportFormat[]).map((fmt) => (
                <button
                  key={fmt}
                  type="button"
                  disabled={visibleLineCount === 0}
                  onClick={() => runAndClose(() => onExportLogs(fmt))}
                  title={`Export the visible lines as .${fmt}`}
                  className="btn btn-sm btn-quiet !px-1.5"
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
                <ExternalLink />
                <span>Open in new window</span>
              </button>
            )}
            <div className="border-t border-slate-800 my-1" />
            <button
              type="button"
              onClick={() => runAndClose(onClearLogs)}
              className={MENU_ITEM_CLASS}
            >
              <Trash2 />
              <span>Clear logs</span>
            </button>
          </div>
        )}
      </div>
    </div>
  );
};
