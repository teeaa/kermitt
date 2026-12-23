import { useState, useCallback, useMemo, useEffect } from "react";
import { LogPayload } from "../services/kubeApi";

export interface LogFilterRule {
  id: string;
  type: "include" | "exclude";
  pattern: string;
  isRegex?: boolean;
  active: boolean;
}

export type HighlightColor =
  | "amber"
  | "cyan"
  | "emerald"
  | "rose"
  | "violet"
  | "sky"
  | "orange"
  | "pink";

export interface HighlightColorConfig {
  id: HighlightColor;
  label: string;
  swatchClass: string;
  markClass: string;
  badgeClass: string;
}

export const HIGHLIGHT_COLORS: HighlightColorConfig[] = [
  {
    id: "cyan",
    label: "Cyan",
    swatchClass: "bg-cyan-400",
    markClass: "bg-cyan-500/25 text-cyan-200 ring-1 ring-cyan-400/40 px-0.5 rounded-xs font-semibold",
    badgeClass: "bg-cyan-950/80 text-cyan-300 border-cyan-700/80",
  },
  {
    id: "amber",
    label: "Amber",
    swatchClass: "bg-amber-400",
    markClass: "bg-amber-500/25 text-amber-200 ring-1 ring-amber-400/40 px-0.5 rounded-xs font-semibold",
    badgeClass: "bg-amber-950/80 text-amber-300 border-amber-700/80",
  },
  {
    id: "violet",
    label: "Violet",
    swatchClass: "bg-violet-400",
    markClass: "bg-violet-500/30 text-violet-200 ring-1 ring-violet-400/40 px-0.5 rounded-xs font-semibold",
    badgeClass: "bg-violet-950/80 text-violet-300 border-violet-700/80",
  },
  {
    id: "emerald",
    label: "Emerald",
    swatchClass: "bg-emerald-400",
    markClass: "bg-emerald-500/25 text-emerald-200 ring-1 ring-emerald-400/40 px-0.5 rounded-xs font-semibold",
    badgeClass: "bg-emerald-950/80 text-emerald-300 border-emerald-700/80",
  },
  {
    id: "rose",
    label: "Rose",
    swatchClass: "bg-rose-400",
    markClass: "bg-rose-500/30 text-rose-200 ring-1 ring-rose-400/40 px-0.5 rounded-xs font-semibold",
    badgeClass: "bg-rose-950/80 text-rose-300 border-rose-700/80",
  },
  {
    id: "orange",
    label: "Orange",
    swatchClass: "bg-orange-400",
    markClass: "bg-orange-500/25 text-orange-200 ring-1 ring-orange-400/40 px-0.5 rounded-xs font-semibold",
    badgeClass: "bg-orange-950/80 text-orange-300 border-orange-700/80",
  },
  {
    id: "pink",
    label: "Pink",
    swatchClass: "bg-pink-400",
    markClass: "bg-pink-500/25 text-pink-200 ring-1 ring-pink-400/40 px-0.5 rounded-xs font-semibold",
    badgeClass: "bg-pink-950/80 text-pink-300 border-pink-700/80",
  },
  {
    id: "sky",
    label: "Sky",
    swatchClass: "bg-sky-400",
    markClass: "bg-sky-500/25 text-sky-200 ring-1 ring-sky-400/40 px-0.5 rounded-xs font-semibold",
    badgeClass: "bg-sky-950/80 text-sky-300 border-sky-700/80",
  },
];

export function getHighlightColorConfig(color: HighlightColor): HighlightColorConfig {
  return HIGHLIGHT_COLORS.find((c) => c.id === color) || HIGHLIGHT_COLORS[0];
}

export interface LogHighlightRule {
  id: string;
  name?: string;
  pattern: string;
  isRegex: boolean;
  caseSensitive?: boolean;
  color: HighlightColor;
  active: boolean;
}

export interface LogRules {
  filterRules: LogFilterRule[];
  highlightRules: LogHighlightRule[];
  /** The preset the rules come from, until one is edited */
  activePresetName?: string | null;
}

