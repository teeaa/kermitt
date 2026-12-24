import React, { useEffect, useRef, useState, useCallback } from "react";
import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import "@xterm/xterm/css/xterm.css";
import { kubeApi } from "../../services/kubeApi";
import { TriangleAlert } from "lucide-react";

export interface ExecDrawerTabProps {
  contextName: string;
  namespace: string;
  podName: string;
  containerName?: string;
  isActive: boolean;
  onStatusChange?: (status: "connecting" | "live" | "ended" | "error", errorMessage?: string) => void;
}

export const ExecDrawerTab: React.FC<ExecDrawerTabProps> = ({
  contextName,
  namespace,
  podName,
  containerName,
  isActive,
  onStatusChange,
}) => {
  const terminalRef = useRef<HTMLDivElement>(null);
  const termInstanceRef = useRef<Terminal | null>(null);
  const fitAddonRef = useRef<FitAddon | null>(null);
  const sessionIdRef = useRef<string | null>(null);
  const unsubscribeRef = useRef<(() => void) | null>(null);
  const startedRef = useRef<boolean>(false);

  const onStatusChangeRef = useRef(onStatusChange);
  onStatusChangeRef.current = onStatusChange;

  const [sessionStatus, setSessionStatus] = useState<"connecting" | "live" | "ended" | "error">("connecting");
  const [errorMessage, setErrorMessage] = useState<string | null>(null);
  const [sessionRestartCounter, setSessionRestartCounter] = useState(0);

  // Helper to read current computed CSS variables from DOM root
  const getThemeOptions = useCallback(() => {
    if (typeof window === "undefined") {
      return {
        bg: "#05080f",
        fontFamily: "ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace",
        fontSize: 12,
      };
    }
    const computed = getComputedStyle(document.documentElement);
    const bg = computed.getPropertyValue("--terminal-bg").trim() || "#05080f";
    const fontFamily =
      computed.getPropertyValue("--log-font-family").trim() ||
      "ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace";
    const rawFontSize = parseInt(computed.getPropertyValue("--log-font-size"), 10);
    const fontSize = !isNaN(rawFontSize) && rawFontSize >= 9 && rawFontSize <= 24 ? rawFontSize : 12;

    return { bg, fontFamily, fontSize };
  }, []);

  // Main interactive session lifecycle
  useEffect(() => {
    if (!terminalRef.current) return;
    if (startedRef.current) return;
    startedRef.current = true;

    let isDisposed = false;
    let currentSessionId: string | null = null;
    const { bg, fontFamily, fontSize } = getThemeOptions();

    const term = new Terminal({
      cursorBlink: true,
      cursorStyle: "block",
      fontFamily,
      fontSize,
      lineHeight: 1.25,
      theme: {
        background: bg,
        foreground: "#e2e8f0",
        cursor: "#38bdf8",
        cursorAccent: bg,
        selectionBackground: "rgba(56, 189, 248, 0.35)",
        black: "#1e293b",
        red: "#f87171",
        green: "#34d399",
        yellow: "#fbbf24",
        blue: "#38bdf8",
        magenta: "#c084fc",
        cyan: "#22d3ee",
        white: "#f8fafc",
        brightBlack: "#475569",
        brightRed: "#fca5a5",
        brightGreen: "#6ee7b7",
        brightYellow: "#fde047",
        brightBlue: "#7dd3fc",
        brightMagenta: "#d8b4fe",
        brightCyan: "#67e8f9",
        brightWhite: "#ffffff",
      },
      convertEol: true,
      allowTransparency: true,
    });

    const fitAddon = new FitAddon();
    term.loadAddon(fitAddon);
    term.open(terminalRef.current);
    // The terminal takes Tab for itself, so this is the keyboard's way out of it
    term.attachCustomKeyEventHandler((e) => {
      if (e.key !== "F6" || !e.shiftKey) return true;
      document.querySelector<HTMLElement>('[data-log-drawer] [role="tab"][aria-selected="true"]')?.focus();
      return false;
    });

    termInstanceRef.current = term;
    fitAddonRef.current = fitAddon;

    try {
      fitAddon.fit();
    } catch {}

    setSessionStatus("connecting");
    setErrorMessage(null);
    onStatusChangeRef.current?.("connecting");

    const initialCols = term.cols || 80;
    const initialRows = term.rows || 24;

    const init = async () => {
      try {
        const id = await kubeApi.startPodExec({
          contextName,
          namespace,
          podName,
          containerName,
          cols: initialCols,
          rows: initialRows,
        });

        if (isDisposed) {
          kubeApi.stopPodExec(id).catch(() => {});
          return;
        }

        currentSessionId = id;
        sessionIdRef.current = id;
        setSessionStatus("live");
        onStatusChangeRef.current?.("live");

        // Transmit user keystrokes into remote stdin
        const dataDisposable = term.onData((data) => {
          if (sessionIdRef.current) {
            kubeApi.execWrite(sessionIdRef.current, data).catch((err) => {
              console.error("[EXEC] Failed to write stdin:", err);
            });
          }
        });

        // Subscribe to live Wails events
        const unsubscribe = kubeApi.subscribeToExec(
          id,
          (chunk) => {
            term.write(chunk);
          },
          (exitPayload) => {
            console.info("[EXEC] Session exit event received:", exitPayload);
            const exitErr = exitPayload.error;
            if (exitErr || exitPayload.exitCode === 127) {
              const displayErr = exitErr || "The container has no shell (exit code 127)";
              setErrorMessage(displayErr);
              setSessionStatus("error");
              onStatusChangeRef.current?.("error", displayErr);
              if (exitErr) {
                term.writeln(`\r\n\x1b[1;31m${exitErr}\x1b[0m`);
              }
            } else {
              setSessionStatus("ended");
              onStatusChangeRef.current?.("ended");
              term.writeln(`\r\n\x1b[90mExit code ${exitPayload.exitCode}\x1b[0m`);
            }
          }
        );

        unsubscribeRef.current = () => {
          dataDisposable.dispose();
          unsubscribe();
        };

        if (term.cols && term.rows) {
          kubeApi.execResize(id, term.cols, term.rows).catch(() => {});
        }

        term.focus();
      } catch (err: any) {
        if (isDisposed) return;
        const msg = err?.message || String(err) || "The shell could not be started";
        setErrorMessage(msg);
        setSessionStatus("error");
        onStatusChangeRef.current?.("error", msg);
        term.writeln(`\x1b[1;31m${msg}\x1b[0m`);
      }
    };

    init();

    // Auto-fit terminal on container dimension changes
    let resizeTimer: any = null;
    const resizeObserver = new ResizeObserver(() => {
      clearTimeout(resizeTimer);
      resizeTimer = setTimeout(() => {
        if (isDisposed || !fitAddonRef.current || !termInstanceRef.current) return;
        try {
          fitAddonRef.current.fit();
          const cols = termInstanceRef.current.cols;
          const rows = termInstanceRef.current.rows;
          if (sessionIdRef.current && cols > 0 && rows > 0) {
            kubeApi.execResize(sessionIdRef.current, cols, rows).catch(() => {});
          }
        } catch {}
      }, 50);
    });

    if (terminalRef.current) {
      resizeObserver.observe(terminalRef.current);
    }

    return () => {
      isDisposed = true;
      startedRef.current = false;
      clearTimeout(resizeTimer);
      resizeObserver.disconnect();

      if (unsubscribeRef.current) {
        unsubscribeRef.current();
        unsubscribeRef.current = null;
      }

      if (currentSessionId) {
        const idToStop = currentSessionId;
        currentSessionId = null;
        sessionIdRef.current = null;
        kubeApi.stopPodExec(idToStop).catch(() => {});
      }

      term.dispose();
      termInstanceRef.current = null;
      fitAddonRef.current = null;
    };
  }, [contextName, namespace, podName, containerName, sessionRestartCounter, getThemeOptions]);

  // Focus and refit when tab becomes active
  useEffect(() => {
    if (isActive && fitAddonRef.current && termInstanceRef.current) {
      setTimeout(() => {
        try {
          fitAddonRef.current?.fit();
          // Someone moving between tabs with the arrow keys must be able to go on to the next one
          if (!document.activeElement?.matches('[role="tab"]:focus-visible')) termInstanceRef.current?.focus();
        } catch {}
      }, 30);
    }
  }, [isActive]);

  return (
    <div className="relative w-full h-full flex flex-col bg-terminal overflow-hidden text-xs">
      {(sessionStatus === "error" || sessionStatus === "ended") && (
        <div
          role="alert"
          className={`px-3 py-1.5 flex items-center justify-between gap-3 flex-shrink-0 ${
            sessionStatus === "error" ? "bg-rose-950 text-rose-300" : "bg-slate-900 text-slate-300"
          }`}
        >
          <span className="flex items-center gap-2 min-w-0">
            {sessionStatus === "error" && <TriangleAlert className="w-4 h-4 flex-shrink-0" aria-hidden />}
            <span className="break-words min-w-0">
              {sessionStatus === "error" ? `The shell failed: ${errorMessage}` : "You left the shell"}
            </span>
          </span>
          <button type="button" onClick={() => setSessionRestartCounter((prev) => prev + 1)} className="btn btn-sm">
            Open a new shell
          </button>
        </div>
      )}

      <div
        ref={terminalRef}
        data-log-drawer="true"
        className="w-full flex-1 p-2 overflow-hidden select-text relative"
        style={{ backgroundColor: "var(--terminal-bg)" }}
      />
    </div>
  );
};
