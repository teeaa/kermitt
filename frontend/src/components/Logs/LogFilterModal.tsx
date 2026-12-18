import React, { useState, useMemo } from "react";
import {
  X,
  Plus,
  Trash2,
  Edit2,
  Check,
  ShieldCheck,
  ShieldAlert,
  SlidersHorizontal,
  Highlighter,
  Bookmark,
  Save,
  Sparkles,
  Globe,
  Layers,
  Box,
  AlertCircle,
} from "lucide-react";
import {
  LogFilterRule,
  LogHighlightRule,
  LogFilterPreset,
  HighlightColor,
  PresetScope,
  HIGHLIGHT_COLORS,
  QUICK_HIGHLIGHT_TEMPLATES,
  STARTER_FILTER_BUNDLES,
  getHighlightColorConfig,
  validateRegexPattern,
  useLogFilterPresets,
  scorePresetRelevance,
  deriveWorkloadKey,
} from "../../hooks/useLogFilters";
import { HistoryInput } from "../Common/HistoryInput";

interface LogFilterModalProps {
  isOpen: boolean;
  onClose: () => void;
  rules: LogFilterRule[];
  onAddRule: (type: "include" | "exclude", pattern: string, isRegex?: boolean) => void;
  onUpdateRule: (id: string, updates: Partial<LogFilterRule>) => void;
  onToggleRule: (id: string) => void;
  onDeleteRule: (id: string) => void;
  onClearRules: () => void;
  highlightRules: LogHighlightRule[];
  onAddHighlightRule: (rule: Omit<LogHighlightRule, "id">) => void;
  onUpdateHighlightRule: (id: string, updates: Partial<LogHighlightRule>) => void;
  onToggleHighlightRule: (id: string) => void;
  onDeleteHighlightRule: (id: string) => void;
  onClearHighlightRules: () => void;
  onApplyPreset: (preset: LogFilterPreset) => void;
  activeContext?: string;
  activeNamespace?: string;
  workloadName?: string;
  workloadKind?: string;
}

