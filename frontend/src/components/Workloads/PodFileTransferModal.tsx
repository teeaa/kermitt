import React, { useState, useEffect, useCallback } from "react";
import {
  X,
  Upload,
  Download,
  FolderSync,
  Folder,
  File as FileIcon,
  FolderOpen,
  RefreshCw,
  ArrowUp,
  CheckCircle2,
  AlertCircle,
  Box,
  Loader2,
} from "lucide-react";
import { ipc } from "../../../wailsjs/go/models";
import { kubeApi } from "../../services/kubeApi";
import { HistoryInput } from "../Common/HistoryInput";

export interface PodFileTransferTarget {
  namespace: string;
  podName: string;
  containerName?: string;
  containers?: string[];
}

interface PodFileTransferModalProps {
  isOpen: boolean;
  target: PodFileTransferTarget | null;
  onClose: () => void;
  onToast?: (msg: string) => void;
}

interface TransferRecord {
  id: string;
  direction: "download" | "upload";
  remotePath: string;
  localPath: string;
  bytes: number;
  filesCount: number;
  durationMs: number;
}

function formatBytes(bytes: number): string {
  if (!bytes || bytes < 0) return "0 B";
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(2)} MB`;
  return `${(bytes / (1024 * 1024 * 1024)).toFixed(2)} GB`;
}

const QUICK_REMOTE_DIRS = ["/tmp", "/var/log", "/app", "/etc", "/"];

export const PodFileTransferModal: React.FC<PodFileTransferModalProps> = ({
  isOpen,
  target,
  onClose,
  onToast,
}) => {
  const [direction, setDirection] = useState<"download" | "upload">("download");
  const [containers, setContainers] = useState<string[]>([]);
  const [selectedContainer, setSelectedContainer] = useState<string>("");
  const [remotePath, setRemotePath] = useState<string>("/tmp/");
  const [localPath, setLocalPath] = useState<string>("");
  const [allowUploadDir, setAllowUploadDir] = useState<boolean>(false);

  // Container directory browser state
  const [browserOpen, setBrowserOpen] = useState<boolean>(false);
  const [browseDir, setBrowseDir] = useState<string>("/tmp");
  const [browseEntries, setBrowseEntries] = useState<ipc.PodFileEntry[]>([]);
  const [browseLoading, setBrowseLoading] = useState<boolean>(false);
  const [browseError, setBrowseError] = useState<string | null>(null);

  // Transfer execution state
  const [isTransferring, setIsTransferring] = useState<boolean>(false);
  const [transferError, setTransferError] = useState<string | null>(null);
  const [recentTransfers, setRecentTransfers] = useState<TransferRecord[]>([]);

  // Reset modal state when opened for a target
  useEffect(() => {
    if (!isOpen || !target) return;
    setTransferError(null);
    setBrowseError(null);
    setLocalPath("");

    const initialContainers = target.containers && target.containers.length > 0 ? target.containers : [];
    setContainers(initialContainers);
    setSelectedContainer(target.containerName || initialContainers[0] || "");

    if (initialContainers.length === 0) {
      kubeApi
        .getContainerDetails(target.namespace, target.podName)
        .then((details) => {
          const names = (details || []).map((d) => d.name);
          setContainers(names);
          setSelectedContainer((prev) => prev || target.containerName || names[0] || "");
        })
        .catch(() => {});
    }
  }, [isOpen, target]);

  // Escape key closes modal when not transferring
  useEffect(() => {
    if (!isOpen) return;
    const handleKey = (e: KeyboardEvent) => {
      if (e.key === "Escape" && !isTransferring) {
        onClose();
      }
    };
    window.addEventListener("keydown", handleKey);
    return () => window.removeEventListener("keydown", handleKey);
  }, [isOpen, isTransferring, onClose]);

  const loadDirectory = useCallback(
    async (dir: string) => {
      if (!target) return;
      const cleanDir = dir.trim() || "/";
      setBrowseLoading(true);
      setBrowseError(null);
      try {
        const entries = await kubeApi.listPodFiles(
          target.namespace,
          target.podName,
          selectedContainer,
          cleanDir
        );
        setBrowseDir(cleanDir);
        setBrowseEntries(entries);
      } catch (err: any) {
        setBrowseError(err?.details || err?.message || String(err));
        setBrowseEntries([]);
      } finally {
        setBrowseLoading(false);
      }
    },
    [target, selectedContainer]
  );

  const handleToggleBrowser = () => {
    const nextOpen = !browserOpen;
    setBrowserOpen(nextOpen);
    if (nextOpen) {
      const startDir = remotePath.endsWith("/")
        ? remotePath.slice(0, -1) || "/"
        : remotePath.includes("/")
        ? remotePath.slice(0, remotePath.lastIndexOf("/")) || "/"
        : "/tmp";
      loadDirectory(startDir);
    }
  };

  const handlePickLocal = async () => {
    setTransferError(null);
    try {
      if (direction === "upload") {
        const picked = await kubeApi.pickLocalFile(
          allowUploadDir ? "Select File or Directory to Upload" : "Select File to Upload",
          allowUploadDir
        );
        if (picked) {
          setLocalPath(picked);
          // If remotePath ends with '/', keep directory target; otherwise keep user's path
          if (!remotePath.trim()) {
            const base = picked.split(/[\\/]/).pop() || "";
            setRemotePath(`/tmp/${base}`);
          }
        }
      } else {
        const remoteBase =
          remotePath.replace(/\/+$/, "").split("/").pop() || "downloaded-file";
        const picked = await kubeApi.pickSaveFile("Save Downloaded File As", remoteBase);
        if (picked) {
          setLocalPath(picked);
        }
      }
    } catch (err: any) {
      setTransferError(err?.message || String(err));
    }
  };

  const handleTransfer = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!target) return;
    const cleanRemote = remotePath.trim();
    const cleanLocal = localPath.trim();
    if (!cleanRemote) {
      setTransferError("Please specify a remote path inside the container.");
      return;
    }
    if (!cleanLocal) {
      setTransferError(
        direction === "upload"
          ? "Please choose a local file or directory to upload."
          : "Please choose a local destination path to save the download."
      );
      return;
    }

    setIsTransferring(true);
    setTransferError(null);

    try {
      const result =
        direction === "upload"
          ? await kubeApi.copyFileToPod({
              namespace: target.namespace,
              podName: target.podName,
              containerName: selectedContainer,
              localPath: cleanLocal,
              remotePath: cleanRemote,
            })
          : await kubeApi.copyFileFromPod({
              namespace: target.namespace,
              podName: target.podName,
              containerName: selectedContainer,
              remotePath: cleanRemote,
              localPath: cleanLocal,
            });

      const rec: TransferRecord = {
        id: `cp-${Date.now()}`,
        direction,
        remotePath: result.remotePath || cleanRemote,
        localPath: result.localPath || cleanLocal,
        bytes: result.bytesTransferred || 0,
        filesCount: result.filesCount || 1,
        durationMs: result.durationMs || 0,
      };
      setRecentTransfers((prev) => [rec, ...prev].slice(0, 6));

      const actionLabel = direction === "upload" ? "Uploaded" : "Downloaded";
      onToast?.(
        `${actionLabel} ${rec.filesCount} file${rec.filesCount === 1 ? "" : "s"} (${formatBytes(
          rec.bytes
        )}) ${direction === "upload" ? "to" : "from"} ${target.podName}`
      );
      if (browserOpen && direction === "upload") {
        loadDirectory(browseDir);
      }
    } catch (err: any) {
      const msg = err?.details || err?.message || String(err) || "File transfer failed";
      setTransferError(msg);
    } finally {
      setIsTransferring(false);
    }
  };

  if (!isOpen || !target) return null;

  const parentDir =
    browseDir === "/"
      ? "/"
      : browseDir.slice(0, browseDir.lastIndexOf("/")) || "/";

  return (
    <div
      className="fixed inset-0 z-50 bg-black/75 backdrop-blur-xs flex items-center justify-center p-4 animate-in fade-in duration-150"
      onClick={() => !isTransferring && onClose()}
    >
      <div
        className="bg-slate-900 border border-slate-700 rounded-xl shadow-2xl w-full max-w-2xl overflow-hidden flex flex-col max-h-[88vh]"
        onClick={(e) => e.stopPropagation()}
      >
        {/* Header */}
        <div className="px-5 py-3.5 border-b border-slate-800 flex items-center justify-between flex-shrink-0">
          <div className="flex items-center space-x-2.5 min-w-0">
            <div className="w-8 h-8 rounded-lg bg-sky-500/20 text-sky-400 border border-sky-500/30 flex items-center justify-center flex-shrink-0">
              <FolderSync className="w-4 h-4" />
            </div>
            <div className="min-w-0">
              <h2 className="text-sm font-semibold text-slate-100">
                Copy / Download Files (kubectl cp)
              </h2>
              <p className="text-[11px] text-slate-400 font-mono truncate">
                {target.namespace}/{target.podName}
              </p>
            </div>
          </div>
          <button
            type="button"
            disabled={isTransferring}
            onClick={onClose}
            className="text-slate-400 hover:text-slate-200 p-1 rounded-md transition-colors cursor-pointer disabled:opacity-40"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        {/* Body */}
        <form onSubmit={handleTransfer} className="p-5 space-y-4 overflow-y-auto flex-1 text-xs">
          {/* Direction & Container Row */}
          <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-3">
            {/* Direction Switcher */}
            <div className="flex rounded-lg p-0.5 bg-slate-950 border border-slate-800">
              <button
                type="button"
                onClick={() => {
                  setDirection("download");
                  setTransferError(null);
                }}
                className={`px-3 py-1.5 rounded-md font-medium flex items-center space-x-1.5 transition-colors cursor-pointer ${
                  direction === "download"
                    ? "bg-sky-950 text-sky-200 border border-sky-700/80 shadow-xs"
                    : "text-slate-400 hover:text-slate-200"
                }`}
              >
                <Download className="w-3.5 h-3.5 text-sky-400" />
                <span>Download from Pod</span>
              </button>
              <button
                type="button"
                onClick={() => {
                  setDirection("upload");
                  setTransferError(null);
                }}
                className={`px-3 py-1.5 rounded-md font-medium flex items-center space-x-1.5 transition-colors cursor-pointer ${
                  direction === "upload"
                    ? "bg-emerald-950 text-emerald-200 border border-emerald-700/80 shadow-xs"
                    : "text-slate-400 hover:text-slate-200"
                }`}
              >
                <Upload className="w-3.5 h-3.5 text-emerald-400" />
                <span>Copy to Pod</span>
              </button>
            </div>

            {/* Container Selector */}
            {containers.length > 0 && (
              <div className="flex items-center space-x-2">
                <Box className="w-3.5 h-3.5 text-cyan-400 flex-shrink-0" />
                <select
                  value={selectedContainer}
                  onChange={(e) => setSelectedContainer(e.target.value)}
                  className="bg-slate-950 border border-slate-700 rounded-md px-2.5 py-1.5 text-xs font-mono text-cyan-300 focus:outline-none focus:border-cyan-500 cursor-pointer"
                >
                  {containers.map((c) => (
                    <option key={c} value={c}>
                      {c}
                    </option>
                  ))}
                </select>
              </div>
            )}
          </div>

          {/* Container Remote Path */}
          <div className="space-y-1.5">
            <div className="flex items-center justify-between">
              <label className="font-semibold text-slate-200">
                {direction === "download"
                  ? "Container Source Path (file or directory)"
                  : "Container Destination Path"}
              </label>
              <button
                type="button"
                onClick={handleToggleBrowser}
                className={`text-[11px] px-2 py-0.5 rounded border flex items-center space-x-1 transition-colors cursor-pointer ${
                  browserOpen
                    ? "bg-cyan-950/70 border-cyan-700 text-cyan-300"
                    : "bg-slate-950 border-slate-800 text-slate-300 hover:border-slate-700"
                }`}
              >
                <FolderOpen className="w-3 h-3" />
                <span>{browserOpen ? "Hide Container Browser" : "Browse Container"}</span>
              </button>
            </div>

            <HistoryInput
              historyKey="cp-remote-path"
              value={remotePath}
              onChange={setRemotePath}
              placeholder={
                direction === "download"
                  ? "/tmp/heapdump.hprof or /var/log/app.log"
                  : "/tmp/ or /etc/app/config.yaml"
              }
              className="w-full bg-slate-950 border border-slate-700 focus:border-cyan-500 rounded-md px-3 py-1.5 text-xs font-mono text-slate-100 placeholder-slate-500 focus:outline-none"
            />

            {/* Quick directory chips */}
            <div className="flex items-center flex-wrap gap-1.5 pt-0.5">
              <span className="text-[10px] text-slate-500">Quick paths:</span>
              {QUICK_REMOTE_DIRS.map((dir) => (
                <button
                  key={dir}
                  type="button"
                  onClick={() => {
                    setRemotePath(dir === "/" ? "/" : `${dir}/`);
                    if (browserOpen) loadDirectory(dir);
                  }}
                  className="px-1.5 py-0.5 rounded bg-slate-950 hover:bg-slate-800 border border-slate-800 text-[10px] font-mono text-slate-300 cursor-pointer"
                >
                  {dir}
                </button>
              ))}
            </div>
          </div>

          {/* Optional Container File Browser */}
          {browserOpen && (
            <div className="bg-slate-950 border border-slate-800 rounded-lg overflow-hidden">
              <div className="px-3 py-1.5 bg-slate-900/90 border-b border-slate-800 flex items-center justify-between gap-2">
                <div className="flex items-center space-x-1.5 min-w-0 font-mono text-[11px] text-cyan-300">
                  <button
                    type="button"
                    disabled={browseDir === "/" || browseLoading}
                    onClick={() => loadDirectory(parentDir)}
                    title="Go up one directory"
                    className="p-1 rounded hover:bg-slate-800 text-slate-400 hover:text-slate-100 disabled:opacity-30 cursor-pointer"
                  >
                    <ArrowUp className="w-3 h-3" />
                  </button>
                  <span className="truncate">{browseDir}</span>
                </div>
                <button
                  type="button"
                  onClick={() => loadDirectory(browseDir)}
                  disabled={browseLoading}
                  title="Refresh directory listing"
                  className="p-1 rounded hover:bg-slate-800 text-slate-400 hover:text-slate-100 cursor-pointer"
                >
                  <RefreshCw className={`w-3 h-3 ${browseLoading ? "animate-spin text-cyan-400" : ""}`} />
                </button>
              </div>

              {browseError ? (
                <div className="p-3 text-[11px] text-rose-400 font-mono break-words">
                  {browseError}
                </div>
              ) : browseLoading && browseEntries.length === 0 ? (
                <div className="p-4 text-center text-slate-500 text-[11px]">
                  Listing {browseDir}...
                </div>
              ) : browseEntries.length === 0 ? (
                <div className="p-4 text-center text-slate-500 text-[11px]">
                  Directory is empty.
                </div>
              ) : (
                <div className="max-h-44 overflow-y-auto divide-y divide-slate-800/50 font-mono text-[11px]">
                  {browseEntries.map((entry) => (
                    <button
                      key={entry.path}
                      type="button"
                      onClick={() => {
                        if (entry.isDir) {
                          setRemotePath(entry.path.endsWith("/") ? entry.path : `${entry.path}/`);
                          loadDirectory(entry.path);
                        } else {
                          setRemotePath(entry.path);
                        }
                      }}
                      className="w-full px-3 py-1.5 text-left hover:bg-slate-900 flex items-center justify-between gap-2 transition-colors cursor-pointer"
                    >
                      <div className="flex items-center space-x-2 min-w-0">
                        {entry.isDir ? (
                          <Folder className="w-3.5 h-3.5 text-amber-400 flex-shrink-0" />
                        ) : (
                          <FileIcon className="w-3.5 h-3.5 text-slate-400 flex-shrink-0" />
                        )}
                        <span
                          className={`truncate ${
                            entry.isDir ? "text-amber-200 font-medium" : "text-slate-200"
                          }`}
                        >
                          {entry.name}
                          {entry.isDir ? "/" : ""}
                        </span>
                      </div>
                      <div className="flex items-center space-x-3 text-[10px] text-slate-500 flex-shrink-0">
                        <span>{entry.isDir ? "dir" : entry.size}</span>
                        <span className="hidden sm:inline">{entry.modified}</span>
                      </div>
                    </button>
                  ))}
                </div>
              )}
            </div>
          )}

          {/* Local Path Picker */}
          <div className="space-y-1.5">
            <div className="flex items-center justify-between">
              <label className="font-semibold text-slate-200">
                {direction === "download"
                  ? "Local Save Path"
                  : "Local File / Directory to Copy"}
              </label>
              {direction === "upload" && (
                <label className="flex items-center space-x-1.5 text-[11px] text-slate-400 cursor-pointer">
                  <input
                    type="checkbox"
                    checked={allowUploadDir}
                    onChange={(e) => setAllowUploadDir(e.target.checked)}
                    className="rounded border-slate-700 bg-slate-950 text-emerald-500 cursor-pointer"
                  />
                  <span>Allow selecting directory</span>
                </label>
              )}
            </div>

            <div className="flex items-center space-x-2">
              <div className="flex-1 min-w-0">
                <HistoryInput
                  historyKey="cp-local-path"
                  value={localPath}
                  onChange={setLocalPath}
                  placeholder={
                    direction === "download"
                      ? "/Users/.../Downloads/heapdump.hprof"
                      : "/Users/.../config.yaml"
                  }
                  className="w-full bg-slate-950 border border-slate-700 focus:border-cyan-500 rounded-md px-3 py-1.5 text-xs font-mono text-slate-100 placeholder-slate-500 focus:outline-none"
                />
              </div>
              <button
                type="button"
                onClick={handlePickLocal}
                className="px-3 py-1.5 rounded-md bg-slate-800 hover:bg-slate-700 border border-slate-700 text-slate-200 font-medium flex items-center space-x-1.5 flex-shrink-0 transition-colors cursor-pointer"
              >
                <FolderOpen className="w-3.5 h-3.5 text-cyan-400" />
                <span>{direction === "download" ? "Save As..." : "Choose..."}</span>
              </button>
            </div>
          </div>

          {/* Error Banner */}
          {transferError && (
            <div className="p-3 rounded-lg bg-rose-950/50 border border-rose-800 text-rose-200 flex items-start space-x-2">
              <AlertCircle className="w-4 h-4 text-rose-400 flex-shrink-0 mt-0.5" />
              <div className="break-words font-mono text-[11px]">{transferError}</div>
            </div>
          )}

          {/* Recent Transfers Log */}
          {recentTransfers.length > 0 && (
            <div className="space-y-1.5 pt-1">
              <div className="text-[10px] font-semibold uppercase tracking-wider text-slate-400">
                Completed Transfers
              </div>
              <div className="space-y-1">
                {recentTransfers.map((rec) => (
                  <div
                    key={rec.id}
                    className="px-3 py-2 rounded-md bg-slate-950 border border-emerald-900/60 flex items-center justify-between gap-2 text-[11px]"
                  >
                    <div className="flex items-center space-x-2 min-w-0">
                      <CheckCircle2 className="w-3.5 h-3.5 text-emerald-400 flex-shrink-0" />
                      <span className="font-mono text-slate-200 truncate">
                        {rec.direction === "upload"
                          ? `${rec.localPath} → ${rec.remotePath}`
                          : `${rec.remotePath} → ${rec.localPath}`}
                      </span>
                    </div>
                    <span className="text-[10px] font-mono text-emerald-300 flex-shrink-0">
                      {formatBytes(rec.bytes)} ({rec.durationMs}ms)
                    </span>
                  </div>
                ))}
              </div>
            </div>
          )}

          {/* Submit Actions */}
          <div className="pt-2 border-t border-slate-800 flex items-center justify-between">
            <span className="text-[10px] text-slate-500">
              Streams via Kubernetes SPDY exec (tar, with cat fallback)
            </span>
            <div className="flex items-center space-x-2">
              <button
                type="button"
                disabled={isTransferring}
                onClick={onClose}
                className="px-3.5 py-1.5 rounded-md bg-slate-800 hover:bg-slate-700 text-slate-200 font-medium transition-colors cursor-pointer disabled:opacity-40"
              >
                Close
              </button>
              <button
                type="submit"
                disabled={isTransferring || !remotePath.trim() || !localPath.trim()}
                className={`px-4 py-1.5 rounded-md text-white font-medium flex items-center space-x-1.5 transition-colors cursor-pointer disabled:opacity-40 disabled:pointer-events-none ${
                  direction === "upload"
                    ? "bg-emerald-600 hover:bg-emerald-500"
                    : "bg-sky-600 hover:bg-sky-500"
                }`}
              >
                {isTransferring ? (
                  <>
                    <Loader2 className="w-3.5 h-3.5 animate-spin" />
                    <span>Transferring...</span>
                  </>
                ) : direction === "upload" ? (
                  <>
                    <Upload className="w-3.5 h-3.5" />
                    <span>Copy to Pod</span>
                  </>
                ) : (
                  <>
                    <Download className="w-3.5 h-3.5" />
                    <span>Download from Pod</span>
                  </>
                )}
              </button>
            </div>
          </div>
        </form>
      </div>
    </div>
  );
};
