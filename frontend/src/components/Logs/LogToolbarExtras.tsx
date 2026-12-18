import React, { useState, useRef, useEffect, useMemo } from "react";
import {
  Bookmark,
  ChevronDown,
  Download,
  History,
  LocateFixed,
  Check,
  Box,
  Layers,
  Globe,
  SlidersHorizontal,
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

interface LogToolbarExtrasProps {
  // Presets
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

  // Export
  visibleLineCount: number;
  onExportLogs: (format: LogExportFormat) => void;
}

export const LogToolbarExtras: React.FC<LogToolbarExtrasProps> = ({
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
  visibleLineCount,
  onExportLogs,
}) => {
  const { presets } = useLogFilterPresets();
  const [openMenu, setOpenMenu] = useState<"presets" | "timeRange" | "jump" | "export" | null>(
    null
  );
  const [jumpInput, setJumpInput] = useState("");
  const containerRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    const handleOutside = (e: MouseEvent) => {
      if (containerRef.current && !containerRef.current.contains(e.target as Node)) {
        setOpenMenu(null);
      }
    };
    document.addEventListener("mousedown", handleOutside);
    return () => document.removeEventListener("mousedown", handleOutside);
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

  const activeTimeRangeOpt = getTimeRangeOption(timeRange);

  const handleJumpSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    if (!jumpInput.trim()) return;
    onJumpToTimestamp(jumpInput.trim());
    setOpenMenu(null);
  };

  return (
    <div ref={containerRef} className="flex items-center space-x-1.5 flex-shrink-0">
      {/* 1. Saved Presets Quick Picker */}
      <div className="relative">
        <button
          type="button"
          onClick={() => setOpenMenu((m) => (m === "presets" ? null : "presets"))}
          title="Saved filter & highlight presets"
          className={`px-2 py-0.5 rounded text-xs transition-colors border flex items-center space-x-1 cursor-pointer ${
            activePresetName
              ? "bg-emerald-950/70 border-emerald-700/80 text-emerald-300 font-medium"
              : "bg-slate-950 border-slate-800 text-slate-400 hover:text-slate-200 hover:bg-slate-800"
          }`}
        >
          <Bookmark className="w-3 h-3" />
          <span className="hidden lg:inline text-[10px] max-w-[90px] truncate">
            {activePresetName || "Presets"}
          </span>
          <ChevronDown className="w-2.5 h-2.5 opacity-70" />
        </button>

        {openMenu === "presets" && (
          <div className="absolute right-0 top-full mt-1 w-64 bg-slate-900 border border-slate-700 rounded-lg shadow-2xl z-50 py-1 text-xs">
            <div className="px-2.5 py-1 text-[10px] font-semibold uppercase tracking-wider text-slate-400 border-b border-slate-800 flex items-center justify-between">
              <span>Saved Presets ({sortedPresets.length})</span>
              <button
                type="button"
                onClick={() => {
                  setOpenMenu(null);
                  onOpenFilterModal();
                }}
                className="text-cyan-400 hover:text-cyan-300 normal-case font-medium cursor-pointer"
              >
                Manage
              </button>
            </div>
            {sortedPresets.length === 0 ? (
              <div className="px-3 py-3 text-[11px] text-slate-500 text-center">
                No saved presets yet.
                <button
                  type="button"
                  onClick={() => {
                    setOpenMenu(null);
                    onOpenFilterModal();
                  }}
                  className="block mx-auto mt-1.5 text-cyan-400 hover:underline cursor-pointer"
                >
                  Create a filter or highlight preset
                </button>
              </div>
            ) : (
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
            )}
          </div>
        )}
      </div>

      {/* 2. Quick Time-Range Selector (Last 5m / 15m / 1h / Since restart) */}
      <div className="relative">
        <button
          type="button"
          disabled={disableTimeRange}
          onClick={() => setOpenMenu((m) => (m === "timeRange" ? null : "timeRange"))}
          title={
            disableTimeRange
              ? "Time range unavailable for previous logs"
              : `Time range: ${activeTimeRangeOpt.label}`
          }
          className={`px-2 py-0.5 rounded text-xs transition-colors border flex items-center space-x-1 ${
            disableTimeRange
              ? "bg-slate-950/60 border-slate-800/60 text-slate-600 cursor-not-allowed opacity-50"
              : timeRange !== "default"
              ? "bg-cyan-950/80 border-cyan-700 text-cyan-300 font-medium cursor-pointer"
              : "bg-slate-950 border-slate-800 text-slate-400 hover:text-slate-200 hover:bg-slate-800 cursor-pointer"
          }`}
        >
          <History className="w-3 h-3" />
          <span className="text-[10px] font-mono whitespace-nowrap">
            {activeTimeRangeOpt.shortLabel}
          </span>
          <ChevronDown className="w-2.5 h-2.5 opacity-70" />
        </button>

        {openMenu === "timeRange" && !disableTimeRange && (
          <div className="absolute right-0 top-full mt-1 w-52 bg-slate-900 border border-slate-700 rounded-lg shadow-2xl z-50 py-1 text-xs">
            <div className="px-2.5 py-1 text-[10px] font-semibold uppercase tracking-wider text-slate-400 border-b border-slate-800">
              Time Range
            </div>
            {LOG_TIME_RANGE_OPTIONS.map((opt) => {
              const isSelected = timeRange === opt.id;
              return (
                <button
                  key={opt.id}
                  type="button"
                  onClick={() => {
                    onSelectTimeRange(opt.id);
                    setOpenMenu(null);
                  }}
                  className={`w-full text-left px-2.5 py-1.5 hover:bg-slate-800 flex items-center justify-between transition-colors cursor-pointer ${
                    isSelected ? "bg-cyan-950/50 text-cyan-300 font-medium" : "text-slate-200"
                  }`}
                >
                  <div>
                    <div>{opt.label}</div>
                    <div className="text-[10px] text-slate-500">{opt.description}</div>
                  </div>
                  {isSelected && <Check className="w-3.5 h-3.5 text-cyan-400 flex-shrink-0" />}
                </button>
              );
            })}
          </div>
        )}
      </div>

      {/* 3. Jump-to-Timestamp Popover */}
      <div className="relative">
        <button
          type="button"
          onClick={() => setOpenMenu((m) => (m === "jump" ? null : "jump"))}
          title="Jump to timestamp (e.g. 14:32:05, -5m, or ISO timestamp)"
          className={`px-2 py-0.5 rounded text-xs transition-colors border flex items-center space-x-1 cursor-pointer ${
            openMenu === "jump"
              ? "bg-cyan-950/80 border-cyan-600 text-cyan-300"
              : "bg-slate-950 border-slate-800 text-slate-400 hover:text-slate-200 hover:bg-slate-800"
          }`}
        >
          <LocateFixed className="w-3 h-3" />
          <span className="hidden xl:inline text-[10px]">Jump</span>
        </button>

        {openMenu === "jump" && (
          <div className="absolute right-0 top-full mt-1 w-72 bg-slate-900 border border-slate-700 rounded-lg shadow-2xl z-50 p-3 text-xs space-y-2">
            <div className="text-[10px] font-semibold uppercase tracking-wider text-slate-400">
              Jump to Timestamp
            </div>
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
                  placeholder="14:32:05, -5m, or ISO..."
                  autoFocus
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
        )}
      </div>

      {/* 4. Export Filtered / Multiplexed Logs (.log / .json / .txt) */}
      <div className="relative">
        <button
          type="button"
          disabled={visibleLineCount === 0}
          onClick={() => setOpenMenu((m) => (m === "export" ? null : "export"))}
          title={
            visibleLineCount === 0
              ? "No log lines to export"
              : `Export ${visibleLineCount} filtered log lines (.log / .json / .txt)`
          }
          className="p-1 rounded bg-slate-950 border border-slate-800 text-slate-400 hover:text-cyan-300 hover:bg-slate-800 disabled:opacity-40 disabled:pointer-events-none transition-colors cursor-pointer"
        >
          <Download className="w-3.5 h-3.5" />
        </button>

        {openMenu === "export" && visibleLineCount > 0 && (
          <div className="absolute right-0 top-full mt-1 w-48 bg-slate-900 border border-slate-700 rounded-lg shadow-2xl z-50 py-1 text-xs">
            <div className="px-2.5 py-1 text-[10px] font-semibold uppercase tracking-wider text-slate-400 border-b border-slate-800">
              Export {visibleLineCount.toLocaleString()} lines
            </div>
            {(
              [
                { fmt: "log", label: "Export as .log", desc: "Raw log stream with prefixes" },
                { fmt: "json", label: "Export as .json", desc: "Structured JSON array" },
                { fmt: "txt", label: "Export as .txt", desc: "Plain text view" },
              ] as Array<{ fmt: LogExportFormat; label: string; desc: string }>
            ).map((item) => (
              <button
                key={item.fmt}
                type="button"
                onClick={() => {
                  setOpenMenu(null);
                  onExportLogs(item.fmt);
                }}
                className="w-full text-left px-2.5 py-1.5 hover:bg-slate-800 text-slate-200 transition-colors cursor-pointer"
              >
                <div className="font-medium">{item.label}</div>
                <div className="text-[10px] text-slate-500">{item.desc}</div>
              </button>
            ))}
          </div>
        )}
      </div>
    </div>
  );
};
