import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ipc } from "../../../wailsjs/go/models";
import { kubeApi } from "../../services/kubeApi";
import { PodTable } from "./PodTable";

const writeText = vi.fn();
const onToast = vi.fn();

const copyImage = () => {
  const pod = { name: "api-0", namespace: "ns", status: "Running", containers: [] };
  render(
    <PodTable
      pods={[pod as unknown as ipc.PodSummary]}
      selectedPod={null}
      onSelectPod={() => {}}
      loading={false}
      onRefresh={() => {}}
      activeNamespace="ns"
      onToast={onToast}
    />
  );
  fireEvent.contextMenu(screen.getByText("api-0"));
  fireEvent.click(screen.getByText("Copy Container Image"));
};

describe("Copy Container Image", () => {
  beforeEach(() => {
    vi.restoreAllMocks();
    writeText.mockReset();
    onToast.mockReset();
    vi.stubGlobal("navigator", { ...navigator, clipboard: { writeText } });
  });

  it("copies the pod's image", async () => {
    vi.spyOn(kubeApi, "getContainerDetails").mockResolvedValue([
      { image: "ghcr.io/acme/api:1.2" } as ipc.ContainerDetail,
    ]);
    copyImage();
    await waitFor(() => expect(onToast).toHaveBeenCalledWith(expect.stringContaining("ghcr.io/acme/api:1.2")));
    expect(writeText).toHaveBeenCalledWith("ghcr.io/acme/api:1.2");
  });

  it.each([
    ["the lookup fails", () => Promise.reject(new Error("forbidden"))],
    ["there is no container", () => Promise.resolve([])],
  ])("copies nothing when %s", async (_name, lookup) => {
    vi.spyOn(kubeApi, "getContainerDetails").mockImplementation(lookup);
    copyImage();
    await waitFor(() => expect(onToast).toHaveBeenCalledWith(expect.stringContaining("Could not copy")));
    expect(writeText).not.toHaveBeenCalled();
  });
});

describe("status filter", () => {
  const pods = ["Running", "Pending"].map((status) => ({
    name: `pod-${status}`,
    namespace: "ns",
    status,
    containers: [],
  })) as unknown as ipc.PodSummary[];
  const renderTable = (searchTerm?: string) =>
    render(
      <PodTable
        pods={pods}
        selectedPod={null}
        onSelectPod={() => {}}
        activeNamespace="ns"
        searchTerm={searchTerm}
      />
    );

  it("shows running pods by default and the rest when All is chosen", () => {
    renderTable("");
    expect(screen.getByText("pod-Running")).toBeTruthy();
    expect(screen.queryByText("pod-Pending")).toBeNull();
    fireEvent.change(screen.getByLabelText("Filter pods by status"), { target: { value: "ALL" } });
    expect(screen.getByText("pod-Pending")).toBeTruthy();
  });

  it("starts on All when opened with a search", () => {
    renderTable("pod");
    expect(screen.getByText("pod-Pending")).toBeTruthy();
  });
});
