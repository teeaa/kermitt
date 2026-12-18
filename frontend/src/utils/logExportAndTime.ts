import { ProcessedLogLine, extractJsonPayload } from "./logParser";

export type LogTimeRange = "default" | "5m" | "15m" | "1h" | "since_restart";

export interface LogTimeRangeOption {
  id: LogTimeRange;
  label: string;
  shortLabel: string;
  sinceSeconds?: number;
  allLines?: boolean;
  description: string;
}

export const LOG_TIME_RANGE_OPTIONS: LogTimeRangeOption[] = [
  {
    id: "default",
    label: "Last 500 lines",
    shortLabel: "500 lines",
    description: "Default tail of the most recent 500 log lines",
  },
  {
    id: "5m",
    label: "Last 5m",
    shortLabel: "5m",
    sinceSeconds: 300,
    description: "Logs from the past 5 minutes",
  },
  {
    id: "15m",
    label: "Last 15m",
    shortLabel: "15m",
    sinceSeconds: 900,
    description: "Logs from the past 15 minutes",
  },
  {
    id: "1h",
    label: "Last 1h",
    shortLabel: "1h",
    sinceSeconds: 3600,
    description: "Logs from the past 1 hour",
  },
  {
    id: "since_restart",
    label: "Since restart",
    shortLabel: "Since restart",
    allLines: true,
    description: "All available logs since the container started / restarted",
  },
];

export function getTimeRangeOption(id: LogTimeRange): LogTimeRangeOption {
  return LOG_TIME_RANGE_OPTIONS.find((o) => o.id === id) || LOG_TIME_RANGE_OPTIONS[0];
}

export type LogExportFormat = "log" | "json" | "txt";

/**
 * Formats the currently visible (filtered / multiplexed) log lines into .log, .json, or .txt.
 */
export function formatLogsForExport(
  lines: ProcessedLogLine[],
  format: LogExportFormat,
  opts: { showPrefixes: boolean; showTimestamps: boolean }
): string {
  if (format === "json") {
    const records = lines.map((entry) => {
      const jsonPayload = entry.isJson ? extractJsonPayload(entry.raw ?? entry.line) : null;
      return {
        timestamp: entry.timestamp || null,
        namespace: entry.namespace,
        pod: entry.podName,
        container: entry.containerName,
        level: entry.level,
        isStderr: entry.isStderr,
        line: entry.raw ?? entry.line,
        ...(jsonPayload?.parsed ? { parsed: jsonPayload.parsed } : {}),
      };
    });
    return JSON.stringify(records, null, 2) + "\n";
  }

  return (
    lines
      .map((entry) => {
        const parts: string[] = [];
        if (opts.showTimestamps && entry.timestamp) {
          parts.push(entry.timestamp);
        }
        if (opts.showPrefixes && entry.podName) {
          const cont = entry.containerName ? `/${entry.containerName}` : "";
          parts.push(`[${entry.podName}${cont}]`);
        }
        parts.push(entry.raw ?? entry.line);
        return parts.join(" ");
      })
      .join("\n") + (lines.length > 0 ? "\n" : "")
  );
}

/**
 * Builds a clean default export filename for a log view.
 */
export function buildExportFilename(targetName: string, format: LogExportFormat): string {
  const safeTarget = (targetName || "kermitt-logs")
    .replace(/[^a-zA-Z0-9._-]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, 64);
  const stamp = new Date().toISOString().replace(/[:.]/g, "-").slice(0, 19);
  return `${safeTarget || "logs"}-${stamp}.${format}`;
}

function getLineTimestampMs(line: ProcessedLogLine): number | null {
  if (!line.timestamp) return null;
  const ms = Date.parse(line.timestamp);
  return isNaN(ms) ? null : ms;
}

/**
 * Parses flexible user jump-to-timestamp input into epoch milliseconds:
 * - Relative offsets: `-5m`, `-30s`, `-1h`, `-1h30m`
 * - Time-of-day: `14:32`, `14:32:05`, `14:32:05.123` (resolved against loaded log date)
 * - ISO / RFC3339 or `YYYY-MM-DD HH:MM:SS`
 */
