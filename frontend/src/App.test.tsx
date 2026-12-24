import { act, fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";
import App from "./App";
import { notificationStore } from "./hooks/useNotificationStore";
import { kubeApi } from "./services/kubeApi";

// Subscriptions do nothing and every other call returns nothing, unless a test says otherwise
vi.mock("./services/kubeApi", async (importOriginal) => {
  const { kubeApi } = await importOriginal<typeof import("./services/kubeApi")>();
  return {
    kubeApi: Object.fromEntries(
      Object.keys(kubeApi).map((name) => [name, vi.fn(name.startsWith("subscribe") ? () => () => {} : async () => null)])
    ),
  };
});
vi.mock("./components/Logs/LogDrawer", () => ({ LogDrawer: () => <p>the logs</p> }));

const getPods = vi.mocked(kubeApi.getPods);
const switchContext = vi.mocked(kubeApi.switchContext);
const pod = { name: "web-1", namespace: "shop", status: "Running", containers: ["app"] };

const choose = async (what: string, option: string) => {
  fireEvent.click(screen.getByRole("button", { name: new RegExp(`^Choose ${what}`) }));
  await act(async () => fireEvent.click(screen.getByRole("option", { name: new RegExp(option) })));
};
const refresh = () => act(async () => fireEvent.click(screen.getByRole("button", { name: "Refresh" })));

beforeEach(async () => {
  Element.prototype.scrollIntoView = () => {}; // not in jsdom
  notificationStore.clear();
  vi.mocked(kubeApi.getInitialState).mockResolvedValue({ activeContext: "staging", activeNamespace: "shop", pods: [pod] } as any);
  vi.mocked(kubeApi.getContexts).mockResolvedValue([{ name: "staging" }, { name: "prod" }] as any);
  vi.mocked(kubeApi.getNamespaces).mockResolvedValue([{ name: "shop" }, { name: "billing" }] as any);
  getPods.mockReset().mockResolvedValue([pod] as any);
  switchContext.mockReset().mockResolvedValue(undefined as any);
  await act(async () => render(<App />));
});

it("keeps the pods and shows the error when a refresh fails", async () => {
  getPods.mockRejectedValue(new Error("network is unreachable"));
  await refresh();
  expect(screen.getByText("network is unreachable")).toBeTruthy();
  expect(screen.getByText("web-1")).toBeTruthy();
});

it("does not show the pods of one namespace under another when the load fails", async () => {
  getPods.mockRejectedValue(new Error("network is unreachable"));
  await choose("namespace", "billing");
  expect(screen.queryByText("web-1")).toBeNull();
  expect(screen.getByText("Could not load pods", { selector: "td *" })).toBeTruthy();
});

it("closes the logs only when the switch to another context works", async () => {
  await act(async () => fireEvent.click(screen.getByText("web-1")));
  expect(screen.getByText("the logs")).toBeTruthy();

  switchContext.mockRejectedValueOnce(new Error("no VPN"));
  await choose("context", "prod");
  expect(screen.getByText("no VPN")).toBeTruthy();
  expect(screen.getByText("the logs")).toBeTruthy();

  await choose("context", "prod");
  expect(screen.queryByText("the logs")).toBeNull();
});
