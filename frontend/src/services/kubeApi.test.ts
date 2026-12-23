import { Mock, beforeEach, describe, expect, it, vi } from "vitest";
import * as KubeBridge from "../../wailsjs/go/ipc/KubeBridge";
import { LogPayload, kubeApi } from "./kubeApi";

const listeners = vi.hoisted(() => new Map<string, Set<(data: unknown) => void>>());

vi.mock("../../wailsjs/go/ipc/KubeBridge", () => ({
  StartLogStream: vi.fn(),
  DeletePod: vi.fn(),
  ExecWrite: vi.fn(),
}));

vi.mock("../../wailsjs/runtime/runtime", () => ({
  EventsOn: (name: string, callback: (data: unknown) => void) => {
    if (!listeners.has(name)) listeners.set(name, new Set());
    listeners.get(name)!.add(callback);
    return () => listeners.get(name)!.delete(callback);
  },
}));

const emit = (name: string, data: unknown) => listeners.get(name)?.forEach((callback) => callback(data));
const emitLine = (streamId: string, line: string) => emit("k8s:log:data", [{ streamId, line }]);
const listenerCount = () => [...listeners.values()].reduce((n, set) => n + set.size, 0);

const startLogStream = KubeBridge.StartLogStream as unknown as Mock<() => Promise<string>>;
const request = { podName: "api-0" } as any;

beforeEach(() => {
  vi.spyOn(console, "debug").mockImplementation(() => {});
  vi.spyOn(console, "error").mockImplementation(() => {});
});

describe("startAndSubscribeLogStream", () => {
  it("delivers lines sent before the stream id was known, in order and before live ones", async () => {
    startLogStream.mockImplementation(async () => {
      emitLine("s1", "early 1");
      emitLine("s2", "someone else's");
      emitLine("s1", "early 2");
      return "s1";
    });
    const lines: string[] = [];
    const { unsubscribe } = await kubeApi.startAndSubscribeLogStream(request, (p: LogPayload) =>
      lines.push(p.line)
    );
    emitLine("s1", "live");
    emitLine("s2", "still someone else's");
    expect(lines).toEqual(["early 1", "early 2", "live"]);
    unsubscribe();
  });

  it("reports a stream that ended before it was subscribed", async () => {
    startLogStream.mockImplementation(async () => {
      emitLine("s1", "only line");
      emit("k8s:log:end", { streamId: "s1", reason: "completed" });
      return "s1";
    });
    const onEnd = vi.fn();
    const { unsubscribe } = await kubeApi.startAndSubscribeLogStream(request, () => {}, onEnd);
    expect(onEnd).toHaveBeenCalledExactlyOnceWith("completed", "s1");
    unsubscribe();
  });

  it("passes on the most detailed error text available", async () => {
    startLogStream.mockResolvedValue("s1");
    const onError = vi.fn();
    const { unsubscribe } = await kubeApi.startAndSubscribeLogStream(request, () => {}, undefined, onError);
    emit("k8s:log:error", { streamId: "s1", error: { message: "failed", details: "container not found" } });
    expect(onError.mock.calls[0][0].message).toBe("container not found");
    unsubscribe();
  });

  it("stops delivering after unsubscribe and leaves no listeners behind", async () => {
    startLogStream.mockResolvedValue("s1");
    const onLine = vi.fn();
    const { unsubscribe } = await kubeApi.startAndSubscribeLogStream(request, onLine);
    unsubscribe();
    emitLine("s1", "late");
    expect(onLine).not.toHaveBeenCalled();
    expect(listenerCount()).toBe(0);
  });

  it("cleans up when the stream cannot be started", async () => {
    startLogStream.mockRejectedValue(new Error("forbidden"));
    await expect(kubeApi.startAndSubscribeLogStream(request, () => {})).rejects.toThrow("forbidden");
    startLogStream.mockResolvedValue("");
    await expect(kubeApi.startAndSubscribeLogStream(request, () => {})).rejects.toThrow("api-0");
    expect(listenerCount()).toBe(0);
  });
});

describe("deletePod", () => {
  it("uses the pod's own grace period unless a force delete (0) is requested", async () => {
    await kubeApi.deletePod("prod", "ns", "api-0");
    await kubeApi.deletePod("prod", "ns", "api-0", 0);
    expect(vi.mocked(KubeBridge.DeletePod).mock.calls).toEqual([
      ["prod", "ns", "api-0", null],
      ["prod", "ns", "api-0", 0],
    ]);
  });

  it("surfaces failures instead of swallowing them", async () => {
    vi.mocked(KubeBridge.DeletePod).mockRejectedValue(new Error("forbidden"));
    await expect(kubeApi.deletePod("prod", "ns", "api-0")).rejects.toThrow("forbidden");
  });
});

describe("execWrite", () => {
  it("sends the next input only after the previous one arrived, even if that one failed", async () => {
    vi.mocked(KubeBridge.ExecWrite).mockReset();
    let rejectFirst!: (err: Error) => void;
    (KubeBridge.ExecWrite as unknown as Mock<() => Promise<void>>)
      .mockReturnValueOnce(new Promise((_, reject) => (rejectFirst = reject)))
      .mockResolvedValue(undefined);
    const first = kubeApi.execWrite("e1", "l");
    const second = kubeApi.execWrite("e1", "s");
    await Promise.resolve();
    await Promise.resolve();
    expect(KubeBridge.ExecWrite).toHaveBeenCalledTimes(1);
    rejectFirst(new Error("closed"));
    await expect(first).rejects.toThrow("closed");
    await second;
    expect(vi.mocked(KubeBridge.ExecWrite).mock.calls).toEqual([["e1", "l"], ["e1", "s"]]);
  });
});
