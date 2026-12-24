import { renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { kubeApi } from "../services/kubeApi";
import { useClusterRefresh } from "./useClusterRefresh";

vi.mock("../services/kubeApi", () => ({
  kubeApi: {
    subscribeToClusterRefresh: vi.fn(() => () => {}),
    subscribeToResourceChanges: vi.fn(() => () => {}),
  },
}));

const refreshPods = vi.fn();
const refreshAllButPods = vi.fn();
let hidden: boolean;
let clusterChanged: (fromWatch: boolean) => void;

const setHidden = (value: boolean) => {
  hidden = value;
  document.dispatchEvent(new Event("visibilitychange"));
};

beforeEach(() => {
  vi.useFakeTimers();
  vi.clearAllMocks();
  hidden = false;
  vi.spyOn(document, "hidden", "get").mockImplementation(() => hidden);
  renderHook(() => useClusterRefresh(true, refreshPods, refreshAllButPods, () => {}));
  clusterChanged = vi.mocked(kubeApi.subscribeToClusterRefresh).mock.calls[0][0];
});

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe("useClusterRefresh", () => {
  it("reads the pods on every change, and the rest at most every 30 seconds", () => {
    clusterChanged(true);
    clusterChanged(true);
    expect(refreshPods).toHaveBeenCalledTimes(2);
    expect(refreshAllButPods).not.toHaveBeenCalled();
    vi.advanceTimersByTime(30_000);
    expect(refreshAllButPods).toHaveBeenCalledTimes(1);
  });

  it("keeps reading the pods while hidden, so that alerts still come, but less often", () => {
    setHidden(true);
    for (let i = 0; i < 10; i++) {
      clusterChanged(true);
      vi.advanceTimersByTime(500);
    }
    expect(refreshPods).toHaveBeenCalledTimes(1);
    clusterChanged(true);
    vi.advanceTimersByTime(60_000);
    expect(refreshPods).toHaveBeenCalledTimes(2);
    expect(refreshAllButPods).not.toHaveBeenCalled();
  });

  it("reads the pods at once when the window is shown again", () => {
    setHidden(true);
    clusterChanged(true);
    setHidden(false);
    vi.advanceTimersByTime(5_000);
    expect(refreshPods.mock.calls).toEqual([[true]]);
  });

  it("makes up for a full refresh that came while hidden, such as after signing in in the browser", () => {
    setHidden(true);
    clusterChanged(false);
    expect(refreshAllButPods).not.toHaveBeenCalled();
    setHidden(false);
    expect(refreshPods).toHaveBeenLastCalledWith(false);
    expect(refreshAllButPods).toHaveBeenCalledTimes(1);
  });
});
