import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const lines = ["get /healthz 200", "post /orders 500", "get /orders 200"];

async function loadClient() {
  vi.resetModules();
  return (await import("./logFilterWorkerClient")).logFilterWorkerClient;
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("without Web Worker support", () => {
  beforeEach(() => {
    vi.stubGlobal("Worker", undefined);
  });

  it("filters on the main thread, ignoring case and outer spaces", async () => {
    const client = await loadClient();
    expect(await client.filter("  /ORDERS ", lines)).toEqual([1, 2]);
    expect(await client.filter("nothing", lines)).toEqual([]);
  });

  it("returns null, meaning unfiltered, when there is nothing to search", async () => {
    const client = await loadClient();
    expect(await client.filter("  ", lines)).toBeNull();
    expect(await client.filter("x", [])).toBeNull();
  });
});

describe("with a Web Worker", () => {
  it("matches each response to its own request when they finish out of order", async () => {
    const sent: { id: number; query: string }[] = [];
    let worker!: { onmessage: (e: unknown) => void };
    vi.stubGlobal(
      "Worker",
      class {
        onmessage = () => {};
        constructor() {
          worker = this;
        }
        postMessage(msg: { id: number; query: string }) {
          sent.push(msg);
        }
      }
    );
    const client = await loadClient();

    const first = client.filter("get", lines);
    const second = client.filter("post", lines);
    worker.onmessage({ data: { id: sent[1].id, indices: new Int32Array([1]) } });
    worker.onmessage({ data: { id: sent[0].id, indices: new Int32Array([0, 2]) } });

    expect(await first).toEqual([0, 2]);
    expect(await second).toEqual([1]);
  });

  it("falls back to the main thread when the worker crashes", async () => {
    let worker!: { onerror: (e: unknown) => void };
    vi.stubGlobal(
      "Worker",
      class {
        onerror = () => {};
        constructor() {
          worker = this;
        }
        postMessage() {}
        terminate() {}
      }
    );
    vi.spyOn(console, "warn").mockImplementation(() => {});
    const client = await loadClient();

    const result = client.filter("get", lines);
    worker.onerror(new Event("error"));
    const timeout = new Promise((resolve) => setTimeout(resolve, 100, "never answered"));
    expect(await Promise.race([result, timeout])).toEqual([0, 2]);
    // Later searches must not go to the dead worker either
    expect(await client.filter("post", lines)).toEqual([1]);
  });
});