/** The rule handlers of LogFilterModal, for rules kept wherever `update` puts them */
export function logRuleHandlers(update: (change: (rules: LogRules) => Partial<LogRules>) => void) {
  const newId = (prefix: string) => `${prefix}-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`;
  const edit = (change: (rules: LogRules) => Partial<LogRules>) =>
    update((rules) => ({ ...change(rules), activePresetName: null }));

  return {
    onAddRule: (type: LogFilterRule["type"], pattern: string, isRegex = false) => {
      const rule = { id: newId("rule"), type, pattern, isRegex, active: true };
      edit((s) => ({ filterRules: [...s.filterRules, rule] }));
    },
    onUpdateRule: (id: string, updates: Partial<LogFilterRule>) =>
      edit((s) => ({ filterRules: s.filterRules.map((r) => (r.id === id ? { ...r, ...updates } : r)) })),
    onToggleRule: (id: string) =>
      update((s) => ({
        filterRules: s.filterRules.map((r) => (r.id === id ? { ...r, active: !r.active } : r)),
      })),
    onDeleteRule: (id: string) => edit((s) => ({ filterRules: s.filterRules.filter((r) => r.id !== id) })),
    onClearRules: () => edit(() => ({ filterRules: [] })),
    onAddHighlightRule: (rule: Omit<LogHighlightRule, "id">) => {
      const added = { ...rule, id: newId("hl") };
      edit((s) => ({ highlightRules: [...s.highlightRules, added] }));
    },
    onUpdateHighlightRule: (id: string, updates: Partial<LogHighlightRule>) =>
      edit((s) => ({
        highlightRules: s.highlightRules.map((r) => (r.id === id ? { ...r, ...updates } : r)),
      })),
    onToggleHighlightRule: (id: string) =>
      update((s) => ({
        highlightRules: s.highlightRules.map((r) => (r.id === id ? { ...r, active: !r.active } : r)),
      })),
    onDeleteHighlightRule: (id: string) =>
      edit((s) => ({ highlightRules: s.highlightRules.filter((r) => r.id !== id) })),
    onClearHighlightRules: () => edit(() => ({ highlightRules: [] })),
  };
}

/** The rules of a preset, copied so that editing them leaves the preset alone */
export function presetRules(preset: LogFilterPreset): LogRules {
  return {
    filterRules: preset.filterRules.map((r) => ({ ...r })),
    highlightRules: preset.highlightRules.map((h) => ({ ...h })),
    activePresetName: preset.name,
  };
}

export interface CompiledHighlightRule {
  id: string;
  name?: string;
  regex: RegExp;
  markClass: string;
}

export type PresetScope = "workload" | "workspace" | "global";

export interface LogFilterPreset {
  id: string;
  name: string;
  scope: PresetScope;
  context?: string;
  namespace?: string;
  workloadKey?: string;
  filterRules: LogFilterRule[];
  highlightRules: LogHighlightRule[];
  updatedAt: number;
}

export const QUICK_HIGHLIGHT_TEMPLATES: Array<{
  name: string;
  pattern: string;
  isRegex: boolean;
  color: HighlightColor;
}> = [
  {
    name: "Request / Trace ID",
    pattern: String.raw`(?:req(?:uest)?[_-]?id|trace[_-]?id|correlation[_-]?id|x-request-id)[=:\s]+"?([A-Za-z0-9._-]{4,})"?`,
    isRegex: true,
    color: "violet",
  },
  {
    name: "UUID",
    pattern: String.raw`\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`,
    isRegex: true,
    color: "cyan",
  },
  {
    name: "Latency (ms/s)",
    pattern: String.raw`\b\d+(?:\.\d+)?\s?(?:ms|µs|us|ns|s)\b`,
    isRegex: true,
    color: "amber",
  },
  {
    name: "HTTP 4xx/5xx",
    pattern: String.raw`\b(?:status[=:\s]+|HTTP/\d\.\d"\s+)([45]\d{2})\b`,
    isRegex: true,
    color: "rose",
  },
  {
    name: "IPv4 Address",
    pattern: String.raw`\b(?:\d{1,3}\.){3}\d{1,3}(?::\d{1,5})?\b`,
    isRegex: true,
    color: "emerald",
  },
];