export const LogFilterModal: React.FC<LogFilterModalProps> = ({
  isOpen,
  onClose,
  rules,
  onAddRule,
  onUpdateRule,
  onToggleRule,
  onDeleteRule,
  onClearRules,
  highlightRules,
  onAddHighlightRule,
  onUpdateHighlightRule,
  onToggleHighlightRule,
  onDeleteHighlightRule,
  onClearHighlightRules,
  onApplyPreset,
  activeContext,
  activeNamespace,
  workloadName,
  workloadKind,
}) => {
  const [activeTab, setActiveTab] = useState<"filters" | "highlights" | "presets">("filters");

  // Filter rule form state
  const [newType, setNewType] = useState<"include" | "exclude">("exclude");
  const [newPattern, setNewPattern] = useState("");
  const [newIsRegex, setNewIsRegex] = useState(false);
  const [editingId, setEditingId] = useState<string | null>(null);
  const [editPattern, setEditPattern] = useState("");
  const [editType, setEditType] = useState<"include" | "exclude">("include");
  const [editIsRegex, setEditIsRegex] = useState(false);

  // Highlight rule form state
  const [hlName, setHlName] = useState("");
  const [hlPattern, setHlPattern] = useState("");
  const [hlIsRegex, setHlIsRegex] = useState(true);
  const [hlColor, setHlColor] = useState<HighlightColor>("cyan");

  // Saved presets state
  const { presets, savePreset, deletePreset } = useLogFilterPresets();
  const [presetName, setPresetName] = useState("");
  const [presetScope, setPresetScope] = useState<PresetScope>("workload");
  const [savedNotice, setSavedNotice] = useState<string | null>(null);

  const workloadKey = useMemo(
    () => deriveWorkloadKey(workloadName || "", workloadKind),
    [workloadName, workloadKind]
  );

  const sortedPresets = useMemo(() => {
    return [...presets].sort((a, b) => {
      const scoreB = scorePresetRelevance(b, activeContext, activeNamespace, workloadKey);
      const scoreA = scorePresetRelevance(a, activeContext, activeNamespace, workloadKey);
      if (scoreB !== scoreA) return scoreB - scoreA;
      return b.updatedAt - a.updatedAt;
    });
  }, [presets, activeContext, activeNamespace, workloadKey]);

  const filterRegexError = useMemo(
    () => (newIsRegex ? validateRegexPattern(newPattern) : null),
    [newIsRegex, newPattern]
  );

  const highlightRegexError = useMemo(
    () => (hlIsRegex ? validateRegexPattern(hlPattern) : null),
    [hlIsRegex, hlPattern]
  );

  if (!isOpen) return null;

  const handleAddSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    if (!newPattern.trim() || filterRegexError) return;
    onAddRule(newType, newPattern.trim(), newIsRegex);
    setNewPattern("");
  };

  const handleStartEdit = (rule: LogFilterRule) => {
    setEditingId(rule.id);
    setEditPattern(rule.pattern);
    setEditType(rule.type);
    setEditIsRegex(Boolean(rule.isRegex));
  };

  const handleSaveEdit = (id: string) => {
    if (!editPattern.trim()) return;
    if (editIsRegex && validateRegexPattern(editPattern)) return;
    onUpdateRule(id, {
      pattern: editPattern.trim(),
      type: editType,
      isRegex: editIsRegex,
    });
    setEditingId(null);
  };

  const handleAddHighlightSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    if (!hlPattern.trim() || highlightRegexError) return;
    onAddHighlightRule({
      name: hlName.trim() || undefined,
      pattern: hlPattern.trim(),
      isRegex: hlIsRegex,
      color: hlColor,
      active: true,
    });
    setHlName("");
    setHlPattern("");
  };

  const handleSaveCurrentAsPreset = (e: React.FormEvent) => {
    e.preventDefault();
    const trimmed = presetName.trim();
    if (!trimmed) return;
    if (rules.length === 0 && highlightRules.length === 0) return;

    savePreset({
      name: trimmed,
      scope: presetScope,
      context: presetScope !== "global" ? activeContext : undefined,
      namespace: presetScope !== "global" ? activeNamespace : undefined,
      workloadKey: presetScope === "workload" ? workloadKey : undefined,
      filterRules: rules.map((r) => ({ ...r })),
      highlightRules: highlightRules.map((h) => ({ ...h })),
    });
    setPresetName("");
    setSavedNotice(`Saved preset "${trimmed}"`);
    setTimeout(() => setSavedNotice(null), 2500);
  };

  const handleApplyStarterBundle = (bundle: (typeof STARTER_FILTER_BUNDLES)[number]) => {
    bundle.filterRules.forEach((r) => {
      onAddRule(r.type, r.pattern, r.isRegex);
    });
  };

  return (
    <div
      className="fixed inset-0 z-50 bg-black/75 backdrop-blur-xs flex items-center justify-center p-4 animate-in fade-in duration-150"
      onClick={onClose}
    >
      <div
        className="bg-slate-900 border border-slate-700 rounded-xl shadow-2xl w-full max-w-2xl overflow-hidden flex flex-col max-h-[85vh]"
        onClick={(e) => e.stopPropagation()}
      >
        {/* Header */}
        <div className="px-5 py-3.5 border-b border-slate-800 flex items-center justify-between flex-shrink-0">
          <div className="flex items-center space-x-2">
            <SlidersHorizontal className="w-4 h-4 text-cyan-400" />
            <h2 className="text-sm font-semibold text-slate-100">
              Log Filters, Highlights & Presets
            </h2>
          </div>
          <button
            type="button"
            onClick={onClose}
            className="text-slate-400 hover:text-slate-200 p-1 rounded-md transition-colors cursor-pointer"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        {/* Navigation Tabs */}
        <div className="flex items-center px-5 border-b border-slate-800 bg-slate-950/50 text-xs flex-shrink-0">
          <button
            type="button"
            onClick={() => setActiveTab("filters")}
            className={`py-2.5 px-3 border-b-2 font-medium flex items-center space-x-1.5 transition-colors cursor-pointer ${
              activeTab === "filters"
                ? "border-cyan-400 text-cyan-300"
                : "border-transparent text-slate-400 hover:text-slate-200"
            }`}
          >
            <SlidersHorizontal className="w-3.5 h-3.5" />
            <span>Filter Rules ({rules.length})</span>
          </button>
          <button
            type="button"
            onClick={() => setActiveTab("highlights")}
            className={`py-2.5 px-3 border-b-2 font-medium flex items-center space-x-1.5 transition-colors cursor-pointer ${
              activeTab === "highlights"
                ? "border-amber-400 text-amber-300"
                : "border-transparent text-slate-400 hover:text-slate-200"
            }`}
          >
            <Highlighter className="w-3.5 h-3.5" />
            <span>Capture Highlights ({highlightRules.length})</span>
          </button>
          <button
            type="button"
            onClick={() => setActiveTab("presets")}
            className={`py-2.5 px-3 border-b-2 font-medium flex items-center space-x-1.5 transition-colors cursor-pointer ${
              activeTab === "presets"
                ? "border-emerald-400 text-emerald-300"
                : "border-transparent text-slate-400 hover:text-slate-200"
            }`}
          >
            <Bookmark className="w-3.5 h-3.5" />
            <span>Saved Presets ({presets.length})</span>
          </button>
        </div>

        {/* Content */}
        <div className="p-5 space-y-4 overflow-y-auto flex-1">
          {activeTab === "filters" && (
            <>
              {/* Add Rule Form */}
              <form
                onSubmit={handleAddSubmit}
                className="space-y-3 bg-slate-950 p-3.5 rounded-lg border border-slate-800"
              >
                <div className="text-xs font-medium text-slate-300 flex items-center justify-between">
                  <span>Add Filter Rule</span>
                  <span className="text-[10px] text-slate-500 font-normal">
                    Excludes drop lines • Includes retain lines • Supports regex
                  </span>
                </div>

                <div className="flex items-center space-x-2">
                  {/* Type Switcher */}
                  <div className="flex rounded-md p-0.5 bg-slate-900 border border-slate-700 text-xs flex-shrink-0">
                    <button
                      type="button"
                      onClick={() => setNewType("exclude")}
                      className={`px-2 py-1 rounded font-medium transition-colors flex items-center space-x-1 cursor-pointer ${
                        newType === "exclude"
                          ? "bg-rose-950 text-rose-300 border border-rose-800 shadow-xs"
                          : "text-slate-400 hover:text-slate-200"
                      }`}
                    >
                      <ShieldAlert className="w-3 h-3" />
                      <span>Exclude</span>
                    </button>
                    <button
                      type="button"
                      onClick={() => setNewType("include")}
                      className={`px-2 py-1 rounded font-medium transition-colors flex items-center space-x-1 cursor-pointer ${
                        newType === "include"
                          ? "bg-emerald-950 text-emerald-300 border border-emerald-800 shadow-xs"
                          : "text-slate-400 hover:text-slate-200"
                      }`}
                    >
                      <ShieldCheck className="w-3 h-3" />
                      <span>Include</span>
                    </button>
                  </div>

                  {/* Pattern Input */}
                  <div className="flex-1 min-w-0">
                    <HistoryInput
                      historyKey="log-filter-pattern"
                      placeholder={
                        newIsRegex
                          ? "e.g. /(?:healthz|readyz)|grpc.*keepalive"
                          : newType === "exclude"
                          ? "e.g. GET /healthz or kube-probe"
                          : "e.g. ERROR or exception"
                      }
                      value={newPattern}
                      onChange={setNewPattern}
                      className="w-full bg-slate-900 border border-slate-700 focus:border-cyan-500 rounded px-3 py-1 text-xs text-slate-200 placeholder-slate-500 focus:outline-none font-mono transition-colors"
                    />
                  </div>

                  {/* Regex Toggle */}
                  <button
                    type="button"
                    onClick={() => setNewIsRegex((p) => !p)}
                    title="Toggle regular expression matching"
                    className={`px-2 py-1 rounded border font-mono text-[11px] flex-shrink-0 transition-colors cursor-pointer ${
                      newIsRegex
                        ? "bg-violet-950 border-violet-600 text-violet-300 font-semibold"
                        : "bg-slate-900 border-slate-700 text-slate-400 hover:text-slate-200"
                    }`}
                  >
                    .*
                  </button>

                  <button
                    type="submit"
                    disabled={!newPattern.trim() || Boolean(filterRegexError)}
                    className="px-3 py-1 bg-cyan-600 hover:bg-cyan-500 disabled:opacity-40 disabled:pointer-events-none text-white rounded text-xs font-medium flex items-center space-x-1 transition-colors flex-shrink-0 cursor-pointer"
                  >
                    <Plus className="w-3.5 h-3.5" />
                    <span>Add</span>
                  </button>
                </div>

                {filterRegexError && (
                  <div className="text-[11px] text-rose-400 flex items-center space-x-1">
                    <AlertCircle className="w-3 h-3 flex-shrink-0" />
                    <span>{filterRegexError}</span>
                  </div>
                )}
              </form>

              {/* Quick Rule Presets */}
              <div>
                <div className="text-[11px] font-semibold text-slate-400 uppercase tracking-wider mb-1.5">
                  Quick Filter Starters
                </div>
                <div className="flex flex-wrap gap-1.5">
                  {STARTER_FILTER_BUNDLES.map((bundle) => (
                    <button
                      key={bundle.name}
                      type="button"
                      onClick={() => handleApplyStarterBundle(bundle)}
                      title={bundle.description}
                      className="px-2.5 py-1 rounded bg-cyan-950/40 hover:bg-cyan-900/60 text-[11px] text-cyan-200 border border-cyan-800/70 transition-colors flex items-center space-x-1 cursor-pointer"
                    >
                      <Sparkles className="w-3 h-3 text-cyan-400" />
                      <span>{bundle.name}</span>
                    </button>
                  ))}
                  <button
                    type="button"
                    onClick={() => onAddRule("exclude", "GET /healthz", false)}
                    className="px-2 py-1 rounded bg-slate-950 hover:bg-slate-800 text-[11px] text-slate-300 border border-slate-800 hover:border-slate-700 transition-colors cursor-pointer"
                  >
                    Exclude <code className="text-rose-400 font-mono">/healthz</code>
                  </button>
                  <button
                    type="button"
                    onClick={() => onAddRule("exclude", "kube-probe", false)}
                    className="px-2 py-1 rounded bg-slate-950 hover:bg-slate-800 text-[11px] text-slate-300 border border-slate-800 hover:border-slate-700 transition-colors cursor-pointer"
                  >
                    Exclude <code className="text-rose-400 font-mono">kube-probe</code>
                  </button>
                  <button
                    type="button"
                    onClick={() => onAddRule("include", "ERROR", false)}
                    className="px-2 py-1 rounded bg-slate-950 hover:bg-slate-800 text-[11px] text-slate-300 border border-slate-800 hover:border-slate-700 transition-colors cursor-pointer"
                  >
                    Only <code className="text-emerald-400 font-mono">ERROR</code>
                  </button>
                  <button
                    type="button"
                    onClick={() => onAddRule("include", "WARN", false)}
                    className="px-2 py-1 rounded bg-slate-950 hover:bg-slate-800 text-[11px] text-slate-300 border border-slate-800 hover:border-slate-700 transition-colors cursor-pointer"
                  >
                    Only <code className="text-emerald-400 font-mono">WARN</code>
                  </button>
                </div>
              </div>

              {/* Active Rules List */}
              <div>
                <div className="flex items-center justify-between mb-2">
                  <div className="text-[11px] font-semibold text-slate-400 uppercase tracking-wider">
                    Active Filter Rules ({rules.length})
                  </div>
                  {rules.length > 0 && (
                    <button
                      type="button"
                      onClick={onClearRules}
                      className="text-[11px] text-slate-500 hover:text-rose-400 transition-colors cursor-pointer"
                    >
                      Clear all rules
                    </button>
                  )}
                </div>

                {rules.length === 0 ? (
                  <div className="p-5 text-center text-slate-500 text-xs border border-dashed border-slate-800 rounded-lg">
                    No active filter rules. Add an include or exclude rule above to filter the log stream.
                  </div>
                ) : (
                  <div className="space-y-1.5">
                    {rules.map((rule) => {
                      const isEditing = editingId === rule.id;

                      if (isEditing) {
                        return (
                          <div
                            key={rule.id}
                            className="p-2 bg-slate-950 border border-cyan-500 rounded-lg flex items-center space-x-2"
                          >
                            <select
                              value={editType}
                              onChange={(e) =>
                                setEditType(e.target.value as "include" | "exclude")
                              }
                              className="bg-slate-900 border border-slate-700 text-xs text-slate-200 rounded px-2 py-1 focus:outline-none"
                            >
                              <option value="exclude">Exclude</option>
                              <option value="include">Include</option>
                            </select>
                            <input
                              type="text"
                              value={editPattern}
                              onChange={(e) => setEditPattern(e.target.value)}
                              autoCorrect="off"
                              autoCapitalize="off"
                              spellCheck={false}
                              className="flex-1 bg-slate-900 border border-slate-700 rounded px-2 py-1 text-xs font-mono text-slate-100 focus:outline-none"
                              autoFocus
                            />
                            <button
                              type="button"
                              onClick={() => setEditIsRegex((p) => !p)}
                              title="Toggle regex"
                              className={`px-1.5 py-1 rounded border font-mono text-[10px] ${
                                editIsRegex
                                  ? "bg-violet-950 border-violet-600 text-violet-300"
                                  : "bg-slate-900 border-slate-700 text-slate-400"
                              }`}
                            >
                              .*
                            </button>
                            <button
                              type="button"
                              onClick={() => handleSaveEdit(rule.id)}
                              className="p-1 bg-cyan-600 hover:bg-cyan-500 text-white rounded cursor-pointer"
                            >
                              <Check className="w-3.5 h-3.5" />
                            </button>
                            <button
                              type="button"
                              onClick={() => setEditingId(null)}
                              className="p-1 text-slate-400 hover:text-slate-200 cursor-pointer"
                            >
                              <X className="w-3.5 h-3.5" />
                            </button>
                          </div>
                        );
                      }

                      return (
                        <div
                          key={rule.id}
                          className={`p-2 rounded-lg border flex items-center justify-between transition-colors ${
                            rule.active
                              ? "bg-slate-950 border-slate-800"
                              : "bg-slate-950/40 border-slate-900 opacity-60"
                          }`}
                        >
                          <div className="flex items-center space-x-2 min-w-0 pr-2">
                            <input
                              type="checkbox"
                              checked={rule.active}
                              onChange={() => onToggleRule(rule.id)}
                              className="rounded border-slate-700 text-cyan-500 focus:ring-0 focus:ring-offset-0 bg-slate-900 cursor-pointer"
                            />

                            <span
                              className={`text-[10px] font-semibold px-1.5 py-0.5 rounded border uppercase tracking-wider flex-shrink-0 ${
                                rule.type === "include"
                                  ? "bg-emerald-950/80 text-emerald-400 border-emerald-800/80"
                                  : "bg-rose-950/80 text-rose-400 border-rose-800/80"
                              }`}
                            >
                              {rule.type}
                            </span>

                            {rule.isRegex && (
                              <span className="text-[10px] font-mono px-1 py-0.2 rounded bg-violet-950/80 text-violet-300 border border-violet-800/80 flex-shrink-0">
                                regex
                              </span>
                            )}

                            <span className="text-xs font-mono text-slate-200 truncate" title={rule.pattern}>
                              {rule.isRegex ? `/${rule.pattern}/i` : `"${rule.pattern}"`}
                            </span>
                          </div>

                          <div className="flex items-center space-x-1 flex-shrink-0">
                            <button
                              type="button"
                              onClick={() => handleStartEdit(rule)}
                              title="Edit rule"
                              className="p-1 text-slate-400 hover:text-slate-200 rounded hover:bg-slate-800 transition-colors cursor-pointer"
                            >
                              <Edit2 className="w-3.5 h-3.5" />
                            </button>
                            <button
                              type="button"
                              onClick={() => onDeleteRule(rule.id)}
                              title="Delete rule"
                              className="p-1 text-slate-400 hover:text-rose-400 rounded hover:bg-slate-800 transition-colors cursor-pointer"
                            >
                              <Trash2 className="w-3.5 h-3.5" />
                            </button>
                          </div>
                        </div>
                      );
                    })}
                  </div>
                )}
              </div>
            </>
          )}

          {activeTab === "highlights" && (
            <>
              {/* Add Capture Highlight Form */}
              <form
                onSubmit={handleAddHighlightSubmit}
                className="space-y-3 bg-slate-950 p-3.5 rounded-lg border border-slate-800"
              >
                <div className="text-xs font-medium text-slate-300 flex items-center justify-between">
                  <span>Add Color-Coded Capture Highlight</span>
                  <span className="text-[10px] text-slate-500 font-normal">
                    Highlights matches in-place without hiding surrounding lines • Supports (capture groups)
                  </span>
                </div>

                <div className="grid grid-cols-1 sm:grid-cols-3 gap-2">
                  <HistoryInput
                    historyKey="log-highlight-label"
                    placeholder="Label (e.g. Request ID)"
                    value={hlName}
                    onChange={setHlName}
                    className="w-full bg-slate-900 border border-slate-700 focus:border-cyan-500 rounded px-2.5 py-1 text-xs text-slate-200 placeholder-slate-500 focus:outline-none"
                  />
                  <div className="sm:col-span-2 flex items-center space-x-1.5">
                    <div className="flex-1 min-w-0">
                      <HistoryInput
                        historyKey="log-highlight-pattern"
                        placeholder={
                          hlIsRegex
                            ? String.raw`Regex e.g. req_id=([a-z0-9-]+) or \d+ms`
                            : "Literal text to highlight..."
                        }
                        value={hlPattern}
                        onChange={setHlPattern}
                        className="w-full bg-slate-900 border border-slate-700 focus:border-cyan-500 rounded px-2.5 py-1 text-xs text-slate-200 placeholder-slate-500 focus:outline-none font-mono"
                      />
                    </div>
                    <button
                      type="button"
                      onClick={() => setHlIsRegex((p) => !p)}
                      title="Toggle regular expression capture matching"
                      className={`px-2 py-1 rounded border font-mono text-[11px] flex-shrink-0 cursor-pointer ${
                        hlIsRegex
                          ? "bg-violet-950 border-violet-600 text-violet-300 font-semibold"
                          : "bg-slate-900 border-slate-700 text-slate-400 hover:text-slate-200"
                      }`}
                    >
                      .*
                    </button>
                  </div>
                </div>

                <div className="flex items-center justify-between gap-2">
                  {/* Color Swatch Selector */}
                  <div className="flex items-center space-x-1.5">
                    <span className="text-[11px] text-slate-400 mr-1">Color:</span>
                    {HIGHLIGHT_COLORS.map((c) => (
                      <button
                        key={c.id}
                        type="button"
                        onClick={() => setHlColor(c.id)}
                        title={c.label}
                        className={`w-5 h-5 rounded-full flex items-center justify-center transition-transform cursor-pointer ${
                          c.swatchClass
                        } ${
                          hlColor === c.id
                            ? "ring-2 ring-white scale-110"
                            : "opacity-60 hover:opacity-100"
                        }`}
                      >
                        {hlColor === c.id && <Check className="w-3 h-3 text-slate-950 stroke-[3]" />}
                      </button>
                    ))}
                  </div>

                  <button
                    type="submit"
                    disabled={!hlPattern.trim() || Boolean(highlightRegexError)}
                    className="px-3 py-1 bg-amber-600 hover:bg-amber-500 disabled:opacity-40 disabled:pointer-events-none text-white rounded text-xs font-medium flex items-center space-x-1 transition-colors cursor-pointer"
                  >
                    <Plus className="w-3.5 h-3.5" />
                    <span>Add Highlight</span>
                  </button>
                </div>

                {highlightRegexError && (
                  <div className="text-[11px] text-rose-400 flex items-center space-x-1">
                    <AlertCircle className="w-3 h-3 flex-shrink-0" />
                    <span>{highlightRegexError}</span>
                  </div>
                )}
              </form>

              {/* Quick Highlight Templates */}
              <div>
                <div className="text-[11px] font-semibold text-slate-400 uppercase tracking-wider mb-1.5">
                  Quick Capture Templates
                </div>
                <div className="flex flex-wrap gap-1.5">
                  {QUICK_HIGHLIGHT_TEMPLATES.map((tpl) => {
                    const colorCfg = getHighlightColorConfig(tpl.color);
                    return (
                      <button
                        key={tpl.name}
                        type="button"
                        onClick={() =>
                          onAddHighlightRule({
                            name: tpl.name,
                            pattern: tpl.pattern,
                            isRegex: tpl.isRegex,
                            color: tpl.color,
                            active: true,
                          })
                        }
                        className={`px-2 py-1 rounded text-[11px] border transition-colors flex items-center space-x-1.5 cursor-pointer hover:brightness-125 ${colorCfg.badgeClass}`}
                      >
                        <span className={`w-2 h-2 rounded-full ${colorCfg.swatchClass}`} />
                        <span>+ {tpl.name}</span>
                      </button>
                    );
                  })}
                </div>
              </div>

              {/* Active Highlight Rules */}
              <div>
                <div className="flex items-center justify-between mb-2">
                  <div className="text-[11px] font-semibold text-slate-400 uppercase tracking-wider">
                    Configured Highlights ({highlightRules.length})
                  </div>
                  {highlightRules.length > 0 && (
                    <button
                      type="button"
                      onClick={onClearHighlightRules}
                      className="text-[11px] text-slate-500 hover:text-rose-400 transition-colors cursor-pointer"
                    >
                      Clear all highlights
                    </button>
                  )}
                </div>

                {highlightRules.length === 0 ? (
                  <div className="p-5 text-center text-slate-500 text-xs border border-dashed border-slate-800 rounded-lg">
                    No highlight rules active. Add a quick template above (UUID, Request ID, Latency) or create a custom regex capture rule.
                  </div>
                ) : (
                  <div className="space-y-1.5">
                    {highlightRules.map((rule) => {
                      const cfg = getHighlightColorConfig(rule.color);
                      return (
                        <div
                          key={rule.id}
                          className={`p-2 rounded-lg border flex items-center justify-between transition-colors ${
                            rule.active
                              ? "bg-slate-950 border-slate-800"
                              : "bg-slate-950/40 border-slate-900 opacity-60"
                          }`}
                        >
                          <div className="flex items-center space-x-2 min-w-0 pr-2">
                            <input
                              type="checkbox"
                              checked={rule.active}
                              onChange={() => onToggleHighlightRule(rule.id)}
                              className="rounded border-slate-700 text-amber-500 focus:ring-0 bg-slate-900 cursor-pointer"
                            />
                            <span
                              className={`text-[10px] font-semibold px-1.5 py-0.5 rounded border flex items-center space-x-1 flex-shrink-0 ${cfg.badgeClass}`}
                            >
                              <span className={`w-1.5 h-1.5 rounded-full ${cfg.swatchClass}`} />
                              <span>{rule.name || cfg.label}</span>
                            </span>
                            <span
                              className="text-xs font-mono text-slate-300 truncate"
                              title={rule.pattern}
                            >
                              {rule.isRegex ? `/${rule.pattern}/` : `"${rule.pattern}"`}
                            </span>
                          </div>

                          <div className="flex items-center space-x-1 flex-shrink-0">
                            {/* Quick color cycle */}
                            <select
                              value={rule.color}
                              onChange={(e) =>
                                onUpdateHighlightRule(rule.id, {
                                  color: e.target.value as HighlightColor,
                                })
                              }
                              className="bg-slate-900 border border-slate-700 rounded px-1.5 py-0.5 text-[10px] text-slate-300 focus:outline-none cursor-pointer"
                            >
                              {HIGHLIGHT_COLORS.map((c) => (
                                <option key={c.id} value={c.id}>
                                  {c.label}
                                </option>
                              ))}
                            </select>
                            <button
                              type="button"
                              onClick={() => onDeleteHighlightRule(rule.id)}
                              title="Delete highlight rule"
                              className="p-1 text-slate-400 hover:text-rose-400 rounded hover:bg-slate-800 transition-colors cursor-pointer"
                            >
                              <Trash2 className="w-3.5 h-3.5" />
                            </button>
                          </div>
                        </div>
                      );
                    })}
                  </div>
                )}
              </div>
            </>
          )}

          {activeTab === "presets" && (
            <>
              {/* Save Current Rules as Named Preset */}
              <form
                onSubmit={handleSaveCurrentAsPreset}
                className="space-y-3 bg-slate-950 p-3.5 rounded-lg border border-slate-800"
              >
                <div className="flex items-center justify-between text-xs">
                  <span className="font-medium text-slate-200">
                    Save Current Rules as Preset
                  </span>
                  <span className="text-[10px] text-slate-400 font-mono">
                    {rules.length} filter{rules.length === 1 ? "" : "s"} • {highlightRules.length} highlight{highlightRules.length === 1 ? "" : "s"}
                  </span>
                </div>

                <div className="flex items-center space-x-2">
                  <div className="flex-1 min-w-0">
                    <HistoryInput
                      historyKey="log-preset-name"
                      placeholder='e.g. "Hide healthchecks + gRPC keepalives"'
                      value={presetName}
                      onChange={setPresetName}
                      className="w-full bg-slate-900 border border-slate-700 focus:border-emerald-500 rounded px-3 py-1.5 text-xs text-slate-200 placeholder-slate-500 focus:outline-none"
                    />
                  </div>
                  <select
                    value={presetScope}
                    onChange={(e) => setPresetScope(e.target.value as PresetScope)}
                    className="bg-slate-900 border border-slate-700 rounded px-2 py-1.5 text-xs text-slate-200 focus:outline-none cursor-pointer"
                  >
                    <option value="workload">This Workload ({workloadKey || "current"})</option>
                    <option value="workspace">
                      This Workspace ({activeNamespace || "all"})
                    </option>
                    <option value="global">All Workspaces (Global)</option>
                  </select>
                  <button
                    type="submit"
                    disabled={!presetName.trim() || (rules.length === 0 && highlightRules.length === 0)}
                    className="px-3 py-1.5 bg-emerald-600 hover:bg-emerald-500 disabled:opacity-40 disabled:pointer-events-none text-white rounded text-xs font-medium flex items-center space-x-1 transition-colors flex-shrink-0 cursor-pointer"
                  >
                    <Save className="w-3.5 h-3.5" />
                    <span>Save</span>
                  </button>
                </div>

                {savedNotice && (
                  <div className="text-[11px] text-emerald-400 flex items-center space-x-1">
                    <Check className="w-3 h-3" />
                    <span>{savedNotice}</span>
                  </div>
                )}
              </form>

              {/* Saved Presets List */}
              <div>
                <div className="text-[11px] font-semibold text-slate-400 uppercase tracking-wider mb-2">
                  Saved Presets ({sortedPresets.length})
                </div>

                {sortedPresets.length === 0 ? (
                  <div className="p-6 text-center text-slate-500 text-xs border border-dashed border-slate-800 rounded-lg">
                    No saved presets yet. Configure filter or highlight rules in the other tabs, then save them above for one-click reuse per workspace or workload.
                  </div>
                ) : (
                  <div className="space-y-2">
                    {sortedPresets.map((preset) => {
                      const relevance = scorePresetRelevance(
                        preset,
                        activeContext,
                        activeNamespace,
                        workloadKey
                      );
                      return (
                        <div
                          key={preset.id}
                          className={`p-3 rounded-lg border flex items-center justify-between gap-3 transition-colors ${
                            relevance >= 2
                              ? "bg-slate-950 border-emerald-800/50"
                              : "bg-slate-950/70 border-slate-800"
                          }`}
                        >
                          <div className="min-w-0 flex-1">
                            <div className="flex items-center space-x-2">
                              <span className="text-xs font-semibold text-slate-100 truncate">
                                {preset.name}
                              </span>
                              <span
                                className={`inline-flex items-center space-x-1 text-[10px] px-1.5 py-0.2 rounded border ${
                                  preset.scope === "workload"
                                    ? "bg-cyan-950/70 text-cyan-300 border-cyan-800/70"
                                    : preset.scope === "workspace"
                                    ? "bg-violet-950/70 text-violet-300 border-violet-800/70"
                                    : "bg-slate-800 text-slate-300 border-slate-700"
                                }`}
                              >
                                {preset.scope === "workload" ? (
                                  <Box className="w-2.5 h-2.5" />
                                ) : preset.scope === "workspace" ? (
                                  <Layers className="w-2.5 h-2.5" />
                                ) : (
                                  <Globe className="w-2.5 h-2.5" />
                                )}
                                <span>
                                  {preset.scope === "workload"
                                    ? preset.workloadKey || "workload"
                                    : preset.scope === "workspace"
                                    ? `${preset.context ? preset.context + "/" : ""}${preset.namespace || "all"}`
                                    : "Global"}
                                </span>
                              </span>
                            </div>
                            <div className="text-[11px] text-slate-400 mt-1 font-mono truncate">
                              {preset.filterRules.length} filter{preset.filterRules.length === 1 ? "" : "s"}
                              {" • "}
                              {preset.highlightRules.length} highlight{preset.highlightRules.length === 1 ? "" : "s"}
                            </div>
                          </div>

                          <div className="flex items-center space-x-1.5 flex-shrink-0">
                            <button
                              type="button"
                              onClick={() => {
                                onApplyPreset(preset);
                                onClose();
                              }}
                              className="px-2.5 py-1 rounded bg-cyan-950 hover:bg-cyan-900 border border-cyan-700 text-cyan-200 text-[11px] font-medium transition-colors cursor-pointer"
                            >
                              Apply
                            </button>
                            <button
                              type="button"
                              onClick={() => deletePreset(preset.id)}
                              title="Delete preset"
                              className="p-1.5 text-slate-400 hover:text-rose-400 rounded hover:bg-slate-800 transition-colors cursor-pointer"
                            >
                              <Trash2 className="w-3.5 h-3.5" />
                            </button>
                          </div>
                        </div>
                      );
                    })}
                  </div>
                )}
              </div>
            </>
          )}
        </div>

        {/* Quick Save Bar + Footer */}
        <div className="px-5 py-3 border-t border-slate-800 bg-slate-950/60 flex items-center justify-between gap-3 flex-shrink-0">
          <div className="text-[11px] text-slate-500">
            {activeTab !== "presets" && (rules.length > 0 || highlightRules.length > 0) ? (
              <button
                type="button"
                onClick={() => setActiveTab("presets")}
                className="text-emerald-400 hover:text-emerald-300 flex items-center space-x-1 cursor-pointer"
              >
                <Bookmark className="w-3 h-3" />
                <span>Save current {rules.length} filter(s) & {highlightRules.length} highlight(s) as preset →</span>
              </button>
            ) : (
              <span>Filters drop/retain lines; highlights emphasize matches in context.</span>
            )}
          </div>
          <button
            type="button"
            onClick={onClose}
            className="px-4 py-1.5 rounded-md text-xs font-medium bg-slate-800 hover:bg-slate-700 text-slate-200 transition-colors cursor-pointer"
          >
            Done
          </button>
        </div>
      </div>
    </div>
  );
};
