import { beforeEach, describe, expect, it, vi } from "vitest";
import { kubeApi } from "../services/kubeApi";
import { clusterStore } from "./useClusterStore";

vi.mock("../services/kubeApi", () => ({
  kubeApi: { switchContext: vi.fn(), setNamespace: vi.fn() },
}));

const api = vi.mocked(kubeApi);

beforeEach(() => {
  api.switchContext.mockReset().mockResolvedValue(undefined);
  api.setNamespace.mockReset().mockResolvedValue(undefined);
  clusterStore.setActiveContext("dev");
  clusterStore.setContexts([
    { name: "dev", isActive: true },
    { name: "prod", isActive: false },
  ] as any);
  clusterStore.setErrorMessage(null);
});

describe("switchContext", () => {
  it("shows the new context only once the backend has switched", async () => {
    let finish!: () => void;
    api.switchContext.mockReturnValue(new Promise<void>((resolve) => (finish = resolve)));

    const switching = clusterStore.switchContext("prod");
    expect(clusterStore.getState()).toMatchObject({ activeContext: "dev", loadingContext: true });

    finish();
    await switching;
    expect(clusterStore.getState()).toMatchObject({ activeContext: "prod", loadingContext: false });
    expect(clusterStore.getState().contexts.filter((c) => c.isActive).map((c) => c.name)).toEqual(["prod"]);
  });

  it("stays on the old context and reports the error when switching fails", async () => {
    api.switchContext.mockRejectedValue(new Error("token expired"));
    await expect(clusterStore.switchContext("prod")).rejects.toThrow("token expired");
    expect(clusterStore.getState()).toMatchObject({
      activeContext: "dev",
      loadingContext: false,
      errorMessage: "token expired",
    });
  });

  it("does nothing when the context is already active", async () => {
    await clusterStore.switchContext("dev");
    expect(api.switchContext).not.toHaveBeenCalled();
  });
});

describe("setNamespaces", () => {
  it("accepts plain names as well as full objects", () => {
    clusterStore.setNamespaces(["default", { name: "team-a", status: "Terminating" } as any]);
    expect(clusterStore.getState().namespaces).toMatchObject([
      { name: "default", status: "Active" },
      { name: "team-a", status: "Terminating" },
    ]);
  });
});
