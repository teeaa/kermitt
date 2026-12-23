import React from "react";
import { Copy, FileCode, Globe, Network, Plug } from "lucide-react";
import { ipc } from "../../../wailsjs/go/models";
import { useCopy } from "../../hooks/useCopy";
import { ContextMenu, MenuItem, MenuSeparator } from "../Common/ContextMenu";

interface ServicesIngressContextMenuProps {
  position: { x: number; y: number };
  item: ipc.ServiceSummary | ipc.IngressSummary;
  type: "service" | "ingress";
  onClose: () => void;
  onInspectYaml: (item: ipc.ServiceSummary | ipc.IngressSummary, type: "service" | "ingress") => void;
  onToast: (msg: string) => void;
}

/** False for the placeholders that stand for "no value" */
const isSet = (value?: string) => Boolean(value) && !["<none>", "<pending>", "*"].includes(value!);

export const ServicesIngressContextMenu: React.FC<ServicesIngressContextMenuProps> = ({
  position,
  item,
  type,
  onClose,
  onInspectYaml,
  onToast,
}) => {
  const { copy } = useCopy(onToast);
  const svc = type === "service" ? (item as ipc.ServiceSummary) : null;
  const ing = type === "ingress" ? (item as ipc.IngressSummary) : null;

  return (
    <ContextMenu position={position} label={item.name} onClose={onClose}>
      <MenuItem icon={FileCode} onSelect={() => onInspectYaml(item, type)}>
        View YAML
      </MenuItem>
      <MenuSeparator />
      <MenuItem icon={Copy} onSelect={() => copy(item.name, `${svc ? "Service" : "Ingress"} name copied`)}>
        Copy name
      </MenuItem>
      {svc && isSet(svc.clusterIp) && (
        <MenuItem icon={Network} onSelect={() => copy(svc.clusterIp, "Cluster IP copied")}>
          Copy cluster IP
        </MenuItem>
      )}
      {svc && isSet(svc.externalIp) && (
        <MenuItem icon={Globe} onSelect={() => copy(svc.externalIp, "External IP copied")}>
          Copy external IP
        </MenuItem>
      )}
      {svc && isSet(svc.ports) && (
        <MenuItem icon={Plug} onSelect={() => copy(svc.ports, "Ports copied")}>
          Copy ports
        </MenuItem>
      )}
      {ing && isSet(ing.hosts) && (
        <MenuItem icon={Globe} onSelect={() => copy(ing.hosts, "Hosts copied")}>
          Copy hosts
        </MenuItem>
      )}
      {ing && isSet(ing.endpoints) && (
        <MenuItem icon={Network} onSelect={() => copy(ing.endpoints, "Endpoints copied")}>
          Copy endpoints
        </MenuItem>
      )}
    </ContextMenu>
  );
};
