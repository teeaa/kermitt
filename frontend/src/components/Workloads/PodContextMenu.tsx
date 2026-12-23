import React from "react";
import {
  Activity,
  Box,
  Copy,
  ExternalLink,
  FileText,
  FolderSync,
  History,
  Layers,
  Network,
  Pin,
  PinOff,
  RotateCw,
  ScanSearch,
  SquareTerminal,
  Trash2,
} from "lucide-react";
import * as AppService from "../../../bindings/github.com/teeaa/kermitt/app";
import { ipc } from "../../../wailsjs/go/models";
import { ContextMenu, MenuItem, MenuSeparator } from "../Common/ContextMenu";

export interface PodContextMenuProps {
  pod: ipc.PodSummary | null;
  position: { x: number; y: number } | null;
  onClose: () => void;
  isPinned: boolean;
  onTogglePin: (pod: ipc.PodSummary) => void;
  onViewLogs: (pod: ipc.PodSummary, previous?: boolean) => void;
  onOpenExec?: (pod: ipc.PodSummary) => void;
  onCopyFiles?: (pod: ipc.PodSummary) => void;
  onInspectDetails: (pod: ipc.PodSummary, tab?: "containers" | "metadata" | "resources" | "events" | "yaml") => void;
  onCopyName: (pod: ipc.PodSummary) => void;
  onCopyIP: (pod: ipc.PodSummary) => void;
  onCopyImage: (pod: ipc.PodSummary) => void;
  onRestartPod: (pod: ipc.PodSummary) => void;
  onKillPod: (pod: ipc.PodSummary) => void;
  mutationsDisabled?: boolean;
  selectedPods?: ipc.PodSummary[];
  onViewCombinedLogs?: (pods: ipc.PodSummary[]) => void;
}

export const PodContextMenu: React.FC<PodContextMenuProps> = ({
  pod,
  position,
  onClose,
  isPinned,
  onTogglePin,
  onViewLogs,
  onOpenExec,
  onCopyFiles,
  onInspectDetails,
  onCopyName,
  onCopyIP,
  onCopyImage,
  onRestartPod,
  onKillPod,
  mutationsDisabled = true,
  selectedPods,
  onViewCombinedLogs,
}) => {
  if (!position || !pod) return null;

  const neverRestarted = (pod.restartCount ?? 0) === 0;
  const isMulti = selectedPods !== undefined && selectedPods.length > 1;

  return (
    <ContextMenu position={position} label={isMulti ? `${selectedPods.length} pods selected` : pod.name} onClose={onClose}>
      {isMulti && onViewCombinedLogs && (
        <>
          <MenuItem icon={Layers} onSelect={() => onViewCombinedLogs(selectedPods)}>
            View combined logs
          </MenuItem>
          <MenuSeparator />
        </>
      )}
      <MenuItem icon={FileText} onSelect={() => onViewLogs(pod, false)}>
        View logs
      </MenuItem>
      <MenuItem
        icon={ExternalLink}
        onSelect={() =>
          AppService.OpenLogWindow(
            pod.name,
            [{ namespace: pod.namespace, podName: pod.name, containerName: "" }],
            false
          )
        }
      >
        View logs in new window
      </MenuItem>
      <MenuItem
        icon={History}
        disabled={neverRestarted}
        title={neverRestarted ? "This pod has not restarted, so there are no earlier logs" : undefined}
        onSelect={() => onViewLogs(pod, true)}
      >
        View previous logs
      </MenuItem>
      <MenuSeparator />
      <MenuItem icon={ScanSearch} onSelect={() => onInspectDetails(pod, "containers")}>
        View details
      </MenuItem>
      <MenuItem icon={Activity} onSelect={() => onInspectDetails(pod, "events")}>
        View events
      </MenuItem>
      {onOpenExec && (
        <MenuItem icon={SquareTerminal} onSelect={() => onOpenExec(pod)}>
          Open shell
        </MenuItem>
      )}
      {onCopyFiles && (
        <MenuItem icon={FolderSync} onSelect={() => onCopyFiles(pod)}>
          Copy files to or from pod
        </MenuItem>
      )}
      <MenuItem icon={isPinned ? PinOff : Pin} onSelect={() => onTogglePin(pod)}>
        {isPinned ? "Unpin from sidebar" : "Pin to sidebar"}
      </MenuItem>
      <MenuSeparator />
      <MenuItem icon={Copy} onSelect={() => onCopyName(pod)}>
        Copy name
      </MenuItem>
      <MenuItem icon={Network} disabled={!pod.ip} onSelect={() => onCopyIP(pod)}>
        Copy IP
      </MenuItem>
      <MenuItem icon={Box} onSelect={() => onCopyImage(pod)}>
        Copy container image
      </MenuItem>
      <MenuSeparator />
      <MenuItem icon={RotateCw} disabled={mutationsDisabled} onSelect={() => onRestartPod(pod)}>
        Restart pod
      </MenuItem>
      <MenuItem icon={Trash2} danger disabled={mutationsDisabled} onSelect={() => onKillPod(pod)}>
        Delete pod
      </MenuItem>
    </ContextMenu>
  );
};
