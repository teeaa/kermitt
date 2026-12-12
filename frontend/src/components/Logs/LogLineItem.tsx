import React, { useMemo } from "react";
import { AlertTriangle, Braces, Check, ChevronUp, Copy } from "lucide-react";
import {
  ExtractedJsonPayload,
  LogLevel,
  ProcessedLogLine,
  extractJsonPayload,
  getLogLevelStyles,
  tokenizeJson,
} from "../../utils/logParser";

export const STREAM_COLORS = [
  "#38bdf8", // sky-400
  "#34d399", // emerald-400
  "#fbbf24", // amber-400
  "#a78bfa", // violet-400
  "#f472b6", // pink-400
  "#2dd4bf", // teal-400
  "#fb923c", // orange-400
  "#c084fc", // purple-400
  "#4ade80", // green-400
  "#60a5fa", // blue-400
  "#e879f9", // fuchsia-400
  "#f87171", // red-400
];

export const getDeterministicColor = (name: string): string => {
  let hash = 0;
  for (let i = 0; i < name.length; i++) {
    hash = (hash << 5) - hash + name.charCodeAt(i);
    hash |= 0;
  }
  const index = Math.abs(hash) % STREAM_COLORS.length;
  return STREAM_COLORS[index];
};

export const formatErrorMessage = (rawError?: string): string => {
  if (!rawError) return "An unexpected error occurred while opening the log stream.";
  let cleaned = rawError;
  cleaned = cleaned.replace(/^failed to open log stream:\s*/i, "");
  cleaned = cleaned.replace(/^failed to open log stream for pod [^:]+:\s*/i, "");
  return cleaned.trim();
};

interface MatchTracker {
  current: number;
  activeTarget: number;
}

export function renderSearchHighlighted(
  text: string,
  colorClass: string,
  q: string,
  tracker?: MatchTracker
): React.ReactNode {
  if (!q) {
    return <span className={colorClass}>{text}</span>;
  }

  const textLower = text.toLowerCase();
  const parts: React.ReactNode[] = [];
  let lastIndex = 0;
  let pos = 0;

  while ((pos = textLower.indexOf(q, lastIndex)) !== -1) {
    if (pos > lastIndex) {
      parts.push(text.slice(lastIndex, pos));
    }

    const isCurrentMatch = tracker ? tracker.current === tracker.activeTarget : false;
    if (tracker) {
      tracker.current++;
    }

    parts.push(
      <mark
        key={`m-${pos}`}
        className={
          isCurrentMatch
            ? "bg-amber-400 text-slate-950 font-bold px-0.5 rounded-xs ring-2 ring-amber-300 shadow-sm"
            : "bg-amber-500/35 text-amber-200 px-0.5 rounded-xs font-semibold"
        }
      >
        {text.slice(pos, pos + q.length)}
      </mark>
    );

    lastIndex = pos + q.length;
  }

  if (lastIndex < text.length) {
    parts.push(text.slice(lastIndex));
  }

  return <span className={colorClass}>{parts}</span>;
}

function getJsonTokenColor(type: string, isExpanded: boolean): string {
  switch (type) {
    case "key":
      return "text-sky-300/90 font-medium";
    case "string":
      return "text-emerald-300/90";
    case "number":
      return "text-amber-300";
    case "boolean":
      return "text-violet-300 font-medium";
    case "null":
      return "text-violet-400/90 italic";
    case "punctuation":
      return isExpanded ? "text-slate-500" : "text-slate-400";
    default:
      return "text-slate-400";
  }
}

export function renderFormattedJsonCode(
  parsed: any,
  q: string,
  tracker?: MatchTracker
): React.ReactNode {
  const formattedStr = JSON.stringify(parsed, null, 2);
  const lines = formattedStr.split("\n");

  return lines.map((lineText, lineIdx) => {
    const tokens = tokenizeJson(lineText);
    return (
      <div key={`json-line-${lineIdx}`} className="whitespace-pre">
        {tokens.map((token, tokenIdx) => (
          <React.Fragment key={`token-${tokenIdx}`}>
            {renderSearchHighlighted(
              token.value,
              getJsonTokenColor(token.type, true),
              q,
              tracker
            )}
          </React.Fragment>
        ))}
      </div>
    );
  });
}

