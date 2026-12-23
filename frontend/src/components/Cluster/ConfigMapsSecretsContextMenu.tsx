import React from "react";
import { Copy, FileCode, KeyRound, Layers, Trash2 } from "lucide-react";
import { ipc } from "../../../wailsjs/go/models";
import { useCopy } from "../../hooks/useCopy";
import { ContextMenu, MenuItem, MenuSeparator } from "../Common/ContextMenu";

interface ConfigMapsSecretsContextMenuProps {
  position: { x: number; y: number };
  item: ipc.ConfigMapSummary | ipc.SecretSummary;
  type: "configmap" | "secret";
  onClose: () => void;
  onViewData: (item: ipc.ConfigMapSummary | ipc.SecretSummary) => void;
  onInspectYaml: (item: ipc.ConfigMapSummary | ipc.SecretSummary) => void;
  onDelete: (item: ipc.ConfigMapSummary | ipc.SecretSummary) => void;
  onToast: (msg: string) => void;
  mutationsDisabled?: boolean;
}

export const ConfigMapsSecretsContextMenu: React.FC<ConfigMapsSecretsContextMenuProps> = ({
  position,
  item,
  type,
  onClose,
  onViewData,
  onInspectYaml,
  onDelete,
  onToast,
  mutationsDisabled = false,
}) => {
  const { copy } = useCopy(onToast);

  return (
    <ContextMenu position={position} label={item.name} onClose={onClose}>
      <MenuItem icon={KeyRound} onSelect={() => onViewData(item)}>
        View data
      </MenuItem>
      <MenuItem icon={FileCode} onSelect={() => onInspectYaml(item)}>
        View YAML
      </MenuItem>
      <MenuSeparator />
      <MenuItem icon={Copy} onSelect={() => copy(item.name, `${type === "secret" ? "Secret" : "ConfigMap"} name copied`)}>
        Copy name
      </MenuItem>
      {item.namespace && (
        <MenuItem icon={Layers} onSelect={() => copy(item.namespace, "Namespace copied")}>
          Copy namespace
        </MenuItem>
      )}
      <MenuSeparator />
      <MenuItem icon={Trash2} danger disabled={mutationsDisabled} onSelect={() => onDelete(item)}>
        Delete {type === "secret" ? "secret" : "ConfigMap"}
      </MenuItem>
    </ContextMenu>
  );
};
