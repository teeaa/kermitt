import React, { useState, useEffect, useMemo, useRef } from "react";
import { useTableColumns, ColumnDefinition, sortRows } from "../../hooks/useTableColumns";
import { ConfirmDialog } from "../Common/ConfirmDialog";
import { ConfigMapsSecretsContextMenu } from "./ConfigMapsSecretsContextMenu";
import { ConfigDataModal } from "./ConfigDataModal";
import { ResourceYamlModal } from "./ResourceYamlModal";
import { kubeApi } from "../../services/kubeApi";
import { ipc } from "../../../wailsjs/go/models";
import { clearApiError, reportApiError } from "../../hooks/useNotificationStore";
import { EmptyList, NameCell, ResourceTable } from "../Common/ResourceTable";
import { SegmentedFilter, ViewToolbar } from "../Common/ViewToolbar";

export type ConfigMapColumnKey = "name" | "namespace" | "keysCount" | "age";

export const CONFIGMAP_COLUMNS: ColumnDefinition<ConfigMapColumnKey>[] = [
  {
    key: "name",
    label: "Name",
    defaultWidth: 280,
    minWidth: 160,
    align: "left",
    required: true,
    resizable: true,
    sortable: true,
  },
  {
    key: "namespace",
    label: "Namespace",
    defaultWidth: 160,
    minWidth: 100,
    align: "left",
    resizable: true,
    sortable: true,
  },
  {
    key: "keysCount",
    label: "Keys",
    defaultWidth: 120,
    minWidth: 80,
    align: "right",
    resizable: true,
    sortable: true,
  },
  {
    key: "age",
    label: "Age",
    defaultWidth: 100,
    minWidth: 70,
    align: "left",
    resizable: true,
    sortable: true,
  },
];

export type SecretColumnKey = "name" | "namespace" | "type" | "keysCount" | "age";

export const SECRET_COLUMNS: ColumnDefinition<SecretColumnKey>[] = [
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
    key: "namespace",
    label: "Namespace",
    defaultWidth: 150,
    minWidth: 100,
    align: "left",
    resizable: true,
    sortable: true,
  },
  {
    key: "type",
    label: "Type",
    defaultWidth: 180,
    minWidth: 110,
    align: "left",
    resizable: true,
    sortable: true,
  },
  {
    key: "keysCount",
    label: "Keys",
    defaultWidth: 120,
    minWidth: 80,
    align: "right",
    resizable: true,
    sortable: true,
  },
  {
    key: "age",
    label: "Age",
    defaultWidth: 100,
    minWidth: 70,
    align: "left",
    resizable: true,
    sortable: true,
  },
];

interface ConfigMapsSecretsViewProps {
  activeNamespace: string;
  activeContext?: string;
  onToast: (msg: string, type?: "info" | "success" | "warning" | "error") => void;
  onCountsChange?: () => void;
  mutationsDisabled?: boolean;
}

