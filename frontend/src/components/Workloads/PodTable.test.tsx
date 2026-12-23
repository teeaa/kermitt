import { StrictMode, useState } from "react";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ipc } from "../../../wailsjs/go/models";
import { kubeApi } from "../../services/kubeApi";
import { PodStatusFilter, PodTable } from "./PodTable";

const writeText = vi.fn();
const onToast = vi.fn();
const onViewCombinedLogs = vi.fn();

/** The table with the filters that App keeps for it */
const Table = ({ pods, search = "" }: { pods: object[]; search?: string }) => {
  const [searchTerm, setSearchTerm] = useState(search);
  const [statusFilter, setStatusFilter] = useState<PodStatusFilter>("ALL");
  return (
    <PodTable
      pods={pods as ipc.PodSummary[]}
      selectedPod={null}
      onSelectPod={() => {}}
      onRefresh={() => {}}
      activeNamespace="ns"
      onToast={onToast}
      searchTerm={searchTerm}
      onSearchTermChange={setSearchTerm}
      statusFilter={statusFilter}
      onStatusFilterChange={setStatusFilter}
      onViewCombinedLogs={onViewCombinedLogs}
    />
  );
};

const copyImage = () => {
  render(<Table pods={[{ name: "api-0", namespace: "ns", status: "Running", containers: [] }]} />);
  fireEvent.contextMenu(screen.getByText("api-0"));
  fireEvent.click(screen.getByText("Copy container image"));
};

describe("Copy container image", () => {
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

const showStatus = (name: string) => fireEvent.click(screen.getByRole("button", { name: new RegExp(`^${name}`) }));

describe("status filter", () => {
  it("shows all but completed pods until a status is chosen", () => {
    render(<Table pods={["Running", "Error", "Completed"].map((status) => ({ name: `pod-${status}`, namespace: "ns", status }))} />);
    expect(screen.getByText("pod-Running")).toBeTruthy();
    expect(screen.getByText("pod-Error")).toBeTruthy();
    expect(screen.queryByText("pod-Completed")).toBeNull();
    fireEvent.click(screen.getByLabelText("Include completed"));
    expect(screen.getByText("pod-Completed")).toBeTruthy();
    showStatus("Running");
    expect(screen.queryByText("pod-Error")).toBeNull();
  });

  it("offers a way out when the search finds nothing", () => {
    render(<Table pods={[{ name: "web-0", namespace: "ns", status: "Running" }]} search="api*" />);
    fireEvent.click(screen.getAllByRole("button", { name: "Clear search" })[1]);
    expect(screen.getByText("web-0")).toBeTruthy();
  });
});

describe("rows", () => {
  const renderPods = (pods: object[]) => render(<Table pods={pods} />);

  it("lists every failing status as an issue, but not a pod that only restarted once", () => {
    const statuses = ["Error", "ImagePullBackOff", "Init:CrashLoopBackOff", "Pending", "Completed", "Terminating"];
    renderPods([
      ...statuses.map((status) => ({ name: `pod-${status}`, namespace: "ns", status, restartCount: 0 })),
      { name: "restarted", namespace: "ns", status: "Running", restartCount: 3 },
    ]);
    showStatus("Issues");
    const names = screen.getAllByText(/^(pod-|restarted)/).map((el) => el.textContent);
    expect(names).toEqual(["pod-Error", "pod-ImagePullBackOff", "pod-Init:CrashLoopBackOff"]);
    expect(screen.getByRole("button", { name: "Issues 3" })).toBeTruthy();
  });

  it("selects only the clicked one of two pods with the same name", () => {
    renderPods(["blue", "green"].map((namespace) => ({ name: "web-0", namespace, status: "Running" })));
    const [blue, green] = screen.getAllByText("web-0").map((el) => el.closest("tr")!);
    fireEvent.click(green);
    expect(green.getAttribute("aria-selected")).toBe("true");
    expect(blue.getAttribute("aria-selected")).toBe("false");
  });

  it("selects several pods with the space bar for their combined logs", () => {
    renderPods(["a", "b", "c"].map((name) => ({ name, namespace: "ns", status: "Running" })));
    ["a", "c"].forEach((name) => fireEvent.keyDown(screen.getByText(name).closest("tr")!, { key: " " }));
    fireEvent.click(screen.getByRole("button", { name: "View combined logs (2)" }));
    expect(onViewCombinedLogs.mock.calls[0][0].map((pod: ipc.PodSummary) => pod.name)).toEqual(["a", "c"]);
  });

  it("moves one row at a time with the arrow keys", () => {
    const pods = ["a", "b", "c", "d"].map((name) => ({ name, namespace: "ns", status: "Running" }));
    // jsdom has none
    Element.prototype.scrollIntoView = vi.fn();
    render(<Table pods={pods} />, { wrapper: StrictMode });
    act(() => screen.getByText("a").closest("tr")!.focus());
    fireEvent.keyDown(document.activeElement!, { key: "ArrowDown" });
    expect(document.activeElement).toBe(screen.getByText("b").closest("tr"));
  });

  it("draws only a part of a long list", () => {
    renderPods(
      Array.from({ length: 2000 }, (_, i) => ({ name: `pod-${i}`, namespace: "ns", status: "Running" }))
    );
    expect(screen.getByText("pod-0")).toBeTruthy();
    expect(screen.getAllByText(/^pod-/).length).toBeLessThan(100);
  });
});
