/**
 * Client manager for off-thread log filtering via Web Worker.
 *
 * Provides request ID sequencing, stale request rejection, and graceful fallback
 * to main-thread synchronous filtering when workers are not supported.
 */

interface PendingRequest {
  query: string;
  lines: string[];
  resolve: (indices: number[] | null) => void;
}

function filterOnMainThread(query: string, lines: string[]): number[] {
  const matches: number[] = [];
  const len = lines.length;
  for (let i = 0; i < len; i++) {
    if (lines[i].includes(query)) {
      matches.push(i);
    }
  }
  return matches;
}

class LogFilterWorkerClient {
  private worker: Worker | null = null;
  private requestId = 0;
  private pending = new Map<number, PendingRequest>();
  private isSupported = typeof window !== "undefined" && typeof Worker !== "undefined";

  constructor() {
    this.initWorker();
  }

  private initWorker() {
    if (!this.isSupported) return;
    try {
      this.worker = new Worker(
        new URL("../workers/logFilter.worker.ts", import.meta.url),
        { type: "module" }
      );

      this.worker.onmessage = (
        event: MessageEvent<{ id: number; indices: Int32Array | null }>
      ) => {
        const { id, indices } = event.data;
        const request = this.pending.get(id);
        if (request) {
          this.pending.delete(id);
          request.resolve(indices ? Array.from(indices) : null);
        }
      };

      this.worker.onerror = (err) => {
        console.warn(
          "[LogWorker] Web Worker error, falling back to main-thread filtering:",
          err
        );
        this.fallBackToMainThread();
      };
    } catch (err) {
      console.warn(
        "[LogWorker] Unable to initialize worker, falling back to main thread:",
        err
      );
      this.worker = null;
    }
  }

  /** Drops the broken worker and answers the requests it left waiting. */
  private fallBackToMainThread() {
    this.worker?.terminate();
    this.worker = null;
    const requests = [...this.pending.values()];
    this.pending.clear();
    for (const { query, lines, resolve } of requests) {
      resolve(filterOnMainThread(query, lines));
    }
  }

  /**
   * Filters pre-lowercased line strings against query.
   * If worker is active, executes off-thread; otherwise falls back to main-thread.
   */
  public filter(query: string, lines: string[]): Promise<number[] | null> {
    const q = query ? query.trim().toLowerCase() : "";
    if (!q || !lines || lines.length === 0) {
      return Promise.resolve(null);
    }

    const currentId = ++this.requestId;

    if (this.worker) {
      return new Promise<number[] | null>((resolve) => {
        this.pending.set(currentId, { query: q, lines, resolve });
        this.worker!.postMessage({ id: currentId, query: q, lines });
      });
    }

    // Synchronous fallback
    return Promise.resolve(filterOnMainThread(q, lines));
  }

  public terminate() {
    if (this.worker) {
      this.worker.terminate();
      this.worker = null;
    }
    this.pending.clear();
  }
}

export const logFilterWorkerClient = new LogFilterWorkerClient();
