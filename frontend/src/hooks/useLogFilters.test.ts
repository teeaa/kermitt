import { act, renderHook } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import {
  LogFilterPreset,
  LogFilterRule,
  LogHighlightRule,
  QUICK_HIGHLIGHT_TEMPLATES,
  STARTER_FILTER_BUNDLES,
  applyLogFilters,
  compileHighlightRules,
  deriveWorkloadKey,
  scorePresetRelevance,
  useLogFilterPresets,
  useLogFilters,
  validateRegexPattern,
} from "./useLogFilters";

function rule(type: "include" | "exclude", pattern: string, extra: Partial<LogFilterRule> = {}): LogFilterRule {
  return { id: `${type}-${pattern}`, type, pattern, active: true, ...extra };
}

function filter(lines: string[], rules: LogFilterRule[]): string[] {
  const logs = lines.map((line) => ({ streamId: "s", containerName: "c", isStderr: false, line }));
  return applyLogFilters(logs, rules).map((l) => l.line);
}

describe("applyLogFilters", () => {
  const lines = ["GET /healthz 200", "GET /orders 200", "POST /orders 500", "worker idle"];

  it("keeps lines matching any include rule, ignoring case", () => {
    expect(filter(lines, [rule("include", "post"), rule("include", "IDLE")])).toEqual([
      "POST /orders 500",
      "worker idle",
    ]);
  });

  it("lets an exclude rule override an include rule", () => {
    expect(filter(lines, [rule("include", "/orders"), rule("exclude", "500")])).toEqual(["GET /orders 200"]);
  });

  it("combines regex and plain rules", () => {
    expect(
      filter(lines, [rule("include", "^get", { isRegex: true }), rule("exclude", "healthz")])
    ).toEqual(["GET /orders 200"]);
  });

  it("treats regex characters literally in plain rules", () => {
    expect(filter(["a.b", "axb"], [rule("include", "a.b")])).toEqual(["a.b"]);
  });

  it("ignores inactive and blank rules", () => {
    expect(filter(lines, [rule("exclude", "GET", { active: false }), rule("include", "  ")])).toEqual(lines);
  });

  it("matches a half-typed regex as plain text instead of failing", () => {
    expect(filter(["call(x)", "other"], [rule("include", "call(", { isRegex: true })])).toEqual(["call(x)"]);
  });

  it("starter bundle hides probe noise but keeps real traffic", () => {
    const rules = STARTER_FILTER_BUNDLES[0].filterRules.map((r, i) => ({ ...r, id: String(i) }));
    expect(
      filter(
        [
          "GET /readyz 200",
          'GET / 200 "kube-probe/1.33"',
          "grpc: sending keepalive ping",
          "GET /orders 200",
          "GET /healthzone 200",
        ],
        rules
      )
    ).toEqual(["GET /orders 200", "GET /healthzone 200"]);
  });
});

describe("validateRegexPattern", () => {
  it("accepts valid and blank patterns and explains invalid ones", () => {
    expect(validateRegexPattern("a+")).toBeNull();
    expect(validateRegexPattern(" ")).toBeNull();
    expect(validateRegexPattern("(")).toMatch(/regular expression/i);
  });
});

describe("compileHighlightRules", () => {
  const highlight = (extra: Partial<LogHighlightRule>): LogHighlightRule => ({
    id: "h",
    pattern: "x",
    isRegex: false,
    color: "cyan",
    active: true,
    ...extra,
  });

  it("escapes plain patterns and respects case sensitivity", () => {
    const [literal, sensitive] = compileHighlightRules([
      highlight({ pattern: "a.b" }),
      highlight({ pattern: "Err", caseSensitive: true }),
    ]);
    expect("A.B axb".match(literal.regex)).toEqual(["A.B"]);
    expect("Err err".match(sensitive.regex)).toEqual(["Err"]);
  });

  it("skips inactive, blank and invalid rules", () => {
    expect(
      compileHighlightRules([
        highlight({ active: false }),
        highlight({ pattern: " " }),
        highlight({ pattern: "(", isRegex: true }),
      ])
    ).toEqual([]);
  });

  it.each([
    ["Request / Trace ID", "request_id=abc-1234 done", "abc-1234"],
    ["UUID", "id 3F2504E0-4F89-11D3-9A0C-0305E82C3301", "3F2504E0-4F89-11D3-9A0C-0305E82C3301"],
    ["Latency (ms/s)", "took 12.5ms", "12.5ms"],
    ["HTTP 4xx/5xx", '"GET / HTTP/1.1" 503 0', "503"],
    ["IPv4 Address", "from 10.0.0.12:8080", "10.0.0.12:8080"],
  ])("quick template %s finds its value", (name, line, expected) => {
    const template = QUICK_HIGHLIGHT_TEMPLATES.find((t) => t.name === name)!;
    const [compiled] = compileHighlightRules([highlight(template)]);
    const match = compiled.regex.exec(line);
    expect(match?.[1] ?? match?.[0]).toBe(expected);
  });
});

