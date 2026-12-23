import { renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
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
  const { rerender } = renderHook(({ pods, ns }) => usePodAlertMonitor(pods, "ctx", ns), {
    initialProps: { pods: initial, ns: "ns" },
  });
  return (pods: any[], ns = "ns") => rerender({ pods, ns });
}

const titles = () => notify.mock.calls.map(([title]) => title);

beforeEach(() => {
  vi.spyOn(console, "info").mockImplementation(() => {});
  notify.mockReset().mockResolvedValue(undefined as any);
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

  it("combines a burst into one notification, failures first", () => {
    const update = monitor([pod("a"), pod("b")]);
    update([pod("new"), pod("a", "Running", 1), pod("b", "CrashLoopBackOff")]);
    expect(titles()).toEqual(["3 Pod Alerts"]);
    expect(notify.mock.calls[0][1].split("\n").map((line) => line.split(" ")[1])).toEqual(["b", "a", "new"]);
  });

  it("reports a failure that directly follows another alert", () => {
    const update = monitor([pod("a")]);
    update([pod("a"), pod("b")]);
    update([pod("a", "CrashLoopBackOff"), pod("b")]);
    expect(titles()).toEqual(["Pod Recreated / Added", "Pod Status Alert"]);
  });

  it("starts over after a namespace switch, whose first render still has the old pods", () => {
    const update = monitor([pod("a")]);
    const old = [pod("a")];
    update(old);
    update(old, "other");
    update([pod("web")], "other");
    expect(notify).not.toHaveBeenCalled();
    update([pod("web", "Running", 1)], "other");
    expect(titles()).toEqual(["Pod Restarted"]);
  });

  it("starts over after an empty list", () => {
    const update = monitor([pod("a")]);
    update([]);
    update([pod("a"), pod("b")]);
    expect(notify).not.toHaveBeenCalled();
  });

  it("respects disabled alerts and individually disabled triggers", () => {
    saveAlertSettings({ ...DEFAULT_ALERT_SETTINGS, enabled: false });
    monitor([pod("api")])([pod("api", "Running", 1)]);
    saveAlertSettings({ ...DEFAULT_ALERT_SETTINGS, onPodRestarted: false });
    monitor([pod("api")])([pod("api", "Running", 1)]);
    expect(notify).not.toHaveBeenCalled();
  });
});