export const ConfigMapsSecretsView: React.FC<ConfigMapsSecretsViewProps> = ({
  activeNamespace,
  activeContext = "current",
  onToast,
  onCountsChange,
  mutationsDisabled = false,
}) => {
  const [activeTab, setActiveTab] = useState<"configmaps" | "secrets">("configmaps");
  const [searchTerm, setSearchTerm] = useState("");
  const searchRef = useRef<HTMLInputElement>(null);
  const [configMapsList, setConfigMapsList] = useState<ipc.ConfigMapSummary[]>([]);
  const [secretsList, setSecretsList] = useState<ipc.SecretSummary[]>([]);
  const [loading, setLoading] = useState(false);
  const [loadFailed, setLoadFailed] = useState({ configmaps: false, secrets: false });

  type Target = { type: "configmap" | "secret"; item: ipc.ConfigMapSummary | ipc.SecretSummary };
  const [dataTarget, setDataTarget] = useState<Target | null>(null);
  const [yamlTarget, setYamlTarget] = useState<Target | null>(null);
  const [rowMenu, setRowMenu] = useState<(Target & { position: { x: number; y: number } }) | null>(null);
  const [deleteConfirmTarget, setDeleteConfirmTarget] = useState<{
    kind: "configmap" | "secret";
    item: ipc.ConfigMapSummary | ipc.SecretSummary;
  } | null>(null);
  const [isDeleting, setIsDeleting] = useState(false);

  // Sequence number of the latest list request; older responses are ignored
  const fetchSeqRef = useRef(0);

  const fetchData = async () => {
    const seq = ++fetchSeqRef.current;
    setLoading(true);
    const [cmResult, secResult] = await Promise.allSettled([
      kubeApi.getConfigMaps(activeNamespace),
      kubeApi.getSecrets(activeNamespace),
    ]);
    if (seq !== fetchSeqRef.current) return;
    setConfigMapsList((cmResult.status === "fulfilled" && cmResult.value) || []);
    setSecretsList((secResult.status === "fulfilled" && secResult.value) || []);
    setLoadFailed({ configmaps: cmResult.status === "rejected", secrets: secResult.status === "rejected" });
    if (cmResult.status === "rejected") reportApiError(cmResult.reason, "load configmaps", activeNamespace);
    else clearApiError("load configmaps");
    if (secResult.status === "rejected") reportApiError(secResult.reason, "load secrets", activeNamespace);
    else clearApiError("load secrets");
    onCountsChange?.();
    setLoading(false);
  };

  useEffect(() => {
    fetchData();
    // oxlint-disable-next-line react-hooks/exhaustive-deps -- fetchData is new on every render; listing it would refetch endlessly
  }, [activeNamespace]);

  const cmTable = useTableColumns<ConfigMapColumnKey>({
    resourceKey: "configmaps",
    columns: CONFIGMAP_COLUMNS,
    defaultSort: { column: "name", direction: "asc" },
  });
  const secTable = useTableColumns<SecretColumnKey>({
    resourceKey: "secrets",
    columns: SECRET_COLUMNS,
    defaultSort: { column: "name", direction: "asc" },
  });

  const handleDeleteConfirm = async () => {
    if (!deleteConfirmTarget || mutationsDisabled) return;
    setIsDeleting(true);
    const { kind, item } = deleteConfirmTarget;

    try {
      if (kind === "configmap") {
        await kubeApi.deleteConfigMap(activeContext, item.namespace, item.name);
        onToast(`ConfigMap "${item.name}" deleted`, "success");
      } else {
        await kubeApi.deleteSecret(activeContext, item.namespace, item.name);
        onToast(`Secret "${item.name}" deleted`, "success");
      }
      setDeleteConfirmTarget(null);
      await fetchData();
    } catch (err: any) {
      console.error(`Failed to delete ${kind}:`, err);
      onToast(`Could not delete ${kind} "${item.name}": ${err?.message || err}`, "error");
    } finally {
      setIsDeleting(false);
    }
  };

  const configMaps = useMemo(() => {
    const q = searchTerm.toLowerCase().trim();
    const matches = configMapsList.filter((cm) => [cm.name, cm.namespace].some((v) => v?.toLowerCase().includes(q)));
    return sortRows(matches, cmTable.sortConfig);
  }, [configMapsList, searchTerm, cmTable.sortConfig]);

  const secrets = useMemo(() => {
    const q = searchTerm.toLowerCase().trim();
    const matches = secretsList.filter((sec) =>
      [sec.name, sec.namespace, sec.type].some((v) => v?.toLowerCase().includes(q))
    );
    return sortRows(matches, secTable.sortConfig);
  }, [secretsList, searchTerm, secTable.sortConfig]);

  const renderCell = (type: Target["type"], key: string, item: Target["item"]) => {
    if (key === "name") {
      return <NameCell name={item.name} onOpen={() => setDataTarget({ type, item })} onToast={onToast} />;
    }
    const value = String(item[key as keyof typeof item] ?? "");
    return <span title={value}>{value}</span>;
  };

  const toolbar = {
    search: searchTerm,
    onSearch: setSearchTerm,
    searchRef,
    onRefresh: fetchData,
    refreshing: loading,
    tabs: (
      <SegmentedFilter
        label="Resource type"
        options={[
          { value: "configmaps", label: "ConfigMaps", count: configMaps.length },
          { value: "secrets", label: "Secrets", count: secrets.length },
        ]}
        value={activeTab}
        onChange={setActiveTab}
      />
    ),
  };
  const shared = {
    getKey: (item: Target["item"]) => `${item.namespace}/${item.name}`,
    getName: (item: Target["item"]) => item.name,
    searchRef,
    empty: (
      <EmptyList
        what={activeTab === "secrets" ? "secrets" : "ConfigMaps"}
        failed={loadFailed[activeTab]}
        search={searchTerm}
        onClearSearch={() => setSearchTerm("")}
        onRetry={fetchData}
        namespace={activeNamespace}
      />
    ),
  };

  return (
    <div className="flex-1 flex flex-col h-full overflow-hidden">
      {activeTab === "configmaps" ? (
        <>
          <ViewToolbar
            {...toolbar}
            title="ConfigMaps"
            shown={configMaps.length}
            total={configMapsList.length}
            searchLabel="Search ConfigMaps"
            historyKey="config-configmaps-search"
            table={cmTable}
          />
          <ResourceTable
            {...shared}
            label="ConfigMaps"
            table={cmTable}
            items={configMaps}
            loading={loading && configMapsList.length === 0}
            renderCell={(key, item) => renderCell("configmap", key, item)}
            onOpen={(item) => setDataTarget({ type: "configmap", item })}
            onMenu={(item, position) => setRowMenu({ type: "configmap", item, position })}
          />
        </>
      ) : (
        <>
          <ViewToolbar
            {...toolbar}
            title="Secrets"
            shown={secrets.length}
            total={secretsList.length}
            searchLabel="Search secrets"
            historyKey="config-secrets-search"
            table={secTable}
          />
          <ResourceTable
            {...shared}
            label="Secrets"
            table={secTable}
            items={secrets}
            loading={loading && secretsList.length === 0}
            renderCell={(key, item) => renderCell("secret", key, item)}
            onOpen={(item) => setDataTarget({ type: "secret", item })}
            onMenu={(item, position) => setRowMenu({ type: "secret", item, position })}
          />
        </>
      )}

      {rowMenu && (
        <ConfigMapsSecretsContextMenu
          {...rowMenu}
          onClose={() => setRowMenu(null)}
          onViewData={(item) => setDataTarget({ type: rowMenu.type, item })}
          onInspectYaml={(item) => setYamlTarget({ type: rowMenu.type, item })}
          onDelete={(item) => setDeleteConfirmTarget({ kind: rowMenu.type, item })}
          onToast={onToast}
          mutationsDisabled={mutationsDisabled}
        />
      )}
      {dataTarget && (
        <ConfigDataModal
          onClose={() => setDataTarget(null)}
          kind={dataTarget.type}
          namespace={dataTarget.item.namespace}
          name={dataTarget.item.name}
        />
      )}
      {yamlTarget && (
        <ResourceYamlModal
          onClose={() => setYamlTarget(null)}
          kind={yamlTarget.type}
          namespace={yamlTarget.item.namespace}
          name={yamlTarget.item.name}
        />
      )}
      {deleteConfirmTarget && (
        <ConfirmDialog
          isOpen
          onClose={() => setDeleteConfirmTarget(null)}
          onConfirm={handleDeleteConfirm}
          title={`Delete ${deleteConfirmTarget.kind === "secret" ? "secret" : "ConfigMap"}`}
          danger
          context={activeContext}
          namespace={deleteConfirmTarget.item.namespace}
          itemName={deleteConfirmTarget.item.name}
          isSubmitting={isDeleting}
          mutationsDisabled={mutationsDisabled}
          description="This cannot be undone. Pods that use it may fail, or not start again."
        />
      )}
    </div>
  );
};