function renderLogLineContent(
  entry: ProcessedLogLine,
  jsonPayload: ExtractedJsonPayload | null,
  level: LogLevel,
  isExpanded: boolean,
  q: string,
  tracker?: MatchTracker
): React.ReactNode {
  const levelStyles = getLogLevelStyles(level);

  if (!jsonPayload) {
    return renderSearchHighlighted(entry.line, levelStyles.textClass, q, tracker);
  }

  const prefixColor =
    level === "ERROR"
      ? "text-rose-400 font-semibold"
      : level === "WARN"
      ? "text-amber-400 font-medium"
      : levelStyles.textClass;
  const suffixColor = prefixColor;

  if (isExpanded) {
    return (
      <span className="inline-flex items-center gap-1.5 flex-wrap">
        {jsonPayload.prefix &&
          renderSearchHighlighted(jsonPayload.prefix, prefixColor, q, tracker)}
        <span className="text-cyan-400/80 italic font-mono text-[11px]">
          {jsonPayload.jsonStr.length > 80
            ? `${jsonPayload.jsonStr.slice(0, 80)}...`
            : jsonPayload.jsonStr}
        </span>
        {jsonPayload.suffix &&
          renderSearchHighlighted(jsonPayload.suffix, suffixColor, q, tracker)}
      </span>
    );
  }

  const tokens = tokenizeJson(jsonPayload.jsonStr);

  return (
    <span>
      {jsonPayload.prefix &&
        renderSearchHighlighted(jsonPayload.prefix, prefixColor, q, tracker)}
      {tokens.map((token, idx) => (
        <React.Fragment key={`tok-${idx}`}>
          {renderSearchHighlighted(
            token.value,
            getJsonTokenColor(token.type, false),
            q,
            tracker
          )}
        </React.Fragment>
      ))}
      {jsonPayload.suffix &&
        renderSearchHighlighted(jsonPayload.suffix, suffixColor, q, tracker)}
    </span>
  );
}

export interface LogLineItemProps {
  entry: ProcessedLogLine;
  searchQuery: string;
  activeOccurrence: number;
  showPrefixes: boolean;
  showTimestamps: boolean;
  wrapLines: boolean;
  isExpanded: boolean;
  isJsonCopied: boolean;
  onToggleExpand: (lineId: string) => void;
  onCopyJson: (lineId: string, jsonStr: string) => void;
}

