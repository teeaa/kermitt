import { act, render, screen } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { ipc } from "../../../wailsjs/go/models";
import { kubeApi } from "../../services/kubeApi";
import { ConfigMapsSecretsView } from "./ConfigMapsSecretsView";

vi.mock("../../services/kubeApi", () => ({
  kubeApi: { getConfigMaps: vi.fn(), getSecrets: vi.fn() },
}));

it("ignores a slow response for the previous namespace", async () => {
  const respond: Record<string, () => void> = {};
  vi.mocked(kubeApi.getSecrets).mockResolvedValue([]);
  vi.mocked(kubeApi.getConfigMaps).mockImplementation(
    (namespace) =>
      new Promise((resolve) => {
        respond[namespace] = () =>
          resolve([{ name: `${namespace}-config`, namespace, keysCount: 1 } as ipc.ConfigMapSummary]);
      })
  );

  const { rerender } = render(<ConfigMapsSecretsView activeNamespace="old" onToast={() => {}} />);
  rerender(<ConfigMapsSecretsView activeNamespace="new" onToast={() => {}} />);
  await act(async () => respond.new());
  await act(async () => respond.old());

  expect(screen.getByText("new-config")).toBeTruthy();
  expect(screen.queryByText("old-config")).toBeNull();
});

it("still lists ConfigMaps when Secrets are forbidden", async () => {
  vi.mocked(kubeApi.getSecrets).mockRejectedValue({ code: "FORBIDDEN", message: "forbidden" });
  vi.mocked(kubeApi.getConfigMaps).mockResolvedValue([
    { name: "app-config", namespace: "shop", keysCount: 1 } as ipc.ConfigMapSummary,
  ]);

  render(<ConfigMapsSecretsView activeNamespace="shop" onToast={() => {}} />);

  expect(await screen.findByText("app-config")).toBeTruthy();
});
