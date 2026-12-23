import React from "react";
import { Copy, FileCode, Network, Tag } from "lucide-react";
import { ipc } from "../../../wailsjs/go/models";
import { useCopy } from "../../hooks/useCopy";
import { ContextMenu, MenuItem, MenuSeparator } from "../Common/ContextMenu";

interface NodeContextMenuProps {
  position: { x: number; y: number };
  node: ipc.NodeSummary;
  onClose: () => void;
  onInspectYaml: (node: ipc.NodeSummary) => void;
  onToast: (msg: string) => void;
}

export const NodeContextMenu: React.FC<NodeContextMenuProps> = ({ position, node, onClose, onInspectYaml, onToast }) => {
  const { copy } = useCopy(onToast);

  return (
    <ContextMenu position={position} label={node.name} onClose={onClose}>
      <MenuItem icon={FileCode} onSelect={() => onInspectYaml(node)}>
        View YAML
      </MenuItem>
      <MenuSeparator />
      <MenuItem icon={Copy} onSelect={() => copy(node.name, "Node name copied")}>
        Copy name
      </MenuItem>
      <MenuItem icon={Network} onSelect={() => copy(node.internalIp, "Internal IP copied")}>
        Copy internal IP
      </MenuItem>
      <MenuItem icon={Tag} onSelect={() => copy(node.version, "Kubelet version copied")}>
        Copy kubelet version
      </MenuItem>
    </ContextMenu>
  );
};
