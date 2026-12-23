import { act, render, screen } from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";
import { ipc } from "../../../wailsjs/go/models";
import { kubeApi } from "../../services/kubeApi";
import { AddStreamPopover } from "./AddStreamPopover";

vi.mock("../../services/kubeApi", () => ({ kubeApi: { getAppSettings: vi.fn(), getPods: vi.fn() } }));

const pod = (namespace: string, name: string) => ({ namespace, name, status: "Running" }) as ipc.PodSummary;
const activeStreams = [{ namespace: "shop", podName: "db-0" }];
const listed = () => screen.queryAllByRole("button").map((b) => b.firstChild?.textContent);

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(kubeApi.getPods).mockResolvedValue([]);
});

it("offers pods of every namespace, also one named like a pod already shown", () => {
  const pods = [pod("shop", "db-0"), pod("dev", "db-0"), pod("dev", "web-1")];
  render(<AddStreamPopover allPods={pods} activeStreams={activeStreams} onSelectPod={() => {}} />);
  expect(listed()).toEqual(["dev/db-0", "dev/web-1"]);
  expect(kubeApi.getPods).not.toHaveBeenCalled();
});

it.each([
  [{ lastContext: "prod", lastNamespace: "dev", contextNamespaces: { prod: "dev" } }, "dev"],
  [{ lastContext: "prod", lastNamespace: "all", contextNamespaces: { prod: "all" } }, "all"],
  [{ lastContext: "prod", lastNamespace: "old", contextNamespaces: { test: "old" } }, "all"],
  [{ lastNamespace: "dev" }, "dev"],
])("without pods given, loads those of the selected namespace (%o)", async (settings, namespace) => {
  vi.mocked(kubeApi.getAppSettings).mockResolvedValue(settings as ipc.AppSettingsDTO);
  vi.mocked(kubeApi.getPods).mockResolvedValue([pod("dev", "web-1")]);
  await act(async () => render(<AddStreamPopover activeStreams={activeStreams} onSelectPod={() => {}} />));
  expect(kubeApi.getPods).toHaveBeenCalledWith(namespace);
  expect(listed()).toEqual(["dev/web-1"]);
});

it("says when the pods could not be loaded", async () => {
  vi.mocked(kubeApi.getAppSettings).mockResolvedValue({} as ipc.AppSettingsDTO);
  vi.mocked(kubeApi.getPods).mockRejectedValue(new Error("forbidden"));
  await act(async () => render(<AddStreamPopover activeStreams={activeStreams} onSelectPod={() => {}} />));
  expect(screen.getByRole("status").textContent).toBe("Could not load the pods");
});