export const STARTER_FILTER_BUNDLES: Array<{
  name: string;
  description: string;
  filterRules: Omit<LogFilterRule, "id">[];
}> = [
  {
    name: "Hide healthchecks + gRPC keepalives",
    description: "Drops /healthz, /readyz, kube-probe, and gRPC keepalive noise",
    filterRules: [
      { type: "exclude", pattern: String.raw`/(?:healthz|readyz|livez|metrics)\b`, isRegex: true, active: true },
      { type: "exclude", pattern: "kube-probe", isRegex: false, active: true },
      { type: "exclude", pattern: String.raw`grpc.*keepalive|http2.*ping`, isRegex: true, active: true },
    ],
  },
];

const STORAGE_KEY_RULES = "kermitt:log-filter-rules";
const STORAGE_KEY_PRESETS = "kermitt:log-filter-presets";
const PRESETS_UPDATED_EVENT = "kermitt:log-presets-updated";

/**
 * Normalizes a pod or workload name into a stable workload prefix so presets saved on
 * one pod replica (e.g. "api-server-6d8f9b7c4-x9k2p") automatically match new replicas.
 */
export function deriveWorkloadKey(targetName: string, kind?: string): string {
  const clean = (targetName || "").trim();
  if (!clean) return "";
  if (kind && kind !== "Pod") {
    return `${kind.toLowerCase()}:${clean}`;
  }
  // Strip Deployment pod suffix (-<rs-hash>-<pod-hash>)
  const deployMatch = clean.match(/^(.+)-[a-f0-9]{7,10}-[a-z0-9]{5}$/);
  if (deployMatch) return deployMatch[1];
  // Strip DaemonSet/Job random 5-char suffix
  const rsMatch = clean.match(/^(.+)-[a-z0-9]{5}$/);
  if (rsMatch && rsMatch[1].length >= 3) return rsMatch[1];
  // Strip StatefulSet ordinal (-0, -1, ...)
  const stsMatch = clean.match(/^(.+)-\d+$/);
  if (stsMatch && stsMatch[1].length >= 3) return stsMatch[1];
  return clean;
}

export function validateRegexPattern(pattern: string): string | null {
  if (!pattern.trim()) return null;
  try {
    new RegExp(pattern);
    return null;
  } catch (err: any) {
    return err?.message || "Invalid regular expression";
  }
}

