import { act, renderHook } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { deriveFriendlyLabel, extractPodPattern, usePinnedItems } from "./usePinnedItems";

describe("extractPodPattern", () => {
  it.each([
    ["web-api-589fc485f5-9m74p", "web-api-*"],
    ["db-migration-job-v12-2n98r", "db-migration-job-v12-*"],
    ["redis-cache-0", "redis-cache-*"],
    ["standalone", "standalone-*"],
    ["", "*"],
  ])("turns %j into %j", (pod, pattern) => {
    expect(extractPodPattern(pod)).toBe(pattern);
  });
});

describe("deriveFriendlyLabel", () => {
  it("makes a readable label from a pattern or pod name", () => {
    expect(deriveFriendlyLabel("web-api-*")).toBe("Web Api");
    expect(deriveFriendlyLabel("web-api-589fc485f5-9m74p")).toBe("Web Api");
  });
});

describe("usePinnedItems", () => {
  it("still recognises a pinned workload after its pod is replaced", () => {
    const { result } = renderHook(() => usePinnedItems());
    act(() => void result.current.togglePin("ctx", "ns", "web-589fc485f5-9m74p"));

    expect(result.current.isPinned("ctx", "ns", "web-6c7d8e9f01-abcde")).toBe(true);
    expect(result.current.isPinned("other", "ns", "web-589fc485f5-9m74p")).toBe(false);
    expect(result.current.isPinned("ctx", "other", "web-589fc485f5-9m74p")).toBe(false);
  });

  it("unpins on the second toggle", () => {
    const { result } = renderHook(() => usePinnedItems());
    act(() => void result.current.togglePin("ctx", "ns", "redis-0"));
    act(() => void result.current.togglePin("ctx", "ns", "redis-0"));
    expect(result.current.pinnedItems).toEqual([]);
  });

  it("keeps pins across restarts", () => {
    const first = renderHook(() => usePinnedItems());
    act(() => void first.result.current.togglePin("ctx", "ns", "redis-0"));
    first.unmount();
    expect(renderHook(() => usePinnedItems()).result.current.pinnedItems).toMatchObject([
      { label: "Redis", context: "ctx", namespace: "ns", podPattern: "redis-*" },
    ]);
  });

  it("does not show other workloads in the namespace as pinned", () => {
    const { result } = renderHook(() => usePinnedItems());
    act(() => void result.current.togglePin("ctx", "ns", "redis-0"));
    expect(result.current.isPinned("ctx", "ns", "web-589fc485f5-9m74p")).toBe(false);
  });

  it("can pin two workloads in one namespace", () => {
    const { result } = renderHook(() => usePinnedItems());
    act(() => void result.current.togglePin("ctx", "ns", "redis-0"));
    act(() => void result.current.togglePin("ctx", "ns", "web-589fc485f5-9m74p"));
    expect(result.current.pinnedItems).toHaveLength(2);
  });

  it("tells apart workloads whose names share a prefix", () => {
    const { result } = renderHook(() => usePinnedItems());
    act(() => void result.current.togglePin("ctx", "ns", "web-589fc485f5-9m74p"));
    expect(result.current.isPinned("ctx", "ns", "web-api-589fc485f5-9m74p")).toBe(false);
  });

  it("keeps a pin for a workload called auth-service across restarts", () => {
    const first = renderHook(() => usePinnedItems());
    act(() => void first.result.current.togglePin("ctx", "ns", "auth-service-0"));
    first.unmount();
    expect(renderHook(() => usePinnedItems()).result.current.pinnedItems).toHaveLength(1);
  });
});
