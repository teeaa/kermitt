import { beforeEach, describe, expect, it } from "vitest";
import { clearApiError, notificationStore, reportApiError } from "./useNotificationStore";

beforeEach(() => {
  notificationStore.clear();
});

const only = () => {
  const items = notificationStore.getNotifications();
  expect(items).toHaveLength(1);
  return items[0];
};

describe("reportApiError", () => {
  it("suggests choosing a namespace when a cluster-wide list is forbidden", () => {
    reportApiError({ code: "FORBIDDEN", message: "nope" }, "load pods", "all");
    expect(only()).toMatchObject({ title: "Could not load pods", details: "nope", isForbidden: true });
    expect(only().message).toContain("selecting a single namespace");
  });

  it("names the namespace when a namespaced list is forbidden", () => {
    reportApiError(new Error("pods is forbidden: User cannot list"), "load pods", "team-a");
    expect(only()).toMatchObject({
      message: 'You don\'t have permission to do this in namespace "team-a".',
      details: "pods is forbidden: User cannot list",
    });
  });

  it("does not suggest a namespace for resources that have none", () => {
    reportApiError({ code: "FORBIDDEN", message: "nope" }, "load nodes");
    expect(only().message).toBe("You don't have permission to do this.");
  });

  it("passes other errors through", () => {
    reportApiError("quota exceeded", "load pods", "team-a");
    expect(only()).toMatchObject({ message: "quota exceeded", details: undefined, isForbidden: false });
  });
});

describe("notificationStore", () => {
  it("shows only the latest error of an action, until it succeeds", () => {
    reportApiError("timeout", "load pods");
    reportApiError("timeout", "load pods");
    reportApiError("refused", "load pods");
    expect(only().message).toBe("refused");
    clearApiError("load pods");
    expect(notificationStore.getNotifications()).toEqual([]);
  });

  it("shows one alert for one cause, but keeps every permission error", () => {
    reportApiError("cluster is down", "load pods");
    reportApiError("cluster is down", "load jobs");
    expect(only().title).toBe("Could not load jobs");
    for (const kind of ["secrets", "configmaps"]) reportApiError({ code: "FORBIDDEN" }, `load ${kind}`, "ns");
    expect(notificationStore.getNotifications()).toHaveLength(3);
  });

  it("keeps the five newest errors", () => {
    for (let i = 1; i <= 7; i++) reportApiError(`error ${i}`, `do ${i}`);
    expect(notificationStore.getNotifications().map((n) => n.message)).toEqual([
      "error 7",
      "error 6",
      "error 5",
      "error 4",
      "error 3",
    ]);
  });
});