function escapeRegExp(str: string): string {
  return str.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

/**
 * Pre-compiles active highlight rules into RegExp matchers.
 */
export function compileHighlightRules(rules: LogHighlightRule[]): CompiledHighlightRule[] {
  const compiled: CompiledHighlightRule[] = [];
  for (let i = 0; i < rules.length; i++) {
    const r = rules[i];
    if (!r.active) continue;
    const raw = r.pattern.trim();
    if (!raw) continue;
    try {
      const source = r.isRegex ? raw : escapeRegExp(raw);
      const flags = r.caseSensitive ? "g" : "gi";
      const regex = new RegExp(source, flags);
      const cfg = getHighlightColorConfig(r.color);
      compiled.push({
        id: r.id,
        name: r.name,
        regex,
        markClass: cfg.markClass,
      });
    } catch {
      // Ignore invalid regex patterns safely during rendering
    }
  }
  return compiled;
}

export interface CompiledLogFilters {
  excludes: string[];
  includes: string[];
  excludeRegexes: RegExp[];
  includeRegexes: RegExp[];
  hasAny: boolean;
}

/**
 * Compiles active filter rules into fast substring lists and RegExp lists.
 */
export function extractFilterPatterns(rules: LogFilterRule[]): CompiledLogFilters {
  const excludes: string[] = [];
  const includes: string[] = [];
  const excludeRegexes: RegExp[] = [];
  const includeRegexes: RegExp[] = [];

  for (let i = 0; i < rules.length; i++) {
    const r = rules[i];
    if (!r.active) continue;
    const raw = r.pattern.trim();
    if (!raw) continue;

    if (r.isRegex) {
      try {
        const re = new RegExp(raw, "i");
        if (r.type === "exclude") {
          excludeRegexes.push(re);
        } else if (r.type === "include") {
          includeRegexes.push(re);
        }
      } catch {
        // Fallback to literal substring if user typed an incomplete regex
        const lower = raw.toLowerCase();
        if (r.type === "exclude") excludes.push(lower);
        else includes.push(lower);
      }
    } else {
      const lower = raw.toLowerCase();
      if (r.type === "exclude") {
        excludes.push(lower);
      } else if (r.type === "include") {
        includes.push(lower);
      }
    }
  }

  return {
    excludes,
    includes,
    excludeRegexes,
    includeRegexes,
    hasAny:
      excludes.length > 0 ||
      includes.length > 0 ||
      excludeRegexes.length > 0 ||
      includeRegexes.length > 0,
  };
}

/**
 * Evaluates a log line against compiled substring + regex exclude/include rules.
 */
export function matchesCompiledFilters(
  rawLine: string,
  lowerLine: string,
  compiled: CompiledLogFilters
): boolean {
  for (let i = 0; i < compiled.excludes.length; i++) {
    if (lowerLine.includes(compiled.excludes[i])) return false;
  }
  for (let i = 0; i < compiled.excludeRegexes.length; i++) {
    if (compiled.excludeRegexes[i].test(rawLine)) return false;
  }

  const hasIncludes = compiled.includes.length > 0 || compiled.includeRegexes.length > 0;
  if (hasIncludes) {
    let matched = false;
    for (let i = 0; i < compiled.includes.length; i++) {
      if (lowerLine.includes(compiled.includes[i])) {
        matched = true;
        break;
      }
    }
    if (!matched) {
      for (let i = 0; i < compiled.includeRegexes.length; i++) {
        if (compiled.includeRegexes[i].test(rawLine)) {
          matched = true;
          break;
        }
      }
    }
    if (!matched) return false;
  }
  return true;
}

export function applyLogFilters(
  logs: LogPayload[],
  rules: LogFilterRule[]
): LogPayload[] {
  const compiled = extractFilterPatterns(rules);
  if (!compiled.hasAny) return logs;
  return logs.filter((entry) =>
    matchesCompiledFilters(entry.line, entry.line.toLowerCase(), compiled)
  );
}

// ============================================================================
// Persistent Saved Filter & Highlight Presets Hook
// ============================================================================

function loadPresetsFromStorage(): LogFilterPreset[] {
  try {
    const raw = localStorage.getItem(STORAGE_KEY_PRESETS);
    if (raw) {
      const parsed = JSON.parse(raw);
      if (Array.isArray(parsed)) return parsed;
    }
  } catch (e) {
    console.warn("Failed to load log filter presets:", e);
  }
  return [];
}

function savePresetsToStorage(presets: LogFilterPreset[]): void {
  try {
    localStorage.setItem(STORAGE_KEY_PRESETS, JSON.stringify(presets));
    if (typeof window !== "undefined") {
      window.dispatchEvent(new CustomEvent(PRESETS_UPDATED_EVENT));
    }
  } catch (e) {
    console.warn("Failed to save log filter presets:", e);
  }
}

export function scorePresetRelevance(
  preset: LogFilterPreset,
  ctx?: string,
  namespace?: string,
  workloadKey?: string
): number {
  if (preset.scope === "workload") {
    const ctxMatch = !preset.context || !ctx || preset.context === ctx;
    const nsMatch = !preset.namespace || !namespace || preset.namespace === namespace;
    const wlMatch = Boolean(preset.workloadKey && workloadKey && preset.workloadKey === workloadKey);
    if (ctxMatch && nsMatch && wlMatch) return 3;
    return 0;
  }
  if (preset.scope === "workspace") {
    const ctxMatch = !preset.context || !ctx || preset.context === ctx;
    const nsMatch =
      !preset.namespace ||
      preset.namespace === "all" ||
      !namespace ||
      preset.namespace === namespace;
    if (ctxMatch && nsMatch) return 2;
    return 0;
  }
  return 1; // global
}

export function useLogFilterPresets() {
  const [presets, setPresets] = useState<LogFilterPreset[]>(loadPresetsFromStorage);

  useEffect(() => {
    const sync = () => setPresets(loadPresetsFromStorage());
    window.addEventListener(PRESETS_UPDATED_EVENT, sync);
    window.addEventListener("storage", sync);
    return () => {
      window.removeEventListener(PRESETS_UPDATED_EVENT, sync);
      window.removeEventListener("storage", sync);
    };
  }, []);

  const savePreset = useCallback(
    (input: Omit<LogFilterPreset, "id" | "updatedAt"> & { id?: string }): LogFilterPreset => {
      const existing = loadPresetsFromStorage();
      const now = Date.now();
      const id = input.id || `preset-${now}-${Math.random().toString(36).slice(2, 6)}`;
      const entry: LogFilterPreset = {
        ...input,
        id,
        name: input.name.trim(),
        updatedAt: now,
      };
      const idx = existing.findIndex((p) => p.id === id);
      const next =
        idx >= 0
          ? existing.map((p) => (p.id === id ? entry : p))
          : [entry, ...existing];
      savePresetsToStorage(next);
      setPresets(next);
      return entry;
    },
    []
  );

  const deletePreset = useCallback((id: string) => {
    const next = loadPresetsFromStorage().filter((p) => p.id !== id);
    savePresetsToStorage(next);
    setPresets(next);
  }, []);

  return {
    presets,
    savePreset,
    deletePreset,
  };
}

export function useLogFilters() {
  const [rules, setRules] = useState<LogFilterRule[]>(() => {
    try {
      const stored = localStorage.getItem(STORAGE_KEY_RULES);
      if (stored) {
        const parsed = JSON.parse(stored);
        if (Array.isArray(parsed)) return parsed;
      }
    } catch (e) {
      console.warn("Failed to load log filter rules:", e);
    }
    return [];
  });

  const saveRules = useCallback((newRules: LogFilterRule[]) => {
    setRules(newRules);
    try {
      localStorage.setItem(STORAGE_KEY_RULES, JSON.stringify(newRules));
    } catch (e) {
      console.warn("Failed to save log filter rules:", e);
    }
  }, []);

  const addRule = useCallback(
    (type: "include" | "exclude", pattern: string, isRegex = false) => {
      const trimmed = pattern.trim();
      if (!trimmed) return;
      const newRule: LogFilterRule = {
        id: `rule-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
        type,
        pattern: trimmed,
        isRegex,
        active: true,
      };
      saveRules([...rules, newRule]);
    },
    [rules, saveRules]
  );

  const updateRule = useCallback(
    (id: string, updates: Partial<LogFilterRule>) => {
      saveRules(
        rules.map((rule) => (rule.id === id ? { ...rule, ...updates } : rule))
      );
    },
    [rules, saveRules]
  );

  const toggleRule = useCallback(
    (id: string) => {
      saveRules(
        rules.map((rule) =>
          rule.id === id ? { ...rule, active: !rule.active } : rule
        )
      );
    },
    [rules, saveRules]
  );

  const deleteRule = useCallback(
    (id: string) => {
      saveRules(rules.filter((rule) => rule.id !== id));
    },
    [rules, saveRules]
  );

  const clearRules = useCallback(() => {
    saveRules([]);
  }, [saveRules]);

  const activeRulesCount = useMemo(() => {
    return rules.filter((r) => r.active && r.pattern.trim() !== "").length;
  }, [rules]);

  return {
    rules,
    addRule,
    updateRule,
    toggleRule,
    deleteRule,
    clearRules,
    activeRulesCount,
  };
}