describe("deriveWorkloadKey", () => {
  it.each([
    ["api-server-6d8f9b7c4-x9k2p", "api-server"],
    ["node-exporter-x9k2p", "node-exporter"],
    ["redis-0", "redis"],
    ["api", "api"],
    ["", ""],
  ])("reduces pod %j to %j", (pod, key) => {
    expect(deriveWorkloadKey(pod)).toBe(key);
  });

  it("keeps a workload's own name and records its kind", () => {
    expect(deriveWorkloadKey("redis-0", "StatefulSet")).toBe("statefulset:redis-0");
  });
});

describe("scorePresetRelevance", () => {
  const preset = (extra: Partial<LogFilterPreset>): LogFilterPreset => ({
    id: "p",
    name: "p",
    scope: "global",
    filterRules: [],
    highlightRules: [],
    updatedAt: 0,
    ...extra,
  });

  it("ranks workload over workspace over global", () => {
    const workload = preset({ scope: "workload", context: "c", namespace: "n", workloadKey: "api" });
    const workspace = preset({ scope: "workspace", context: "c", namespace: "n" });
    expect(
      [workload, workspace, preset({})].map((p) => scorePresetRelevance(p, "c", "n", "api"))
    ).toEqual([3, 2, 1]);
  });

  it("scores a scoped preset 0 outside its scope", () => {
    const workload = preset({ scope: "workload", context: "c", workloadKey: "api" });
    expect(scorePresetRelevance(workload, "c", "n", "web")).toBe(0);
    expect(scorePresetRelevance(workload, "other", "n", "api")).toBe(0);
    expect(scorePresetRelevance(preset({ scope: "workspace", namespace: "n" }), "c", "other")).toBe(0);
  });
});

describe("useLogFilters", () => {
  it("keeps rules across restarts", () => {
    const first = renderHook(() => useLogFilters());
    act(() => first.result.current.addRule("exclude", "  healthz "));
    act(() => first.result.current.addRule("include", "   "));
    act(() => first.result.current.toggleRule(first.result.current.rules[0].id));
    first.unmount();

    const { result } = renderHook(() => useLogFilters());
    expect(result.current.rules).toMatchObject([{ type: "exclude", pattern: "healthz", active: false }]);
    expect(result.current.activeRulesCount).toBe(0);
  });

  it("starts empty when the saved rules are corrupt", () => {
    vi.spyOn(console, "warn").mockImplementation(() => {});
    localStorage.setItem("kermitt:log-filter-rules", "{oops");
    expect(renderHook(() => useLogFilters()).result.current.rules).toEqual([]);
  });
});

describe("useLogFilterPresets", () => {
  it("updates presets in place and keeps every open view in sync", () => {
    const a = renderHook(() => useLogFilterPresets()).result;
    const b = renderHook(() => useLogFilterPresets()).result;
    const input = { name: " Errors ", scope: "global" as const, filterRules: [], highlightRules: [] };

    let id = "";
    act(() => {
      id = a.current.savePreset(input).id;
    });
    expect(b.current.presets).toMatchObject([{ id, name: "Errors" }]);

    act(() => void b.current.savePreset({ ...input, id, name: "Renamed" }));
    expect(a.current.presets).toMatchObject([{ id, name: "Renamed" }]);

    act(() => a.current.deletePreset(id));
    expect(b.current.presets).toEqual([]);
  });
});
