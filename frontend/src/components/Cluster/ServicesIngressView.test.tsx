import { render, screen } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { ipc } from "../../../wailsjs/go/models";
import { kubeApi } from "../../services/kubeApi";
import { ServicesIngressView } from "./ServicesIngressView";

vi.mock("../../services/kubeApi", () => ({
  kubeApi: { getServices: vi.fn(), getIngresses: vi.fn() },
}));

it("still lists services when ingresses are forbidden", async () => {
  vi.mocked(kubeApi.getIngresses).mockRejectedValue({ code: "FORBIDDEN", message: "forbidden" });
  vi.mocked(kubeApi.getServices).mockResolvedValue([
    { name: "web", namespace: "shop", type: "ClusterIP" } as ipc.ServiceSummary,
  ]);

  render(<ServicesIngressView activeNamespace="shop" onToast={() => {}} />);

  expect(await screen.findByText("web")).toBeTruthy();
});
