import { renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { kubeApi } from "../services/kubeApi";
import { useWorkloadRefresh } from "./useWorkloadRefresh";

vi.mock("../services/kubeApi", () => ({ kubeApi: { subscribeToClusterRefresh: vi.fn() } }));

let clusterChanged: () => void;
const unsubscribe = vi.fn();

beforeEach(() => {
  vi.useFakeTimers();
  unsubscribe.mockReset();
  vi.mocked(kubeApi.subscribeToClusterRefresh).mockImplementation((callback) => {
    clusterChanged = () => callback(true);
    return unsubscribe;
  });
});

afterEach(() => {
  vi.useRealTimers();
});

describe("useWorkloadRefresh", () => {
  it("collapses a burst of changes into one refresh, after the backend's 3s cache expires", () => {
    const refresh = vi.fn();
    renderHook(() => useWorkloadRefresh(refresh));
    clusterChanged();
    vi.advanceTimersByTime(1000);
    clusterChanged();

    vi.advanceTimersByTime(2000);
    expect(refresh).not.toHaveBeenCalled();
    vi.runAllTimers();
    expect(refresh).toHaveBeenCalledOnce();

    clusterChanged();
    vi.runAllTimers();
    expect(refresh).toHaveBeenCalledTimes(2);
  });

  it("calls the latest callback, so a namespace change is respected", () => {
    const [before, after] = [vi.fn(), vi.fn()];
    const { rerender } = renderHook(({ fn }) => useWorkloadRefresh(fn), { initialProps: { fn: before } });
    clusterChanged();
    rerender({ fn: after });
    vi.runAllTimers();
    expect(before).not.toHaveBeenCalled();
    expect(after).toHaveBeenCalledOnce();
  });

  it("cancels a pending refresh when the view closes", () => {
    const refresh = vi.fn();
    const { unmount } = renderHook(() => useWorkloadRefresh(refresh));
    clusterChanged();
    unmount();
    vi.runAllTimers();
    expect(refresh).not.toHaveBeenCalled();
    expect(unsubscribe).toHaveBeenCalledOnce();
  });
});