export function parseJumpTimestamp(
  input: string,
  lines: ProcessedLogLine[]
): number | null {
  const raw = input.trim();
  if (!raw) return null;

  // Determine anchor timestamp from loaded logs (latest timestamp, fallback to now)
  let latestMs: number | null = null;
  let earliestMs: number | null = null;
  for (let i = lines.length - 1; i >= 0; i--) {
    const ms = getLineTimestampMs(lines[i]);
    if (ms !== null) {
      latestMs = ms;
      break;
    }
  }
  for (let i = 0; i < lines.length; i++) {
    const ms = getLineTimestampMs(lines[i]);
    if (ms !== null) {
      earliestMs = ms;
      break;
    }
  }
  const anchorMs = latestMs ?? Date.now();

  // 1. Relative offset like -5m, -30s, -1h, -2m30s
  const relMatch = raw.match(/^-?\s*(?:(\d+)h)?\s*(?:(\d+)m)?\s*(?:(\d+)s)?$/i);
  if (raw.startsWith("-") && relMatch && (relMatch[1] || relMatch[2] || relMatch[3])) {
    const hours = parseInt(relMatch[1] || "0", 10);
    const mins = parseInt(relMatch[2] || "0", 10);
    const secs = parseInt(relMatch[3] || "0", 10);
    const deltaMs = ((hours * 3600) + (mins * 60) + secs) * 1000;
    return anchorMs - deltaMs;
  }

  // 2. Time-of-day only: HH:MM or HH:MM:SS(.mmm)
  const timeOnlyMatch = raw.match(/^(\d{1,2}):(\d{2})(?::(\d{2})(?:\.(\d{1,3}))?)?(Z)?$/i);
  if (timeOnlyMatch) {
    const hh = parseInt(timeOnlyMatch[1], 10);
    const mm = parseInt(timeOnlyMatch[2], 10);
    const ss = parseInt(timeOnlyMatch[3] || "0", 10);
    const frac = timeOnlyMatch[4] ? parseInt(timeOnlyMatch[4].padEnd(3, "0"), 10) : 0;
    const explicitUtc = Boolean(timeOnlyMatch[5]);

    if (hh > 23 || mm > 59 || ss > 59) return null;

    const anchorDate = new Date(anchorMs);
    const utcCandidate = Date.UTC(
      anchorDate.getUTCFullYear(),
      anchorDate.getUTCMonth(),
      anchorDate.getUTCDate(),
      hh,
      mm,
      ss,
      frac
    );

    if (explicitUtc) return utcCandidate;

    const localCandidate = new Date(
      anchorDate.getFullYear(),
      anchorDate.getMonth(),
      anchorDate.getDate(),
      hh,
      mm,
      ss,
      frac
    ).getTime();

    // Pick whichever candidate (UTC vs local) falls inside or closer to the loaded log range
    const midMs = earliestMs !== null ? (earliestMs + anchorMs) / 2 : anchorMs;
    const distUtc = Math.abs(utcCandidate - midMs);
    const distLocal = Math.abs(localCandidate - midMs);
    return distUtc <= distLocal ? utcCandidate : localCandidate;
  }

  // 3. Full ISO or YYYY-MM-DD HH:MM:SS
  const normalized = raw.includes(" ") && !raw.includes("T") ? raw.replace(" ", "T") : raw;
  const parsed = Date.parse(normalized);
  if (!isNaN(parsed)) {
    return parsed;
  }
  const parsedUtc = Date.parse(normalized + "Z");
  if (!isNaN(parsedUtc)) {
    return parsedUtc;
  }

  return null;
}

/**
 * Finds the nearest row index in visibleLines matching targetMs
 * (prefers the first line with timestamp >= targetMs, falling back to closest timestamp).
 */
export function findNearestLogRowByTimestamp(
  lines: ProcessedLogLine[],
  targetMs: number
): number {
  let firstAtOrAfter = -1;
  let closestIdx = -1;
  let closestDiff = Infinity;

  for (let i = 0; i < lines.length; i++) {
    const ms = getLineTimestampMs(lines[i]);
    if (ms === null) continue;
    const diff = Math.abs(ms - targetMs);
    if (diff < closestDiff) {
      closestDiff = diff;
      closestIdx = i;
    }
    if (firstAtOrAfter === -1 && ms >= targetMs) {
      firstAtOrAfter = i;
    }
  }

  if (firstAtOrAfter !== -1) {
    // If the line immediately before is much closer than firstAtOrAfter, check diff
    return firstAtOrAfter;
  }
  return closestIdx;
}
