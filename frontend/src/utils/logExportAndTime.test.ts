import { afterEach, describe, expect, it, vi } from "vitest";
import {
  buildExportFilename,
  findNearestLogRowByTimestamp,
  formatLogsForExport,
  parseJumpTimestamp,
} from "./logExportAndTime";
import { createProcessedLogLine } from "./logParser";

function logLine(line: string, timestamp?: string, containerName = "app") {
  return createProcessedLogLine({
    streamId: "s1",
    namespace: "default",
    podName: "api-0",
    containerName,
    line,
    timestamp,
    isStderr: false,
    color: "#fff",
  });
}

afterEach(() => {
  vi.useRealTimers();
});

describe("formatLogsForExport", () => {
  const lines = [logLine("INFO one", "2026-01-01T10:00:00Z"), logLine('{"level":"warn","n":2}')];

  it("writes plain text with the requested columns", () => {
    expect(formatLogsForExport(lines, "log", { showPrefixes: true, showTimestamps: true })).toBe(
      '2026-01-01T10:00:00Z [api-0/app] INFO one\n[api-0/app] {"level":"warn","n":2}\n'
    );
    expect(formatLogsForExport(lines, "txt", { showPrefixes: false, showTimestamps: false })).toBe(
      'INFO one\n{"level":"warn","n":2}\n'
    );
  });

  it("writes JSON records, including any parsed payload", () => {
    const records = JSON.parse(
      formatLogsForExport(lines, "json", { showPrefixes: false, showTimestamps: false })
    );
    expect(records).toHaveLength(2);
    expect(records[0]).toMatchObject({ pod: "api-0", level: "INFO", line: "INFO one" });
    expect(records[0]).not.toHaveProperty("parsed");
    expect(records[1]).toMatchObject({ timestamp: null, parsed: { level: "warn", n: 2 } });
  });

  it("produces an empty file for no lines", () => {
    expect(formatLogsForExport([], "log", { showPrefixes: true, showTimestamps: true })).toBe("");
  });
});

describe("buildExportFilename", () => {
  it("removes characters that are unsafe in file names", () => {
    vi.useFakeTimers({ now: new Date("2026-01-02T03:04:05Z") });
    expect(buildExportFilename("../prod/api: web", "log")).toBe("..-prod-api-web-2026-01-02T03-04-05.log");
    expect(buildExportFilename("///", "json")).toBe("logs-2026-01-02T03-04-05.json");
  });
});

describe("parseJumpTimestamp", () => {
  const lines = [
    logLine("no timestamp"),
    logLine("first", "2026-01-15T14:00:00Z"),
    logLine("last", "2026-01-15T15:00:00Z"),
  ];
  const at = (iso: string) => Date.parse(iso);

  it.each([
    ["-5m", "2026-01-15T14:55:00Z"],
    ["-1h30m", "2026-01-15T13:30:00Z"],
    ["-45s", "2026-01-15T14:59:15Z"],
  ])("resolves %s against the newest line", (input, expected) => {
    expect(parseJumpTimestamp(input, lines)).toBe(at(expected));
  });

  it("falls back to the current time when no line has a timestamp", () => {
    vi.useFakeTimers({ now: at("2026-03-01T12:00:00Z") });
    expect(parseJumpTimestamp("-1h", [logLine("x")])).toBe(at("2026-03-01T11:00:00Z"));
  });

  // The suite runs in New York (UTC-5 in January), so 14:30 UTC is 09:30 on the user's clock.
  it("accepts a time of day in either UTC or local time, whichever is in the loaded range", () => {
    expect(parseJumpTimestamp("14:30", lines)).toBe(at("2026-01-15T14:30:00Z"));
    expect(parseJumpTimestamp("09:30", lines)).toBe(at("2026-01-15T14:30:00Z"));
  });

  it("honours an explicit Z and fractional seconds", () => {
    expect(parseJumpTimestamp("09:30:05.5Z", lines)).toBe(at("2026-01-15T09:30:05.500Z"));
  });

  it("accepts full timestamps", () => {
    expect(parseJumpTimestamp("2026-01-15T14:10:00Z", lines)).toBe(at("2026-01-15T14:10:00Z"));
  });

  it.each(["", "   ", "25:00", "12:60", "-", "yesterday"])("rejects %j", (input) => {
    expect(parseJumpTimestamp(input, lines)).toBeNull();
  });
});

describe("findNearestLogRowByTimestamp", () => {
  const lines = [
    logLine("a", "2026-01-15T14:00:00Z"),
    logLine("untimed"),
    logLine("b", "2026-01-15T14:10:00Z"),
  ];

  it("picks the first line at or after the target", () => {
    expect(findNearestLogRowByTimestamp(lines, Date.parse("2026-01-15T14:01:00Z"))).toBe(2);
    expect(findNearestLogRowByTimestamp(lines, Date.parse("2026-01-15T13:00:00Z"))).toBe(0);
  });

  it("falls back to the last timed line when the target is past the end", () => {
    expect(findNearestLogRowByTimestamp(lines, Date.parse("2026-01-15T20:00:00Z"))).toBe(2);
  });

  it("returns -1 when nothing has a timestamp", () => {
    expect(findNearestLogRowByTimestamp([logLine("x")], 0)).toBe(-1);
  });
});
