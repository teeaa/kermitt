import { beforeEach, describe, expect, it } from "vitest";
import { notificationStore, reportApiError } from "./useNotificationStore";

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
    reportApiError({ code: "FORBIDDEN", message: "nope" }, "pods", "all");
    expect(only()).toMatchObject({ title: "Cluster-Scope Access Restricted", isForbidden: true });
    expect(only().message).toContain("Select an individual namespace");
  });

  it("names the namespace when a namespaced list is forbidden", () => {
    reportApiError(new Error("pods is forbidden: User cannot list"), "pods", "team-a");
    expect(only()).toMatchObject({
      title: "Access Forbidden (RBAC)",
      message: 'Permission denied listing pods in namespace "team-a".',
      details: "pods is forbidden: User cannot list",
    });
  });

  it("passes other errors through", () => {
    reportApiError("connection refused", "pods", "team-a");
    expect(only()).toMatchObject({ message: "connection refused", isForbidden: false });
  });
});

describe("notificationStore", () => {
  it("does not stack identical errors", () => {
    const first = reportApiError("timeout", "pods");
    expect(reportApiError("timeout", "pods")).toBe(first);
    only();
  });

  it("keeps the five newest errors", () => {
    for (let i = 1; i <= 7; i++) reportApiError(`error ${i}`, "pods");
    expect(notificationStore.getNotifications().map((n) => n.message)).toEqual([
      "error 7",
      "error 6",
      "error 5",
      "error 4",
      "error 3",
    ]);
  });
});
