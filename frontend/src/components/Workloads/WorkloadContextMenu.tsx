import { Activity, Box, Copy, FileText, RotateCw, ScanSearch, Scaling, Tag, Trash2 } from "lucide-react";
import { ContextMenu, MenuItem, MenuSeparator } from "../Common/ContextMenu";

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
  onInspectDetails: (item: T, tab: "details" | "events") => void;
  onShowPods: (item: T) => void;
  onCopyName: (item: T) => void;
  /** Label of the second copy action, for example "service name" */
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
  if (!position || !item) return null;

  return (
    <ContextMenu position={position} label={item.name} onClose={onClose}>
      <MenuItem icon={Box} onSelect={() => onShowPods(item)}>
        Show pods
      </MenuItem>
      {onViewLogs && (
        <MenuItem icon={FileText} onSelect={() => onViewLogs(item)}>
          View logs
        </MenuItem>
      )}
      <MenuItem icon={ScanSearch} onSelect={() => onInspectDetails(item, "details")}>
        View details
      </MenuItem>
      <MenuItem icon={Activity} onSelect={() => onInspectDetails(item, "events")}>
        View events
      </MenuItem>
      <MenuSeparator />
      <MenuItem icon={Copy} onSelect={() => onCopyName(item)}>
        Copy name
      </MenuItem>
      <MenuItem icon={Tag} onSelect={() => onCopyDetail(item)}>
        Copy {copyDetailLabel}
      </MenuItem>
      <MenuSeparator />
      <MenuItem icon={Scaling} disabled={mutationsDisabled} onSelect={() => onScaleReplicas(item)}>
        Scale…
      </MenuItem>
      <MenuItem icon={RotateCw} disabled={mutationsDisabled} onSelect={() => onRestartRollout(item)}>
        Restart rollout
      </MenuItem>
      <MenuItem icon={Trash2} danger disabled={mutationsDisabled} onSelect={() => onDelete(item)}>
        Delete {kind === "Deployment" ? "deployment" : kind}
      </MenuItem>
    </ContextMenu>
  );
}
