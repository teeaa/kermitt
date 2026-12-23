import { act, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { kubeApi } from "../../services/kubeApi";
import { DedicatedLogWindow } from "./DedicatedLogWindow";

vi.mock("../../services/kubeApi", () => ({
  kubeApi: {
    startAndSubscribeLogStream: vi.fn(),
    stopLogStream: vi.fn(),
    subscribeToResourceChanges: vi.fn(() => () => {}),
    getContainerDetails: vi.fn(),
    getPods: vi.fn(),
  },
}));

const streams = ["web-1", "web-2"].map((podName) => ({ namespace: "shop", podName, containerName: "app" }));

beforeEach(() => {
  vi.mocked(kubeApi.stopLogStream).mockResolvedValue(undefined as any);
  vi.mocked(kubeApi.getPods).mockResolvedValue([]);
  const params = new URLSearchParams({
    window: "log",
    title: "Combined (2 pods)",
    streams: JSON.stringify(streams),
    previous: "true",
  });
  window.history.replaceState(null, "", `/?${params}`);
});

afterEach(() => window.history.replaceState(null, "", "/"));

it("shows the previous logs of every pod it was opened for", async () => {
  vi.mocked(kubeApi.startAndSubscribeLogStream).mockImplementation(async ({ podName }, _onLine, onEnd) => {
    // Previous logs are complete, so the stream ends at once
    onEnd?.("eof", `stream-${podName}`);
    return { streamId: `stream-${podName}`, unsubscribe: () => {} };
  });
  await act(async () => render(<DedicatedLogWindow />));

  const requests = vi.mocked(kubeApi.startAndSubscribeLogStream).mock.calls.map(([request]) => request);
  expect(requests).toMatchObject(streams.map((s) => ({ ...s, previous: true, follow: false })));
  expect(screen.getByText("PREVIOUS")).toBeTruthy();
  expect(screen.queryByTitle("Live")).toBeNull();
});
