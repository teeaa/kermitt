import React, { useState, useMemo, useId } from "react";
import { Check, Pencil, Plus, Trash2, X } from "lucide-react";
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
import { Modal } from "../Common/Modal";
import { TabPanel, Tabs } from "../Common/Tabs";
import { SegmentedFilter } from "../Common/ViewToolbar";
import { presetSummary } from "./LogToolbarExtras";

interface LogFilterModalProps {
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

type RuleType = LogFilterRule["type"];

const TYPE_LABELS: Record<RuleType, string> = { exclude: "Hide", include: "Show only" };

const QUICK_FILTERS: [RuleType, string][] = [
  ["exclude", "GET /healthz"],
  ["exclude", "kube-probe"],
  ["include", "ERROR"],
  ["include", "WARN"],
];

const RegexToggle: React.FC<{ checked: boolean; onChange: (checked: boolean) => void }> = ({ checked, onChange }) => (
  <label className="flex items-center gap-2 whitespace-nowrap cursor-pointer">
    <input type="checkbox" checked={checked} onChange={(e) => onChange(e.target.checked)} className="w-4 h-4" />
    Regex
  </label>
);

const RuleError: React.FC<{ message: string | null }> = ({ message }) =>
  message && (
    <p role="alert" className="text-rose-400">
      {message}
    </p>
  );

/** The rules in use, or what to do when there are none */
const RuleList: React.FC<{ title: string; empty: string; count: number; onClear?: () => void; children: React.ReactNode }> = ({
  title,
  empty,
  count,
  onClear,
  children,
}) => (
  <section aria-label={title}>
    <div className="flex items-center justify-between min-h-[26px] mb-1">
      <h3 className="font-semibold text-slate-100">{title}</h3>
      {onClear && count > 0 && (
        <button type="button" onClick={onClear} className="btn btn-sm btn-quiet">
          Delete all
        </button>
      )}
    </div>
    {count === 0 ? (
      <p className="text-slate-400">{empty}</p>
    ) : (
      <ul className="divide-y divide-slate-800 border-y border-slate-800">{children}</ul>
    )}
  </section>
);

export const LogFilterModal: React.FC<LogFilterModalProps> = ({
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
  const colorGroup = useId();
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

  const canSavePreset = rules.length > 0 || highlightRules.length > 0;

  return (
    <Modal
      title="Filters and highlights"
      onClose={onClose}
      className="h-[80vh]"
      toolbar={
        <Tabs
          label="Filters and highlights"
          className="px-5"
          tabs={[
            { value: "filters", label: `Filters (${rules.length})` },
            { value: "highlights", label: `Highlights (${highlightRules.length})` },
            { value: "presets", label: `Presets (${presets.length})` },
          ]}
          value={activeTab}
          onChange={setActiveTab}
        />
      }
      footer={
        <>
          {activeTab !== "presets" && canSavePreset && (
            <button type="button" onClick={() => setActiveTab("presets")} className="btn btn-quiet mr-auto">
              Save as preset…
            </button>
          )}
          <button type="button" onClick={onClose} className="btn">
            Close
          </button>
        </>
      }
    >
      {activeTab === "filters" && (
        <TabPanel label="Filters" className="space-y-6">
          <form onSubmit={handleAddSubmit} className="space-y-2">
            <label htmlFor="filter-pattern" className="block font-medium">
              Lines with this text
            </label>
            <div className="flex items-center gap-3">
              <SegmentedFilter
                label="What to do with the lines"
                options={[
                  { value: "exclude", label: TYPE_LABELS.exclude },
                  { value: "include", label: TYPE_LABELS.include },
                ]}
                value={newType}
                onChange={setNewType}
              />
              <HistoryInput
                id="filter-pattern"
                historyKey="log-filter-pattern"
                placeholder={newIsRegex ? "/(?:healthz|readyz)" : newType === "exclude" ? "GET /healthz" : "ERROR"}
                value={newPattern}
                onChange={setNewPattern}
                containerClassName="flex-1 min-w-0"
                className="field font-mono"
              />
              <RegexToggle checked={newIsRegex} onChange={setNewIsRegex} />
              <button type="submit" disabled={!newPattern.trim() || Boolean(filterRegexError)} className="btn btn-primary">
                Add filter
              </button>
            </div>
            <RuleError message={filterRegexError} />
            <div role="group" aria-label="Common filters" className="flex flex-wrap gap-1 pt-1">
              {STARTER_FILTER_BUNDLES.map((bundle) => (
                <button
                  key={bundle.name}
                  type="button"
                  onClick={() => handleApplyStarterBundle(bundle)}
                  title={bundle.description}
                  className="btn btn-sm !font-normal"
                >
                  <Plus />
                  {bundle.name}
                </button>
              ))}
              {QUICK_FILTERS.map(([type, pattern]) => (
                <button
                  key={pattern}
                  type="button"
                  onClick={() => onAddRule(type, pattern, false)}
                  className="btn btn-sm !font-normal"
                >
                  <Plus />
                  {TYPE_LABELS[type]} <span className="font-mono">{pattern}</span>
                </button>
              ))}
            </div>
          </form>

          <RuleList
            title="Filters in use"
            empty="Every line is shown. Add a filter to hide the ones you don't need."
            count={rules.length}
            onClear={onClearRules}
          >
            {rules.map((rule) =>
              editingId === rule.id ? (
                <li key={rule.id}>
                  <form
                    onSubmit={(e) => {
                      e.preventDefault();
                      handleSaveEdit(rule.id);
                    }}
                    className="py-1.5 space-y-1"
                  >
                    <div className="flex items-center gap-2">
                      <select
                        aria-label="What to do with the lines"
                        value={editType}
                        onChange={(e) => setEditType(e.target.value as RuleType)}
                        className="field !w-28"
                      >
                        <option value="exclude">{TYPE_LABELS.exclude}</option>
                        <option value="include">{TYPE_LABELS.include}</option>
                      </select>
                      <input
                        type="text"
                        aria-label="Text"
                        value={editPattern}
                        onChange={(e) => setEditPattern(e.target.value)}
                        onKeyDown={(e) => {
                          if (e.key !== "Escape") return;
                          // Leaves the dialog open
                          e.preventDefault();
                          setEditingId(null);
                        }}
                        autoCorrect="off"
                        autoCapitalize="off"
                        spellCheck={false}
                        className="field font-mono flex-1 min-w-0"
                        autoFocus
                      />
                      <RegexToggle checked={editIsRegex} onChange={setEditIsRegex} />
                      <button type="submit" aria-label="Save filter" title="Save filter" className="icon-btn">
                        <Check />
                      </button>
                      <button
                        type="button"
                        onClick={() => setEditingId(null)}
                        aria-label="Cancel"
                        title="Cancel"
                        className="icon-btn"
                      >
                        <X />
                      </button>
                    </div>
                    <RuleError message={editIsRegex ? validateRegexPattern(editPattern) : null} />
                  </form>
                </li>
              ) : (
                <li key={rule.id} className="py-1 flex items-center gap-2">
                  <label className="flex items-center gap-3 flex-1 min-w-0 cursor-pointer">
                    <input
                      type="checkbox"
                      checked={rule.active}
                      onChange={() => onToggleRule(rule.id)}
                      className="w-4 h-4 flex-shrink-0"
                    />
                    <span className="w-16 flex-shrink-0 text-slate-400">{TYPE_LABELS[rule.type]}</span>
                    <span className="font-mono truncate" title={rule.pattern}>
                      {rule.pattern}
                    </span>
                    {rule.isRegex && <span className="text-slate-400">regex</span>}
                  </label>
                  <button
                    type="button"
                    onClick={() => handleStartEdit(rule)}
                    aria-label={`Edit filter ${rule.pattern}`}
                    title="Edit filter"
                    className="icon-btn icon-btn-sm"
                  >
                    <Pencil />
                  </button>
                  <button
                    type="button"
                    onClick={() => onDeleteRule(rule.id)}
                    aria-label={`Delete filter ${rule.pattern}`}
                    title="Delete filter"
                    className="icon-btn icon-btn-sm"
                  >
                    <Trash2 />
                  </button>
                </li>
              )
            )}
          </RuleList>
        </TabPanel>
      )}

      {activeTab === "highlights" && (
        <TabPanel label="Highlights" className="space-y-6">
          <form onSubmit={handleAddHighlightSubmit} className="space-y-3">
            <div className="flex items-end gap-3">
              <label className="w-44">
                <span className="block mb-1 font-medium">Name (optional)</span>
                <HistoryInput historyKey="log-highlight-label" value={hlName} onChange={setHlName} className="field" />
              </label>
              <label className="flex-1 min-w-0">
                <span className="block mb-1 font-medium">Text to colour</span>
                <HistoryInput
                  historyKey="log-highlight-pattern"
                  placeholder={hlIsRegex ? String.raw`req_id=([a-z0-9-]+)` : "timeout"}
                  value={hlPattern}
                  onChange={setHlPattern}
                  className="field font-mono"
                />
              </label>
              <span className="h-8 flex items-center">
                <RegexToggle checked={hlIsRegex} onChange={setHlIsRegex} />
              </span>
            </div>
            {hlIsRegex && <p className="text-slate-400">With a group in parentheses, only the group is coloured.</p>}
            <RuleError message={highlightRegexError} />
            <div className="flex items-center justify-between gap-3">
              {/* On the console's background, where the colours keep their look in light mode too */}
              <fieldset className="flex items-center gap-1.5 p-1.5 rounded-full bg-terminal">
                <legend className="sr-only">Colour</legend>
                {HIGHLIGHT_COLORS.map((c) => (
                  <label key={c.id} title={c.label} className="relative w-6 h-6 cursor-pointer">
                    <input
                      type="radio"
                      name={colorGroup}
                      aria-label={c.label}
                      checked={hlColor === c.id}
                      onChange={() => setHlColor(c.id)}
                      className="peer absolute inset-0 opacity-0 cursor-pointer"
                    />
                    <span
                      className={`w-6 h-6 rounded-full flex items-center justify-center peer-focus-visible:ring-2 peer-focus-visible:ring-offset-2 ring-cyan-400 ring-offset-slate-950 ${c.swatchClass}`}
                    >
                      {hlColor === c.id && <Check className="w-4 h-4 text-slate-950" strokeWidth={3} />}
                    </span>
                  </label>
                ))}
              </fieldset>
              <button
                type="submit"
                disabled={!hlPattern.trim() || Boolean(highlightRegexError)}
                className="btn btn-primary"
              >
                Add highlight
              </button>
            </div>
            <div role="group" aria-label="Common highlights" className="flex flex-wrap gap-1 pt-1">
              {QUICK_HIGHLIGHT_TEMPLATES.map((tpl) => (
                <button
                  key={tpl.name}
                  type="button"
                  onClick={() => onAddHighlightRule({ ...tpl, active: true })}
                  className="btn btn-sm !font-normal"
                >
                  <Plus />
                  {tpl.name}
                </button>
              ))}
            </div>
          </form>

          <RuleList
            title="Highlights in use"
            empty="Nothing is highlighted. Add a highlight to colour text in the lines."
            count={highlightRules.length}
            onClear={onClearHighlightRules}
          >
            {highlightRules.map((rule) => (
              <li key={rule.id} className="py-1 flex items-center gap-2">
                <label className="flex items-center gap-3 flex-1 min-w-0 cursor-pointer">
                  <input
                    type="checkbox"
                    checked={rule.active}
                    onChange={() => onToggleHighlightRule(rule.id)}
                    className="w-4 h-4 flex-shrink-0"
                  />
                  <span className="p-1 rounded bg-terminal flex-shrink-0" aria-hidden>
                    <span className={`block w-3 h-3 rounded-full ${getHighlightColorConfig(rule.color).swatchClass}`} />
                  </span>
                  {rule.name && <span className="flex-shrink-0">{rule.name}</span>}
                  <span className="font-mono text-slate-400 truncate" title={rule.pattern}>
                    {rule.pattern}
                  </span>
                  {rule.isRegex && <span className="text-slate-400">regex</span>}
                </label>
                <select
                  aria-label={`Colour of ${rule.name || rule.pattern}`}
                  value={rule.color}
                  onChange={(e) => onUpdateHighlightRule(rule.id, { color: e.target.value as HighlightColor })}
                  className="field !h-[26px] !w-24"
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
                  aria-label={`Delete highlight ${rule.name || rule.pattern}`}
                  title="Delete highlight"
                  className="icon-btn icon-btn-sm"
                >
                  <Trash2 />
                </button>
              </li>
            ))}
          </RuleList>
        </TabPanel>
      )}

      {activeTab === "presets" && (
        <TabPanel label="Presets" className="space-y-6">
          <form onSubmit={handleSaveCurrentAsPreset} className="space-y-2">
            <div className="flex items-end gap-3">
              <label className="flex-1 min-w-0">
                <span className="block mb-1 font-medium">Preset name</span>
                <HistoryInput
                  historyKey="log-preset-name"
                  value={presetName}
                  onChange={setPresetName}
                  className="field"
                />
              </label>
              <label className="w-56">
                <span className="block mb-1 font-medium">Suggest it for</span>
                <select
                  value={presetScope}
                  onChange={(e) => setPresetScope(e.target.value as PresetScope)}
                  className="field"
                >
                  <option value="workload">This workload ({workloadKey || "current"})</option>
                  <option value="workspace">This namespace ({activeNamespace || "all"})</option>
                  <option value="global">All logs</option>
                </select>
              </label>
              <button type="submit" disabled={!presetName.trim() || !canSavePreset} className="btn btn-primary">
                Save preset
              </button>
            </div>
            <p role="status" className="text-slate-400">
              {savedNotice ||
                (canSavePreset
                  ? `Saves ${presetSummary({ filterRules: rules, highlightRules })}.`
                  : "Add a filter or a highlight first, then save it here.")}
            </p>
          </form>

          <RuleList title="Saved presets" empty="There are no presets yet." count={sortedPresets.length}>
            {sortedPresets.map((preset) => (
              <li key={preset.id} className="py-2 flex items-center gap-2">
                <span className="flex-1 min-w-0">
                  <span className="block truncate text-slate-100">{preset.name}</span>
                  <span className="block truncate text-slate-400">
                    {presetSummary(preset)}, for{" "}
                    {preset.scope === "workload"
                      ? preset.workloadKey || "one workload"
                      : preset.scope === "workspace"
                      ? `namespace ${preset.namespace || "all"}${preset.context ? ` in ${preset.context}` : ""}`
                      : "all logs"}
                  </span>
                </span>
                <button
                  type="button"
                  onClick={() => {
                    onApplyPreset(preset);
                    onClose();
                  }}
                  className="btn btn-sm"
                >
                  Apply
                </button>
                <button
                  type="button"
                  onClick={() => deletePreset(preset.id)}
                  aria-label={`Delete preset ${preset.name}`}
                  title="Delete preset"
                  className="icon-btn icon-btn-sm"
                >
                  <Trash2 />
                </button>
              </li>
            ))}
          </RuleList>
        </TabPanel>
      )}
    </Modal>
  );
};
