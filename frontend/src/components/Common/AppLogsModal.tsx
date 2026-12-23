import React, { useState, useRef, useEffect, useMemo } from "react";
import { ArrowDown } from "lucide-react";
import { kubeApi } from "../../services/kubeApi";
import { EventsOn } from "../../../wailsjs/runtime/runtime";
import { CopyButton } from "./CopyButton";
import { Modal } from "./Modal";

export interface ParsedAppLog {
  id: string;
  raw: string;
  timestamp: string;
  level: "DEBUG" | "INFO" | "WARN" | "ERROR";
  message: string;
  attributes?: string;
}

const GO_ESCAPES: Record<string, string> = {
  a: "\x07",
  b: "\b",
  f: "\f",
  n: "\n",
  r: "\r",
  t: "\t",
  v: "\v",
};

/** Decodes the escapes Go's strconv.Quote writes, which slog uses for quoted values. */
function unescapeGoString(value: string): string {
  return value.replace(
    /\\(?:x([0-9a-f]{2})|u([0-9a-f]{4})|U([0-9a-f]{8})|(.))/g,
    (_, x, u, U, char) => {
      const hex = x ?? u ?? U;
      return hex ? String.fromCodePoint(parseInt(hex, 16)) : (GO_ESCAPES[char] ?? char);
    }
  );
}

export function parseAppLogLine(raw: string, index: number): ParsedAppLog {
  const id = `backend-log-${index}-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`;

  let level: ParsedAppLog["level"] = "INFO";
  let timestamp = "";
  let message = raw;
  let attributes = "";

  // 1. Extract timestamp: time=2026-09-07T12:34:56.789+01:00 or ISO timestamp
  const timeMatch = raw.match(/\btime=([^\s]+)/);
  if (timeMatch) {
    const rawTime = timeMatch[1].replace(/"/g, "");
    try {
      const d = new Date(rawTime);
      if (!isNaN(d.getTime())) {
        timestamp = d.toLocaleTimeString();
      } else {
        timestamp = rawTime.slice(11, 19) || rawTime;
      }
    } catch {
      timestamp = rawTime;
    }
  }

  // 2. Extract level: level=DEBUG, level=INFO, level=WARN, level=ERROR
  const levelMatch = raw.match(/\blevel=([A-Za-z]+)/i);
  if (levelMatch) {
    const lvl = levelMatch[1].toUpperCase();
    if (lvl === "DEBUG") level = "DEBUG";
    else if (lvl === "INFO") level = "INFO";
    else if (lvl === "WARN" || lvl === "WARNING") level = "WARN";
    else if (lvl === "ERROR" || lvl === "FATAL" || lvl === "PANIC") level = "ERROR";
  } else {
    // Check for standard prefix formats: [INFO], INFO:, etc.
    const altLevelMatch = raw.match(/\b(DEBUG|INFO|WARN(?:ING)?|ERROR)\b/i);
    if (altLevelMatch) {
      const lvl = altLevelMatch[1].toUpperCase();
      if (lvl === "DEBUG") level = "DEBUG";
      else if (lvl === "INFO") level = "INFO";
      else if (lvl.startsWith("WARN")) level = "WARN";
      else if (lvl === "ERROR") level = "ERROR";
    }
  }

  // 3. Extract msg="..." and trailing key-value attributes
  const msgMatch = raw.match(/\bmsg="((?:[^"\\]|\\.)*)"/);
  if (msgMatch) {
    message = unescapeGoString(msgMatch[1]);
    const afterMsg = raw.slice((msgMatch.index || 0) + msgMatch[0].length).trim();
    if (afterMsg) {
      attributes = afterMsg;
    }
  } else {
    // Look for unquoted msg=something
    const unquotedMsgMatch = raw.match(/\bmsg=([^\s]+)/);
    if (unquotedMsgMatch) {
      message = unquotedMsgMatch[1];
      const afterMsg = raw.slice((unquotedMsgMatch.index || 0) + unquotedMsgMatch[0].length).trim();
      if (afterMsg) {
        attributes = afterMsg;
      }
    }
  }

  return {
    id,
    raw,
    timestamp,
    level,
    message,
    attributes,
  };
}

