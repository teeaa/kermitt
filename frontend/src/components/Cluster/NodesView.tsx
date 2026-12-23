import React, { useState, useEffect, useMemo, useRef } from "react";
import { useTableColumns, ColumnDefinition, sortRows } from "../../hooks/useTableColumns";
import { NodeContextMenu } from "./NodeContextMenu";
import { ResourceYamlModal } from "./ResourceYamlModal";
import { kubeApi } from "../../services/kubeApi";
import { ipc } from "../../../wailsjs/go/models";
import { clearApiError, reportApiError } from "../../hooks/useNotificationStore";
import { EmptyList, NameCell, ResourceTable } from "../Common/ResourceTable";
import { StatusBadge } from "../Common/StatusBadge";
import { ViewToolbar } from "../Common/ViewToolbar";

export type NodeColumnKey =
  | "status"
  | "name"
  | "roles"
  | "version"
  | "internalIp"
  | "osImage"
  | "age";

export const NODE_COLUMNS: ColumnDefinition<NodeColumnKey>[] = [
  {
    key: "status",
    label: "Status",
    defaultWidth: 110,
    minWidth: 85,
    align: "left",
    resizable: true,
    sortable: true,
  },
  {
    key: "name",
    label: "Name",
    defaultWidth: 260,
    minWidth: 160,
    align: "left",
    required: true,
    resizable: true,
    sortable: true,
  },
  {
    key: "roles",
    label: "Roles",
    defaultWidth: 150,
    minWidth: 100,
    align: "left",
    resizable: true,
    sortable: true,
  },
  {
    key: "version",
    label: "Version",
    defaultWidth: 130,
    minWidth: 90,
    align: "left",
    resizable: true,
    sortable: true,
  },
  {
    key: "internalIp",
    label: "Internal IP",
    defaultWidth: 140,
    minWidth: 100,
    align: "left",
    resizable: true,
    sortable: true,
  },
  {
    key: "osImage",
    label: "OS image",
    defaultWidth: 190,
    minWidth: 120,
    align: "left",
    resizable: true,
    sortable: true,
  },
  {
    key: "age",
    label: "Age",
    defaultWidth: 90,
    minWidth: 65,
    align: "left",
    resizable: true,
    sortable: true,
  },
];

interface NodesViewProps {
  onToast: (msg: string) => void;
}

export const NodesView: React.FC<NodesViewProps> = ({ onToast }) => {
  const [searchTerm, setSearchTerm] = useState("");
  const searchRef = useRef<HTMLInputElement>(null);
  const [nodesList, setNodesList] = useState<ipc.NodeSummary[]>([]);
  const [loading, setLoading] = useState(false);
  const [loadFailed, setLoadFailed] = useState(false);
  const [yamlNode, setYamlNode] = useState<ipc.NodeSummary | null>(null);
  const [rowMenu, setRowMenu] = useState<{ position: { x: number; y: number }; node: ipc.NodeSummary } | null>(null);

  const fetchNodes = async () => {
    setLoading(true);
    try {
      const data = await kubeApi.getNodes();
      setNodesList(Array.isArray(data) ? data : []);
      setLoadFailed(false);
      clearApiError("load nodes");
    } catch (err) {
      console.error("[NODES] Failed to fetch nodes:", err);
      setNodesList([]);
      setLoadFailed(true);
      reportApiError(err, "load nodes");
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    fetchNodes();
  }, []);

  const table = useTableColumns<NodeColumnKey>({
    resourceKey: "nodes",
    columns: NODE_COLUMNS,
    defaultSort: { column: "name", direction: "asc" },
  });

  const rows = useMemo(() => {
    const q = searchTerm.toLowerCase().trim();
    const matches = nodesList.filter((node) =>
      [node.name, node.roles, node.internalIp, node.version].some((value) => value.toLowerCase().includes(q))
    );
    return sortRows(matches, table.sortConfig);
  }, [nodesList, searchTerm, table.sortConfig]);

  const renderCell = (key: NodeColumnKey, node: ipc.NodeSummary) => {
    switch (key) {
      case "status":
        return <StatusBadge tone={node.status === "Ready" ? "ok" : "bad"}>{node.status}</StatusBadge>;
      case "name":
        return <NameCell name={node.name} onOpen={() => setYamlNode(node)} onToast={onToast} />;
      case "internalIp":
        return <span className="font-mono">{node.internalIp}</span>;
      default:
        return <span title={node[key]}>{node[key]}</span>;
    }
  };

  return (
    <div className="flex-1 flex flex-col h-full overflow-hidden">
      <ViewToolbar
        title="Nodes"
        shown={rows.length}
        total={nodesList.length}
        search={searchTerm}
        onSearch={setSearchTerm}
        searchLabel="Search nodes"
        searchRef={searchRef}
        historyKey="nodes-search"
        onRefresh={fetchNodes}
        refreshing={loading}
        table={table}
      />
      <ResourceTable
        label="Nodes"
        table={table}
        items={rows}
        getKey={(node) => node.name}
        getName={(node) => node.name}
        renderCell={renderCell}
        loading={loading && nodesList.length === 0}
        empty={
          <EmptyList
            what="nodes"
            failed={loadFailed}
            search={searchTerm}
            onClearSearch={() => setSearchTerm("")}
            onRetry={fetchNodes}
          />
        }
        onOpen={setYamlNode}
        onMenu={(node, position) => setRowMenu({ node, position })}
        searchRef={searchRef}
      />
      {rowMenu && (
        <NodeContextMenu {...rowMenu} onClose={() => setRowMenu(null)} onInspectYaml={setYamlNode} onToast={onToast} />
      )}
      {yamlNode && <ResourceYamlModal onClose={() => setYamlNode(null)} kind="node" name={yamlNode.name} />}
    </div>
  );
};
