import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { kubeApi } from "../../services/kubeApi";
import { DedicatedLogWindow } from "./DedicatedLogWindow";

vi.mock("../../services/kubeApi", () => ({
  kubeApi: {
    startAndSubscribeLogStream: vi.fn(),
    stopLogStream: vi.fn(),
    subscribeToResourceChanges: vi.fn(() => () => {}),
    subscribeToContextChanges: vi.fn(() => () => {}),
    getContainerDetails: vi.fn(),
  },
}));

const streams = ["web-1", "web-2"].map((podName) => ({ namespace: "shop", podName, containerName: "app" }));

const open = (previous: boolean) => {
  const params = new URLSearchParams({
    window: "log",
    context: "staging",
    title: "Combined (2 pods)",
    streams: JSON.stringify(streams),
    previous: String(previous),
  });
  window.history.replaceState(null, "", `/?${params}`);
  return act(async () => render(<DedicatedLogWindow />));
};

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(kubeApi.stopLogStream).mockResolvedValue(undefined as any);
});

afterEach(() => window.history.replaceState(null, "", "/"));

it("shows the previous logs of every pod it was opened for", async () => {
  vi.mocked(kubeApi.startAndSubscribeLogStream).mockImplementation(async ({ podName }, _onLine, onEnd) => {
    // Previous logs are complete, so the stream ends at once
    onEnd?.("eof", `stream-${podName}`);
    return { streamId: `stream-${podName}`, unsubscribe: () => {} };
  });
  await open(true);

  const requests = vi.mocked(kubeApi.startAndSubscribeLogStream).mock.calls.map(([request]) => request);
  expect(requests).toMatchObject(streams.map((s) => ({ ...s, contextName: "staging", previous: true, follow: false })));
  expect(screen.getByText("Previous logs")).toBeTruthy();
  expect(screen.queryByText("Live")).toBeNull();
});

it("keeps its streams, and starts no others, while another context is active", async () => {
  vi.mocked(kubeApi.startAndSubscribeLogStream).mockImplementation(async ({ podName }) => ({
    streamId: `stream-${podName}`,
    unsubscribe: () => {},
  }));
  await open(false);
  const [switchContext] = vi.mocked(kubeApi.subscribeToContextChanges).mock.calls[0];
  const [changeResource] = vi.mocked(kubeApi.subscribeToResourceChanges).mock.calls[0];
  const deletePod = (context: string) =>
    act(async () => changeResource({ resourceType: "pod", action: "delete", name: "web-1", namespace: "shop", context }));
  const selectLast5Minutes = async () => {
    fireEvent.click(screen.getByTitle("Time range"));
    await act(async () => fireEvent.click(screen.getByText("Last 5m")));
  };

  await act(async () => switchContext("prod"));
  await selectLast5Minutes();
  await deletePod("prod");
  expect(screen.getByText(/These logs are in the context "staging"/)).toBeTruthy();
  expect(kubeApi.startAndSubscribeLogStream).toHaveBeenCalledTimes(2);
  expect(kubeApi.stopLogStream).not.toHaveBeenCalled();

  await act(async () => switchContext("staging"));
  await deletePod("staging");
  expect(kubeApi.stopLogStream).toHaveBeenCalledWith("stream-web-1");
  await selectLast5Minutes();
  expect(kubeApi.startAndSubscribeLogStream).toHaveBeenCalledTimes(4);
});