const LEVEL_COLORS: Record<ParsedAppLog["level"], string> = {
  ERROR: "text-rose-400 font-semibold",
  WARN: "text-amber-400 font-semibold",
  INFO: "text-slate-400",
  DEBUG: "text-slate-500",
};

export const AppLogsModal: React.FC<{ onClose: () => void }> = ({ onClose }) => {
  const [logs, setLogs] = useState<ParsedAppLog[]>([]);
  const [loadError, setLoadError] = useState("");
  const [search, setSearch] = useState("");
  const [autoScroll, setAutoScroll] = useState(true);
  const logsContainerRef = useRef<HTMLDivElement>(null);

  // What was logged before the dialog opened
  useEffect(() => {
    kubeApi
      .getApplicationLogs()
      .then((lines) => setLogs((lines || []).map((line, idx) => parseAppLogLine(line, idx))))
      .catch((err) => setLoadError(err?.message || String(err)));
  }, []);

  useEffect(
    () =>
      EventsOn("app:log:entry", (line: string) => {
        if (typeof line !== "string") return;
        setLogs((prev) => [...prev, parseAppLogLine(line, prev.length)].slice(-1000));
      }),
    []
  );

  const scrollToBottom = () => {
    const el = logsContainerRef.current;
    if (el) el.scrollTop = el.scrollHeight;
  };

  useEffect(() => {
    if (autoScroll) scrollToBottom();
  }, [logs, autoScroll]);

  const handleScroll = () => {
    if (!logsContainerRef.current) return;
    const { scrollTop, scrollHeight, clientHeight } = logsContainerRef.current;
    setAutoScroll(scrollHeight - scrollTop - clientHeight < 40);
  };

  const filteredLogs = useMemo(() => {
    if (!search.trim()) return logs;
    const q = search.toLowerCase();
    return logs.filter(
      (l) =>
        l.raw.toLowerCase().includes(q) ||
        l.message.toLowerCase().includes(q) ||
        l.level.toLowerCase().includes(q) ||
        (l.attributes && l.attributes.toLowerCase().includes(q)) ||
        l.timestamp.toLowerCase().includes(q)
    );
  }, [logs, search]);

  const handleClear = async () => {
    await kubeApi.clearApplicationLogs();
    setLogs([]);
  };

  return (
    <Modal
      title="Application logs"
      size="lg"
      onClose={onClose}
      className="h-[80vh]"
      actions={<CopyButton text={filteredLogs.map((l) => l.raw).join("\n")} label="Copy logs" />}
      toolbar={
        <div className="px-5 pb-3 flex items-center gap-2">
          <input
            type="search"
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            aria-label="Search application logs"
            placeholder="Search application logs"
            className="field max-w-xs"
          />
          <button type="button" onClick={handleClear} disabled={logs.length === 0} className="btn btn-quiet ml-auto">
            Clear logs
          </button>
        </div>
      }
      bodyClassName="relative"
    >
      <div
        ref={logsContainerRef}
        onScroll={handleScroll}
        tabIndex={0}
        role="log"
        aria-live="off"
        aria-label="Application logs"
        className="h-full overflow-y-auto px-5 py-3 font-mono text-[12px] leading-relaxed bg-slate-950 select-text"
      >
        {filteredLogs.length === 0 ? (
          <p className="py-8 text-center text-slate-400 text-xs font-sans">
            {loadError
              ? `Could not load the logs: ${loadError}`
              : search.trim()
              ? `Nothing matches "${search.trim()}"`
              : "Nothing logged yet"}
          </p>
        ) : (
          filteredLogs.map((l) => (
            <div key={l.id} className="flex items-baseline gap-3">
              {l.timestamp && <span className="text-slate-500 whitespace-nowrap">{l.timestamp}</span>}
              <span className={`w-11 flex-shrink-0 ${LEVEL_COLORS[l.level]}`}>{l.level}</span>
              <span className="text-slate-200 break-all min-w-0">
                {l.message}
                {l.attributes && <span className="ml-2 text-slate-500">{l.attributes}</span>}
              </span>
            </div>
          ))
        )}
      </div>
      {!autoScroll && (
        <button type="button" onClick={scrollToBottom} className="btn absolute bottom-4 right-6 shadow-lg">
          <ArrowDown />
          Jump to latest
        </button>
      )}
    </Modal>
  );
};
