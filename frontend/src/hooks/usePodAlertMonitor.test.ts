import { renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as AppService from "../../bindings/github.com/teeaa/kermitt/app";
import { DEFAULT_ALERT_SETTINGS, saveAlertSettings } from "./useAlertSettings";
import { usePodAlertMonitor } from "./usePodAlertMonitor";

vi.mock("../../bindings/github.com/teeaa/kermitt/app", () => ({
  SendNotification: vi.fn(),
  FocusWindow: vi.fn(),
}));

const notify = vi.mocked(AppService.SendNotification);

const pod = (name: string, status = "Running", restartCount = 0) =>
  ({ name, namespace: "ns", status, restartCount }) as any;

function monitor(initial: any[]) {
  const { rerender } = renderHook(({ pods }) => usePodAlertMonitor(pods, "ns"), {
    initialProps: { pods: initial },
  });
  return (pods: any[]) => rerender({ pods });
}

const titles = () => notify.mock.calls.map(([title]) => title);

// Alerts are rate-limited by wall-clock time shared between tests, so each test starts a day later.
let day = Date.parse("2026-01-01T00:00:00Z");

beforeEach(() => {
  day += 86_400_000;
  vi.useFakeTimers({ now: day });
  vi.spyOn(console, "info").mockImplementation(() => {});
  notify.mockReset().mockResolvedValue(undefined as any);
});

afterEach(() => {
  vi.useRealTimers();
});

describe("usePodAlertMonitor", () => {
  it("stays quiet about problems that existed at startup", () => {
    const update = monitor([pod("api", "CrashLoopBackOff", 9)]);
    update([pod("api", "CrashLoopBackOff", 9)]);
    expect(notify).not.toHaveBeenCalled();
  });

  it.each([
    ["Pod Restarted", [pod("api", "Running", 1)]],
    ["Pod Status Alert", [pod("api", "CrashLoopBackOff")]],
    ["Pod Recreated / Added", [pod("api"), pod("web")]],
  ])("raises %j", (title, next) => {
    monitor([pod("api")])(next);
    expect(titles()).toEqual([title]);
  });

  it("does not alert on ordinary status changes", () => {
    monitor([pod("api", "Pending")])([pod("api", "Running")]);
    expect(notify).not.toHaveBeenCalled();
  });

  it("sends one notification for a burst, then alerts again later", () => {
    const update = monitor([pod("a"), pod("b")]);
    update([pod("a", "Running", 1), pod("b", "Running", 1)]);
    expect(notify).toHaveBeenCalledTimes(1);
    vi.advanceTimersByTime(2000);
    update([pod("a", "Running", 2), pod("b", "Running", 1)]);
    expect(notify).toHaveBeenCalledTimes(2);
  });

  it("respects disabled alerts and individually disabled triggers", () => {
    saveAlertSettings({ ...DEFAULT_ALERT_SETTINGS, enabled: false });
    monitor([pod("api")])([pod("api", "Running", 1)]);
    saveAlertSettings({ ...DEFAULT_ALERT_SETTINGS, onPodRestarted: false });
    monitor([pod("api")])([pod("api", "Running", 1)]);
    expect(notify).not.toHaveBeenCalled();
  });
});
