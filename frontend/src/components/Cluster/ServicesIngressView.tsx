import React, { useState, useEffect, useMemo, useRef } from "react";
import { useTableColumns, ColumnDefinition, sortRows } from "../../hooks/useTableColumns";
import { ServicesIngressContextMenu } from "./ServicesIngressContextMenu";
import { ResourceYamlModal } from "./ResourceYamlModal";
import { kubeApi } from "../../services/kubeApi";
import { ipc } from "../../../wailsjs/go/models";
import { clearApiError, reportApiError } from "../../hooks/useNotificationStore";
import { EmptyList, NameCell, ResourceTable } from "../Common/ResourceTable";
import { SegmentedFilter, ViewToolbar } from "../Common/ViewToolbar";

/** Columns whose values one copies into a terminal or browser */
const CODE_COLUMNS = ["clusterIp", "externalIp", "ports", "hosts", "endpoints"];

export type ServiceColumnKey =
  | "name"
  | "namespace"
  | "type"
  | "clusterIp"
  | "externalIp"
  | "ports"
  | "age";

export const SERVICE_COLUMNS: ColumnDefinition<ServiceColumnKey>[] = [
  {
    key: "name",
    label: "Name",
    defaultWidth: 240,
    minWidth: 150,
    align: "left",
    required: true,
    resizable: true,
    sortable: true,
  },
  {
    key: "namespace",
    label: "Namespace",
    defaultWidth: 130,
    minWidth: 90,
    align: "left",
    resizable: true,
    sortable: true,
  },
  {
    key: "type",
    label: "Type",
    defaultWidth: 130,
    minWidth: 90,
    align: "left",
    resizable: true,
    sortable: true,
  },
  {
    key: "clusterIp",
    label: "Cluster IP",
    defaultWidth: 140,
    minWidth: 100,
    align: "left",
    resizable: true,
    sortable: true,
  },
  {
    key: "externalIp",
    label: "External IP",
    defaultWidth: 140,
    minWidth: 100,
    align: "left",
    resizable: true,
    sortable: true,
  },
  {
    key: "ports",
    label: "Ports",
    defaultWidth: 180,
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

export type IngressColumnKey =
  | "name"
  | "namespace"
  | "hosts"
  | "endpoints"
  | "className"
  | "age";

export const INGRESS_COLUMNS: ColumnDefinition<IngressColumnKey>[] = [
  {
    key: "name",
    label: "Name",
    defaultWidth: 240,
    minWidth: 150,
    align: "left",
    required: true,
    resizable: true,
    sortable: true,
  },
  {
    key: "namespace",
    label: "Namespace",
    defaultWidth: 130,
    minWidth: 90,
    align: "left",
    resizable: true,
    sortable: true,
  },
  {
    key: "hosts",
    label: "Hosts",
    defaultWidth: 200,
    minWidth: 120,
    align: "left",
    resizable: true,
    sortable: true,
  },
  {
    key: "endpoints",
    label: "Endpoints",
    defaultWidth: 180,
    minWidth: 100,
    align: "left",
    resizable: true,
    sortable: true,
  },
  {
    key: "className",
    label: "Class",
    defaultWidth: 120,
    minWidth: 80,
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

interface ServicesIngressViewProps {
  activeNamespace: string;
  onToast: (msg: string) => void;
}

export const ServicesIngressView: React.FC<ServicesIngressViewProps> = ({
  activeNamespace,
  onToast,
}) => {
  const [activeTab, setActiveTab] = useState<"services" | "ingresses">("services");
  const [searchTerm, setSearchTerm] = useState("");
  const searchRef = useRef<HTMLInputElement>(null);
  const [servicesList, setServicesList] = useState<ipc.ServiceSummary[]>([]);
  const [ingressesList, setIngressesList] = useState<ipc.IngressSummary[]>([]);
  const [loading, setLoading] = useState(false);
  const [loadFailed, setLoadFailed] = useState({ services: false, ingresses: false });

  type Target = { type: "service" | "ingress"; item: ipc.ServiceSummary | ipc.IngressSummary };
  const [yamlTarget, setYamlTarget] = useState<Target | null>(null);
  const [rowMenu, setRowMenu] = useState<(Target & { position: { x: number; y: number } }) | null>(null);

  const fetchData = async () => {
    setLoading(true);
    const [svcResult, ingResult] = await Promise.allSettled([
      kubeApi.getServices(activeNamespace),
      kubeApi.getIngresses(activeNamespace),
    ]);
    setServicesList((svcResult.status === "fulfilled" && svcResult.value) || []);
    setIngressesList((ingResult.status === "fulfilled" && ingResult.value) || []);
    setLoadFailed({ services: svcResult.status === "rejected", ingresses: ingResult.status === "rejected" });
    if (svcResult.status === "rejected") reportApiError(svcResult.reason, "load services", activeNamespace);
    else clearApiError("load services");
    if (ingResult.status === "rejected") reportApiError(ingResult.reason, "load ingresses", activeNamespace);
    else clearApiError("load ingresses");
    setLoading(false);
  };

  useEffect(() => {
    fetchData();
    // oxlint-disable-next-line react-hooks/exhaustive-deps -- fetchData is new on every render; listing it would refetch endlessly
  }, [activeNamespace]);

  const svcTable = useTableColumns<ServiceColumnKey>({
    resourceKey: "services",
    columns: SERVICE_COLUMNS,
    defaultSort: { column: "name", direction: "asc" },
  });
  const ingTable = useTableColumns<IngressColumnKey>({
    resourceKey: "ingresses",
    columns: INGRESS_COLUMNS,
    defaultSort: { column: "name", direction: "asc" },
  });

  const services = useMemo(() => {
    const q = searchTerm.toLowerCase().trim();
    const matches = servicesList.filter(
      (s) =>
        (activeNamespace === "all" || s.namespace === activeNamespace) &&
        [s.name, s.namespace, s.type, s.clusterIp, s.externalIp, s.ports].some((v) => v?.toLowerCase().includes(q))
    );
    return sortRows(matches, svcTable.sortConfig);
  }, [servicesList, activeNamespace, searchTerm, svcTable.sortConfig]);

  const ingresses = useMemo(() => {
    const q = searchTerm.toLowerCase().trim();
    const matches = ingressesList.filter(
      (ing) =>
        (activeNamespace === "all" || ing.namespace === activeNamespace) &&
        [ing.name, ing.namespace, ing.hosts, ing.endpoints, ing.className].some((v) => v?.toLowerCase().includes(q))
    );
    return sortRows(matches, ingTable.sortConfig);
  }, [ingressesList, activeNamespace, searchTerm, ingTable.sortConfig]);

  const renderCell = (type: Target["type"], key: string, item: Target["item"]) => {
    if (key === "name") {
      return <NameCell name={item.name} onOpen={() => setYamlTarget({ type, item })} onToast={onToast} />;
    }
    const value = String(item[key as keyof typeof item] ?? "");
    return (
      <span className={CODE_COLUMNS.includes(key) ? "font-mono" : ""} title={value}>
        {value}
      </span>
    );
  };

  const isServices = activeTab === "services";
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
          { value: "services", label: "Services", count: services.length },
          { value: "ingresses", label: "Ingresses", count: ingresses.length },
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
        what={activeTab}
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
      {isServices ? (
        <>
          <ViewToolbar
            {...toolbar}
            title="Services"
            shown={services.length}
            total={servicesList.length}
            searchLabel="Search services"
            historyKey="services-ingress-services-search"
            table={svcTable}
          />
          <ResourceTable
            {...shared}
            label="Services"
            table={svcTable}
            items={services}
            loading={loading && servicesList.length === 0}
            renderCell={(key, item) => renderCell("service", key, item)}
            onOpen={(item) => setYamlTarget({ type: "service", item })}
            onMenu={(item, position) => setRowMenu({ type: "service", item, position })}
          />
        </>
      ) : (
        <>
          <ViewToolbar
            {...toolbar}
            title="Ingresses"
            shown={ingresses.length}
            total={ingressesList.length}
            searchLabel="Search ingresses"
            historyKey="services-ingress-ingresses-search"
            table={ingTable}
          />
          <ResourceTable
            {...shared}
            label="Ingresses"
            table={ingTable}
            items={ingresses}
            loading={loading && ingressesList.length === 0}
            renderCell={(key, item) => renderCell("ingress", key, item)}
            onOpen={(item) => setYamlTarget({ type: "ingress", item })}
            onMenu={(item, position) => setRowMenu({ type: "ingress", item, position })}
          />
        </>
      )}

      {rowMenu && (
        <ServicesIngressContextMenu
          {...rowMenu}
          onClose={() => setRowMenu(null)}
          onInspectYaml={(item, type) => setYamlTarget({ type, item })}
          onToast={onToast}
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
    </div>
  );
};
