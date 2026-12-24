import React, { useState, useEffect, useCallback } from "react";
import { ArrowUp, Check, File as FileIcon, Folder, FolderOpen, Loader2, RotateCw, TriangleAlert } from "lucide-react";
import { ipc } from "../../../wailsjs/go/models";
import { kubeApi } from "../../services/kubeApi";
import { HistoryInput } from "../Common/HistoryInput";
import { Modal } from "../Common/Modal";
import { SegmentedFilter } from "../Common/ViewToolbar";

export interface PodFileTransferTarget {
  namespace: string;
  podName: string;
  containerName?: string;
  containers?: string[];
}

interface PodFileTransferModalProps {
  contextName: string;
  target: PodFileTransferTarget;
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
  /** Such as "2 links skipped", empty when everything was copied */
  skipped: string;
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
  contextName,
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

  useEffect(() => {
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
  }, [target]);

  const loadDirectory = useCallback(
    async (dir: string) => {
      const cleanDir = dir.trim() || "/";
      setBrowseLoading(true);
      setBrowseError(null);
      try {
        const entries = await kubeApi.listPodFiles(
          contextName,
          target.namespace,
          target.podName,
          selectedContainer,
          cleanDir
        );
        setBrowseDir(cleanDir);
        setBrowseEntries(entries);
      } catch (err: any) {
        setBrowseError(err?.message || String(err));
        setBrowseEntries([]);
      } finally {
        setBrowseLoading(false);
      }
    },
    [contextName, target, selectedContainer]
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
          allowUploadDir ? "Choose a file or folder to upload" : "Choose a file to upload",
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
        const picked = await kubeApi.pickSaveFile("Save the download as", remoteBase);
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
    const cleanRemote = remotePath.trim();
    const cleanLocal = localPath.trim();
    if (!cleanRemote) {
      setTransferError("Enter a path in the container.");
      return;
    }
    if (!cleanLocal) {
      setTransferError(
        direction === "upload"
          ? "Choose a file or folder on this computer."
          : "Choose where to save the download."
      );
      return;
    }

    setIsTransferring(true);
    setTransferError(null);

    try {
      const result =
        direction === "upload"
          ? await kubeApi.copyFileToPod({
              contextName,
              namespace: target.namespace,
              podName: target.podName,
              containerName: selectedContainer,
              localPath: cleanLocal,
              remotePath: cleanRemote,
            })
          : await kubeApi.copyFileFromPod({
              contextName,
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
        filesCount: result.filesCount,
        skipped: result.skippedLinks ? `${result.skippedLinks} link${result.skippedLinks === 1 ? "" : "s"} skipped` : "",
      };
      setRecentTransfers((prev) => [rec, ...prev].slice(0, 6));

      const actionLabel = direction === "upload" ? "Uploaded" : "Downloaded";
      onToast?.(
        `${actionLabel} ${rec.filesCount} file${rec.filesCount === 1 ? "" : "s"} (${formatBytes(
          rec.bytes
        )}) ${direction === "upload" ? "to" : "from"} ${target.podName}${rec.skipped && `, ${rec.skipped}`}`
      );
      if (browserOpen && direction === "upload") {
        loadDirectory(browseDir);
      }
    } catch (err: any) {
      const msg = err?.message || String(err) || "File transfer failed";
      setTransferError(msg);
    } finally {
      setIsTransferring(false);
    }
  };

  const isUpload = direction === "upload";
  const parentDir = browseDir.slice(0, browseDir.lastIndexOf("/")) || "/";

  return (
    <Modal
      title="Copy files"
      subtitle={`Pod ${target.podName} in ${target.namespace}`}
      onClose={onClose}
      locked={isTransferring}
      footer={
        <>
          <button type="button" onClick={onClose} disabled={isTransferring} className="btn">
            Close
          </button>
          <button
            type="submit"
            form="file-transfer"
            disabled={isTransferring || !remotePath.trim() || !localPath.trim()}
            aria-busy={isTransferring}
            className="btn btn-primary"
          >
            {isTransferring && <Loader2 className="animate-spin" />}
            {isUpload ? "Upload" : "Download"}
          </button>
        </>
      }
    >
      <form id="file-transfer" onSubmit={handleTransfer} className="space-y-5">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <SegmentedFilter
            label="Direction"
            options={[
              { value: "download", label: "Download from pod" },
              { value: "upload", label: "Upload to pod" },
            ]}
            value={direction}
            onChange={(next) => {
              setDirection(next);
              setTransferError(null);
            }}
          />
          {containers.length > 1 && (
            <label className="flex items-center gap-2">
              Container
              <select value={selectedContainer} onChange={(e) => setSelectedContainer(e.target.value)} className="field !w-52">
                {containers.map((c) => (
                  <option key={c}>{c}</option>
                ))}
              </select>
            </label>
          )}
        </div>

        <div className="space-y-2">
          <label htmlFor="remote-path" className="block font-medium">
            {isUpload ? "Copy to, in the container" : "File or folder in the container"}
          </label>
          <div className="flex gap-2">
            <HistoryInput
              id="remote-path"
              historyKey="cp-remote-path"
              value={remotePath}
              onChange={setRemotePath}
              placeholder={isUpload ? "/tmp/" : "/var/log/app.log"}
              containerClassName="flex-1 min-w-0"
              className="field font-mono"
            />
            <button type="button" onClick={handleToggleBrowser} aria-expanded={browserOpen} className="btn">
              <FolderOpen />
              {browserOpen ? "Hide files" : "Browse"}
            </button>
          </div>
          <div role="group" aria-label="Common folders" className="flex flex-wrap gap-1">
            {QUICK_REMOTE_DIRS.map((dir) => (
              <button
                key={dir}
                type="button"
                onClick={() => {
                  setRemotePath(dir === "/" ? "/" : `${dir}/`);
                  if (browserOpen) loadDirectory(dir);
                }}
                className="btn btn-sm font-mono !font-normal"
              >
                {dir}
              </button>
            ))}
          </div>

          {browserOpen && (
            <div className="border border-slate-700 rounded-lg overflow-hidden">
              <div className="px-1 h-9 flex items-center gap-1 border-b border-slate-800">
                <button
                  type="button"
                  disabled={browseDir === "/" || browseLoading}
                  onClick={() => loadDirectory(parentDir)}
                  aria-label="Parent folder"
                  title="Parent folder"
                  className="icon-btn icon-btn-sm"
                >
                  <ArrowUp />
                </button>
                <span className="flex-1 truncate font-mono text-slate-100">{browseDir}</span>
                <button
                  type="button"
                  onClick={() => loadDirectory(browseDir)}
                  disabled={browseLoading}
                  aria-label="Refresh files"
                  title="Refresh files"
                  className="icon-btn icon-btn-sm"
                >
                  <RotateCw className={browseLoading ? "animate-spin" : ""} />
                </button>
              </div>

              {browseError ? (
                <p role="alert" className="p-3 text-rose-400 break-words select-text">
                  Could not list {browseDir}: {browseError}
                </p>
              ) : browseEntries.length === 0 ? (
                <p role="status" className="p-4 text-center text-slate-400">
                  {browseLoading ? "Loading files…" : "This folder is empty"}
                </p>
              ) : (
                <ul className="max-h-48 overflow-y-auto divide-y divide-slate-800">
                  {browseEntries.map((entry) => (
                    <li key={entry.path}>
                      <button
                        type="button"
                        onClick={() => {
                          if (entry.isDir) {
                            setRemotePath(entry.path.endsWith("/") ? entry.path : `${entry.path}/`);
                            loadDirectory(entry.path);
                          } else {
                            setRemotePath(entry.path);
                          }
                        }}
                        className="w-full h-8 px-3 text-left hover:bg-slate-800 flex items-center gap-2 cursor-pointer focus-visible:-outline-offset-2"
                      >
                        {entry.isDir ? (
                          <Folder className="w-4 h-4 text-cyan-400 flex-shrink-0" aria-label="Folder" />
                        ) : (
                          <FileIcon className="w-4 h-4 text-slate-400 flex-shrink-0" aria-label="File" />
                        )}
                        <span className="flex-1 truncate font-mono text-slate-100">{entry.name}</span>
                        {!entry.isDir && <span className="text-slate-400 tabular-nums">{entry.size}</span>}
                        <span className="text-slate-400 tabular-nums">{entry.modified}</span>
                      </button>
                    </li>
                  ))}
                </ul>
              )}
            </div>
          )}
        </div>

        <div className="space-y-2">
          <label htmlFor="local-path" className="block font-medium">
            {isUpload ? "File or folder on this computer" : "Save to, on this computer"}
          </label>
          <div className="flex gap-2">
            <HistoryInput
              id="local-path"
              historyKey="cp-local-path"
              value={localPath}
              onChange={setLocalPath}
              containerClassName="flex-1 min-w-0"
              className="field font-mono"
            />
            <button type="button" onClick={handlePickLocal} className="btn">
              <FolderOpen />
              Choose…
            </button>
          </div>
          {isUpload && (
            <label className="flex items-center gap-2 cursor-pointer">
              <input
                type="checkbox"
                checked={allowUploadDir}
                onChange={(e) => setAllowUploadDir(e.target.checked)}
                className="w-4 h-4"
              />
              Let me choose folders too
            </label>
          )}
        </div>

        {transferError && (
          <div role="alert" className="p-3 rounded-lg bg-rose-950 text-rose-300 flex items-start gap-2">
            <TriangleAlert className="w-4 h-4 flex-shrink-0 mt-px" aria-hidden />
            <span className="break-words min-w-0 select-text">{transferError}</span>
          </div>
        )}

        {recentTransfers.length > 0 && (
          <section aria-labelledby="copied-title" className="space-y-1">
            <h3 id="copied-title" className="font-medium">
              Copied
            </h3>
            <ul className="divide-y divide-slate-800">
              {recentTransfers.map((rec) => (
                <li key={rec.id} className="py-1.5 flex items-start gap-2">
                  <Check className="w-4 h-4 mt-px text-emerald-400 flex-shrink-0" aria-hidden />
                  <span className="flex-1 min-w-0 break-all">
                    <span className="font-mono">{rec.direction === "upload" ? rec.localPath : rec.remotePath}</span>
                    <span className="text-slate-400"> to </span>
                    <span className="font-mono">{rec.direction === "upload" ? rec.remotePath : rec.localPath}</span>
                  </span>
                  <span className="text-slate-400 tabular-nums whitespace-nowrap">
                    {formatBytes(rec.bytes)}
                    {rec.skipped && `, ${rec.skipped}`}
                  </span>
                </li>
              ))}
            </ul>
          </section>
        )}
      </form>
    </Modal>
  );
};
