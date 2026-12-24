import { act, fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";
import { ipc } from "../../../wailsjs/go/models";
import { kubeApi } from "../../services/kubeApi";
import { OpenLogWindow } from "../../../bindings/github.com/teeaa/kermitt/app";
import { LogDrawer } from "./LogDrawer";

vi.mock("../../services/kubeApi", () => ({
  kubeApi: {
    startAndSubscribeLogStream: vi.fn(),
    stopLogStream: vi.fn(),
    subscribeToResourceChanges: vi.fn(),
    getContainerDetails: vi.fn(),
  },
}));

vi.mock("../../../bindings/github.com/teeaa/kermitt/app", () => ({ OpenLogWindow: vi.fn() }));

const pod = (name: string) => ({ name, namespace: "shop", containers: ["app"] }) as ipc.PodSummary;
const pods = [pod("web-1"), pod("web-2")];

let deletePod: (name: string) => void;
let connect: Record<string, () => void>;
let end: Record<string, () => void>;

beforeEach(() => {
  vi.clearAllMocks();
  connect = {};
  end = {};
  vi.mocked(kubeApi.stopLogStream).mockResolvedValue(undefined as any);
  vi.mocked(kubeApi.getContainerDetails).mockResolvedValue([]);
  vi.mocked(kubeApi.subscribeToResourceChanges).mockImplementation((onChange) => {
    deletePod = (name) =>
      onChange({ resourceType: "pod", action: "delete", name, namespace: "shop" } as any);
    return () => {};
  });
  vi.mocked(kubeApi.startAndSubscribeLogStream).mockImplementation(
    ({ podName }, _onLine, onEnd) =>
      new Promise((resolve) => {
        end[podName] = () => onEnd?.("eof", `stream-${podName}`);
        connect[podName] = () =>
          resolve({ streamId: `stream-${podName}`, unsubscribe: () => {} });
      })
  );
});

it("ends a combined tab only when its last pod is gone", async () => {
  render(<LogDrawer pod={null} combinedPods={pods} onClose={() => {}} />);
  await act(async () => pods.forEach((p) => connect[p.name]()));

  // The log stream usually closes just before the deletion is reported
  await act(async () => end["web-1"]());
  await act(async () => deletePod("web-1"));
  expect(screen.getByText(/Pod "web-1" terminated/)).toBeTruthy();
  expect(screen.queryByText("Terminated")).toBeNull();
  expect(kubeApi.stopLogStream).not.toHaveBeenCalledWith("stream-web-2");

  await act(async () => deletePod("web-2"));
  expect(screen.getByText(/Pod "web-2" terminated/)).toBeTruthy();
  expect(screen.getByText("Terminated")).toBeTruthy();
});

it("stops a stream that connects after its drawer closed", async () => {
  const { unmount } = render(<LogDrawer pod={pods[0]} onClose={() => {}} />);
  unmount();
  await act(async () => connect["web-1"]());
  expect(kubeApi.stopLogStream).toHaveBeenCalledWith("stream-web-1");
});

it("stops a stream that connects after its tab closed", async () => {
  const { rerender } = render(<LogDrawer pod={pods[0]} onClose={() => {}} />);
  rerender(<LogDrawer pod={pods[1]} onClose={() => {}} />);
  fireEvent.click(screen.getAllByTitle("Close tab")[0]);
  await act(async () => pods.forEach((p) => connect[p.name]()));
  expect(vi.mocked(kubeApi.stopLogStream).mock.calls).toEqual([["stream-web-1"]]);
});

it("opens a closed combined tab again", async () => {
  const { rerender } = render(<LogDrawer pod={pods[0]} onClose={() => {}} />);
  rerender(<LogDrawer pod={null} combinedPods={pods} onClose={() => {}} />);
  fireEvent.click(screen.getAllByTitle("Close tab")[1]);
  expect(screen.queryByTitle("Combined (2 pods)")).toBeNull();

  rerender(<LogDrawer pod={null} combinedPods={[...pods]} onClose={() => {}} />);
  expect(screen.getByTitle("Combined (2 pods)")).toBeTruthy();
  // web-1 alone, and both pods twice
  expect(kubeApi.startAndSubscribeLogStream).toHaveBeenCalledTimes(5);
});

it("says how many of the pods are followed", () => {
  const many = Array.from({ length: 30 }, (_, i) => pod(`web-${i}`));
  render(<LogDrawer pod={null} combinedPods={many} activeContext="staging" onClose={() => {}} />);
  expect(screen.getByTitle("Combined (25 of 30 pods)")).toBeTruthy();
  expect(kubeApi.startAndSubscribeLogStream).toHaveBeenCalledTimes(25);
  expect(vi.mocked(kubeApi.startAndSubscribeLogStream).mock.calls[0][0].contextName).toBe("staging");
});

it("hands every stream to the new window", async () => {
  render(<LogDrawer pod={null} combinedPods={pods} onClose={() => {}} />);
  await act(async () => pods.forEach((p) => connect[p.name]()));
  fireEvent.click(screen.getByTitle(/^Display options/));
  await act(async () => fireEvent.click(screen.getByText("Open in new window")));
  expect(OpenLogWindow).toHaveBeenCalledWith(
    "Combined (2 pods)",
    pods.map((p) => ({ namespace: "shop", podName: p.name, containerName: "app" })),
    false
  );
});
