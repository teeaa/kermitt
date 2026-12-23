import { createPortal } from "react-dom";
import {
  FileCode,
  Box,
  Activity,
  Copy,
  RotateCw,
  Sliders,
  Trash2,
  Terminal,
} from "lucide-react";
import { useDismissableMenu } from "../../hooks/useDismissableMenu";

/** What a Deployment and a StatefulSet have in common */
export interface WorkloadItem {
  name: string;
  namespace: string;
  status: string;
  ready: string;
  readyReplicas: number;
  totalReplicas: number;
  age: string;
}

export interface WorkloadContextMenuProps<T extends WorkloadItem> {
  kind: "Deployment" | "StatefulSet";
  item: T | null;
  position: { x: number; y: number } | null;
  onClose: () => void;
  onInspectDetails: (item: T, tab: "yaml" | "events") => void;
  onShowPods: (item: T) => void;
  onCopyName: (item: T) => void;
  /** Label of the second copy action, for example "Service Name" */
  copyDetailLabel: string;
  onCopyDetail: (item: T) => void;
  onRestartRollout: (item: T) => void;
  onScaleReplicas: (item: T) => void;
  onDelete: (item: T) => void;
  onViewLogs?: (item: T) => void;
  mutationsDisabled?: boolean;
}

export function WorkloadContextMenu<T extends WorkloadItem>({
  kind,
  item,
  position,
  onClose,
  onInspectDetails,
  onShowPods,
  onCopyName,
  copyDetailLabel,
  onCopyDetail,
  onRestartRollout,
  onScaleReplicas,
  onDelete,
  onViewLogs,
  mutationsDisabled = false,
}: WorkloadContextMenuProps<T>) {
  const menuRef = useDismissableMenu(position !== null, onClose);

  if (!position || !item) return null;

  return createPortal(
    <div
      ref={menuRef}
      style={{ left: `${position.x}px`, top: `${position.y}px` }}
      onClick={(e) => e.stopPropagation()}
      className="fixed z-50 bg-zinc-900 border border-zinc-800 rounded-lg shadow-2xl py-1.5 w-60 text-xs text-zinc-300 select-none animate-in fade-in zoom-in-95 duration-100 font-sans"
    >
      {/* Target Workload Header */}
      <div className="px-3 py-1 text-[11px] font-mono border-b border-zinc-800/80 mb-1 flex items-center justify-between">
        <span className="text-zinc-200 font-semibold truncate mr-2" title={item.name}>
          {item.name}
        </span>
        <span
          className={`text-[10px] px-1.5 py-0.2 rounded font-mono flex-shrink-0 ${
            item.status === "Ready"
              ? "bg-emerald-950/60 text-emerald-400 border border-emerald-800/50"
              : item.status === "Progressing"
              ? "bg-blue-950/60 text-blue-400 border border-blue-800/50"
              : "bg-rose-950/60 text-rose-400 border border-rose-800/50"
          }`}
        >
          {item.status}
        </span>
      </div>

      {/* Primary Actions */}
      <button
        type="button"
        onClick={() => {
          onClose();
          onInspectDetails(item, "yaml");
        }}
        className="w-full px-3 py-1.5 text-left hover:bg-zinc-800/80 hover:text-white flex items-center space-x-2 transition-colors cursor-pointer"
      >
        <FileCode className="w-3.5 h-3.5 text-zinc-400" />
        <span>Inspect / View YAML</span>
      </button>

      <button
        type="button"
        onClick={() => {
          onClose();
          onShowPods(item);
        }}
        className="w-full px-3 py-1.5 text-left hover:bg-zinc-800/80 hover:text-white flex items-center space-x-2 transition-colors cursor-pointer"
      >
        <Box className="w-3.5 h-3.5 text-cyan-400" />
        <span>Show Pods</span>
      </button>

      {onViewLogs && (
        <button
          type="button"
          onClick={() => {
            onClose();
            onViewLogs(item);
          }}
          className="w-full px-3 py-1.5 text-left hover:bg-zinc-800/80 hover:text-white flex items-center space-x-2 transition-colors cursor-pointer"
        >
          <Terminal className="w-3.5 h-3.5 text-emerald-400" />
          <span>Stream Pod Logs</span>
        </button>
      )}

      <button
        type="button"
        onClick={() => {
          onClose();
          onInspectDetails(item, "events");
        }}
        className="w-full px-3 py-1.5 text-left hover:bg-zinc-800/80 hover:text-white flex items-center space-x-2 transition-colors cursor-pointer"
      >
        <Activity className="w-3.5 h-3.5 text-amber-400" />
        <span>Show Events</span>
      </button>

      {/* Copy Actions */}
      <div className="h-px bg-zinc-800/80 my-1" />

      <button
        type="button"
        onClick={() => {
          onClose();
          onCopyName(item);
        }}
        className="w-full px-3 py-1.5 text-left hover:bg-zinc-800/80 hover:text-white flex items-center space-x-2 transition-colors cursor-pointer"
      >
        <Copy className="w-3.5 h-3.5 text-zinc-400" />
        <span>Copy {kind} Name</span>
      </button>

      <button
        type="button"
        onClick={() => {
          onClose();
          onCopyDetail(item);
        }}
        className="w-full px-3 py-1.5 text-left hover:bg-zinc-800/80 hover:text-white flex items-center space-x-2 transition-colors cursor-pointer"
      >
        <Copy className="w-3.5 h-3.5 text-zinc-400" />
        <span>Copy {copyDetailLabel}</span>
      </button>

      {/* Lifecycle Actions */}
      <div className="h-px bg-zinc-800/80 my-1" />

      <button
        type="button"
        disabled={mutationsDisabled}
        onClick={() => {
          onClose();
          onRestartRollout(item);
        }}
        className="disabled:opacity-40 disabled:cursor-not-allowed w-full px-3 py-1.5 text-left flex items-center space-x-2 transition-colors hover:bg-amber-950/30 hover:text-amber-300 text-zinc-300 cursor-pointer"
      >
        <RotateCw className="w-3.5 h-3.5 text-amber-400" />
        <span>Restart Rollout</span>
      </button>

      <button
        type="button"
        disabled={mutationsDisabled}
        onClick={() => {
          onClose();
          onScaleReplicas(item);
        }}
        className="disabled:opacity-40 disabled:cursor-not-allowed w-full px-3 py-1.5 text-left flex items-center space-x-2 transition-colors hover:bg-cyan-950/30 hover:text-cyan-300 text-zinc-300 cursor-pointer"
      >
        <Sliders className="w-3.5 h-3.5 text-cyan-400" />
        <span>Scale Replicas...</span>
      </button>

      <button
        type="button"
        disabled={mutationsDisabled}
        onClick={() => {
          onClose();
          onDelete(item);
        }}
        className="disabled:opacity-40 disabled:cursor-not-allowed w-full px-3 py-1.5 text-left flex items-center space-x-2 transition-colors hover:bg-rose-950/40 hover:text-rose-300 text-rose-400/90 cursor-pointer"
      >
        <Trash2 className="w-3.5 h-3.5 text-rose-400" />
        <span>Delete {kind}</span>
      </button>
    </div>,
    document.body
  );
}
