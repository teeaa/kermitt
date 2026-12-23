import { render, screen } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { ipc } from "../../../wailsjs/go/models";
import { kubeApi } from "../../services/kubeApi";
import { PodDetailsModal } from "./PodDetailsModal";

vi.mock("../../services/kubeApi", () => ({ kubeApi: { getContainerDetails: vi.fn() } }));

it("shows the error, not the previous pod's containers, when loading fails", async () => {
  vi.mocked(kubeApi.getContainerDetails).mockImplementation(async (_namespace, name) => {
    if (name === "second") throw { message: "access denied" };
    return [{ name: "first-container", image: "img", ready: true, restartCount: 0 } as ipc.ContainerDetail];
  });
  const modal = (name: string) => (
    <PodDetailsModal pod={{ name, namespace: "shop" } as ipc.PodSummary} isOpen onClose={() => {}} />
  );

  const { rerender } = render(modal("first"));
  expect(await screen.findByText("first-container")).toBeTruthy();
  rerender(modal("second"));

  expect(await screen.findByText("access denied")).toBeTruthy();
  expect(screen.queryByText("first-container")).toBeNull();
});
