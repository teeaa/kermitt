import { ipc } from "../../../wailsjs/go/models";
import { ResourceChangeEvent, kubeApi } from "../../services/kubeApi";
import { LogTimeRange, getTimeRangeOption } from "../../utils/logExportAndTime";
import { ProcessedLogLine, createProcessedLogLine } from "../../utils/logParser";

/** How many pods one log view follows at once */
export const MAX_STREAMS = 25;

/** How many of `total` pods are followed, for a title */
export const podCountLabel = (total: number): string =>
  total > MAX_STREAMS ? `${MAX_STREAMS} of ${total} pods` : `${total} ${total === 1 ? "pod" : "pods"}`;

export interface LogSource {
  namespace: string;
  podName: string;
  containerName: string;
  color: string;
}

/** Starts the backend stream of one container. The stream can end before the promise resolves. */
export function startLogStream(
  { namespace, podName, containerName, color }: LogSource,
  {
    contextName,
    previous = false,
    timeRange = "default",
  }: { contextName: string; previous?: boolean; timeRange?: LogTimeRange },
  on: {
    line: (line: ProcessedLogLine) => void;
    end: (reason: string, streamId?: string) => void;
    error: (message: string, streamId?: string) => void;
  }
) {
  const range = getTimeRangeOption(timeRange);
  return kubeApi.startAndSubscribeLogStream(
    new ipc.LogStreamRequest({
      contextName,
      namespace,
      podName,
      containerName,
      follow: !previous,
      previous,
      timestamps: true,
      sinceSeconds: !previous && range.sinceSeconds ? range.sinceSeconds : undefined,
      allLines: !previous && Boolean(range.allLines),
    }),
    (payload) =>
      on.line(
        createProcessedLogLine({
          streamId: payload.streamId,
          namespace,
          podName,
          containerName: payload.containerName || containerName,
          timestamp: payload.timestamp,
          line: payload.line,
          isStderr: payload.isStderr,
          color,
        })
      ),
    on.end,
    (err, streamId) =>
      on.error(err?.error || err?.message || String(err || "Stream connection lost"), streamId)
  );
}

export const isPodGone = (event: ResourceChangeEvent): boolean =>
  event.resourceType === "pod" &&
  (event.action === "delete" ||
    event.phase === "Terminated" ||
    event.phase === "Failed" ||
    event.phase === "Completed");

/** The line shown in place of further logs when a pod is gone */
export function podGoneLine(
  namespace: string,
  podName: string,
  stream?: { streamId: string; containerName: string }
): ProcessedLogLine {
  const timestamp = new Date().toISOString();
  return createProcessedLogLine({
    streamId: stream?.streamId || "system",
    namespace,
    podName,
    containerName: stream?.containerName || "system",
    timestamp,
    line: `[SYSTEM] Pod "${podName}" terminated / deleted from cluster. Log stream disconnected at ${timestamp}.`,
    isStderr: false,
    color: "#f59e0b",
    isSystemBanner: true,
  });
}