export const LogLineItem: React.FC<LogLineItemProps> = React.memo(
  ({
    entry,
    searchQuery,
    activeOccurrence,
    showPrefixes,
    showTimestamps,
    wrapLines,
    isExpanded,
    isJsonCopied,
    onToggleExpand,
    onCopyJson,
  }) => {
    const jsonPayload = useMemo(
      () => (entry.isJson ? extractJsonPayload(entry.raw ?? entry.line) : null),
      [entry.isJson, entry.raw, entry.line]
    );

    if (entry.isSystemBanner) {
      return (
        <div className="my-2 px-3 py-2.5 rounded-md bg-amber-500/10 border border-amber-500/30 text-amber-300 font-mono text-xs shadow-xs select-text leading-relaxed">
          <div className="text-amber-400 font-semibold mb-0.5 flex items-center space-x-1.5">
            <AlertTriangle className="w-3.5 h-3.5 text-amber-400 flex-shrink-0" />
            <span>[SYSTEM] Pod "{entry.podName}" terminated / deleted from cluster.</span>
          </div>
          <div className="text-amber-300/80 text-[11px]">
            Log stream disconnected at {entry.timestamp || new Date().toISOString()}.
          </div>
        </div>
      );
    }

    const tracker =
      activeOccurrence >= 0 ? { current: 0, activeTarget: activeOccurrence } : undefined;
    const level = entry.level;

    return (
      <div
        className={`flex flex-col px-1.5 py-0.5 rounded transition-colors border-l-2 ${
          level === "ERROR"
            ? "bg-rose-950/25 hover:bg-rose-950/35 border-rose-500/80"
            : level === "WARN"
            ? "bg-amber-950/15 hover:bg-amber-950/25 border-amber-500/80"
            : "hover:bg-slate-900/60 border-transparent"
        }`}
      >
        <div
          className={`flex items-start ${
            wrapLines ? "break-all whitespace-pre-wrap" : "whitespace-pre"
          }`}
        >
          {/* Colored Pod/Container Prefix Tag */}
          {showPrefixes && (
            <span
              className="select-none mr-2 font-bold flex-shrink-0"
              style={{
                color: entry.color,
                fontSize: "calc(var(--log-font-size, 12px) - 1px)",
              }}
            >
              [{entry.podName}
              {entry.containerName ? `/${entry.containerName}` : ""}]
            </span>
          )}

          {/* Timestamps */}
          {showTimestamps && entry.timestamp && (
            <span
              className="text-zinc-500 select-none mr-3 flex-shrink-0"
              style={{
                fontFamily: "var(--log-font-family, ui-monospace, monospace)",
                fontSize: "calc(var(--log-font-size, 12px) - 1px)",
              }}
            >
              {entry.timestamp}
            </span>
          )}

          {/* Inline Expand Toggle for JSON Payload */}
          {jsonPayload && (
            <button
              type="button"
              onClick={(e) => {
                e.stopPropagation();
                onToggleExpand(entry.id);
              }}
              title={isExpanded ? "Collapse JSON payload" : "Pretty-print JSON payload"}
              className={`inline-flex items-center gap-0.5 px-1 py-0.2 rounded text-[10px] font-mono select-none flex-shrink-0 mr-1.5 transition-colors cursor-pointer border ${
                isExpanded
                  ? "bg-cyan-950 text-cyan-300 border-cyan-700 shadow-xs"
                  : "bg-slate-900 hover:bg-slate-800 text-slate-400 hover:text-cyan-300 border-slate-700/80"
              }`}
            >
              <Braces className="w-2.5 h-2.5" />
              <span>{isExpanded ? "collapse" : "{}"}</span>
            </button>
          )}

          {/* Log Line Payload */}
          <div className="flex-1 min-w-0">
            {renderLogLineContent(entry, jsonPayload, level, isExpanded, searchQuery, tracker)}
          </div>
        </div>

        {/* Expanded Formatted JSON View */}
        {jsonPayload && isExpanded && (
          <div className="mt-1.5 mb-1 ml-4 p-2 rounded bg-slate-950/90 border border-slate-800/90 font-mono text-xs select-text shadow-lg">
            <div className="flex items-center justify-between pb-1.5 mb-1.5 border-b border-slate-800/80 text-[10px] text-slate-400">
              <div className="flex items-center space-x-1.5 font-medium text-slate-300">
                <Braces className="w-3.5 h-3.5 text-cyan-400" />
                <span>Formatted JSON</span>
                <span className="text-slate-500">
                  (
                  {typeof jsonPayload.parsed === "object" && jsonPayload.parsed
                    ? Object.keys(jsonPayload.parsed).length
                    : 0}{" "}
                  fields)
                </span>
              </div>
              <div className="flex items-center space-x-1.5">
                <button
                  type="button"
                  onClick={(e) => {
                    e.stopPropagation();
                    onCopyJson(entry.id, JSON.stringify(jsonPayload.parsed, null, 2));
                  }}
                  title="Copy JSON to clipboard"
                  className="flex items-center space-x-1 px-1.5 py-0.5 rounded bg-slate-900 hover:bg-slate-800 border border-slate-700/80 text-slate-300 hover:text-white transition-colors cursor-pointer"
                >
                  {isJsonCopied ? (
                    <>
                      <Check className="w-3 h-3 text-emerald-400" />
                      <span className="text-emerald-300 font-medium">Copied!</span>
                    </>
                  ) : (
                    <>
                      <Copy className="w-3 h-3" />
                      <span>Copy JSON</span>
                    </>
                  )}
                </button>
                <button
                  type="button"
                  onClick={(e) => {
                    e.stopPropagation();
                    onToggleExpand(entry.id);
                  }}
                  title="Collapse formatted view"
                  className="p-0.5 rounded hover:bg-slate-800 text-slate-400 hover:text-slate-200 transition-colors cursor-pointer"
                >
                  <ChevronUp className="w-3.5 h-3.5" />
                </button>
              </div>
            </div>

            {/* Indentation guide and formatted syntax highlighted code */}
            <div className="pl-3 border-l-2 border-cyan-500/30 overflow-x-auto space-y-0.5 font-mono text-xs leading-relaxed">
              {renderFormattedJsonCode(jsonPayload.parsed, searchQuery, tracker)}
            </div>
          </div>
        )}
      </div>
    );
  }
);

LogLineItem.displayName = "LogLineItem";
