import { useState, useEffect, useMemo, useCallback, useRef } from "react";
import { useTableColumns, ColumnDefinition, sortRows } from "../../hooks/useTableColumns";
import { WorkloadContextMenu, WorkloadItem } from "./WorkloadContextMenu";
import { WorkloadDetailsModal, WorkloadDetailsTab } from "./WorkloadDetailsModal";
import { ScaleReplicasModal } from "../Common/ScaleReplicasModal";
import { ConfirmDialog } from "../Common/ConfirmDialog";
import { kubeApi } from "../../services/kubeApi";
import { clearApiError, reportApiError } from "../../hooks/useNotificationStore";
import { useCopy } from "../../hooks/useCopy";
import { useWorkloadRefresh } from "../../hooks/useWorkloadRefresh";
import { EmptyList, NameCell, ResourceTable, TableMessage } from "../Common/ResourceTable";
import { StatusBadge } from "../Common/StatusBadge";
import { SegmentedFilter, ViewToolbar } from "../Common/ViewToolbar";

export interface WorkloadsViewProps<T extends WorkloadItem> {
  activeNamespace: string;
  activeContext?: string;
  onToast: (msg: string) => void;
  mutationsDisabled?: boolean;
  onShowPods: (workloadName: string, namespace: string) => void;
  onViewLogs?: (item: T) => void;
}

/** What differs between workload kinds. Define it outside the component: its values are hook dependencies. */
export interface WorkloadKindConfig<T extends WorkloadItem, TKey extends string> {
  kind: "Deployment" | "StatefulSet";
  resourceKey: "deployments" | "statefulsets";
  columns: ColumnDefinition<TKey>[];
  searchKeys: (keyof T)[];
  list: (namespace: string) => Promise<T[]>;
  copyDetailLabel: string;
  getCopyDetail: (item: T) => string | Promise<string>;
  restartNote: string;
  deleteNote: string;
}

const STATUSES = ["Ready", "Progressing", "Degraded"];

/** By the share of pods that are ready, then by how many */
function compareReady(a: WorkloadItem, b: WorkloadItem): number {
  const ratio = (item: WorkloadItem) => (item.totalReplicas > 0 ? item.readyReplicas / item.totalReplicas : 0);
  return ratio(a) - ratio(b) || a.readyReplicas - b.readyReplicas;
}

/** The list of Deployments or StatefulSets, with its menu, details and actions */
export function WorkloadsView<T extends WorkloadItem, TKey extends string>({
  config,
  activeNamespace,
  activeContext = "",
  onToast,
  mutationsDisabled = false,
  onShowPods,
  onViewLogs,
}: WorkloadsViewProps<T> & { config: WorkloadKindConfig<T, TKey> }) {
  const { kind, resourceKey, columns, searchKeys, list } = config;
  const { copyDetailLabel, getCopyDetail, restartNote, deleteNote } = config;
  const noun = kind === "Deployment" ? "deployment" : "StatefulSet";
  const [searchTerm, setSearchTerm] = useState("");
  const searchRef = useRef<HTMLInputElement>(null);
  const [statusFilter, setStatusFilter] = useState("ALL");
  const { copy } = useCopy(onToast);
  const [items, setItems] = useState<T[]>([]);
  const [loading, setLoading] = useState(false);
  const [loadFailed, setLoadFailed] = useState(false);

  // Sequence number of the latest list request; older responses are ignored
  const fetchSeqRef = useRef(0);

  const fetchItems = useCallback(
    async (silent = false) => {
      const seq = ++fetchSeqRef.current;
      if (!silent) setLoading(true);
      try {
        const data = await list(activeNamespace);
        if (seq !== fetchSeqRef.current) return;
        setItems(data.map((item) => ({ ...item, status: item.status || "Ready" })));
        setLoadFailed(false);
        clearApiError(`load ${resourceKey}`);
      } catch (err) {
        if (seq !== fetchSeqRef.current) return;
        console.error(`[WORKLOADS] Failed to fetch ${resourceKey}:`, err);
        // A failed background refresh keeps the last known rows on screen
        if (!silent) {
          setItems([]);
          setLoadFailed(true);
          reportApiError(err, `load ${resourceKey}`, activeNamespace);
        }
      } finally {
        // Always clear: a silent refresh may have superseded the request that set it
        if (seq === fetchSeqRef.current) setLoading(false);
      }
    },
    [activeNamespace, list, resourceKey]
  );

  useEffect(() => {
    fetchItems();
    return () => {
      // oxlint-disable-next-line react-hooks/exhaustive-deps -- a counter, not a DOM node; the latest value is wanted
      fetchSeqRef.current++;
    };
  }, [fetchItems]);

  useWorkloadRefresh(() => fetchItems(true));

  const [rowMenu, setRowMenu] = useState<{ position: { x: number; y: number }; item: T } | null>(null);
  const [details, setDetails] = useState<{ item: T; tab: WorkloadDetailsTab } | null>(null);
  const [scaleItem, setScaleItem] = useState<T | null>(null);
  const [confirmDialog, setConfirmDialog] = useState<{ type: "restart" | "delete"; item: T } | null>(null);
  const [isConfirmSubmitting, setIsConfirmSubmitting] = useState(false);
  const [confirmError, setConfirmError] = useState<string | null>(null);

  const closeConfirmDialog = () => {
    setConfirmDialog(null);
    setConfirmError(null);
  };

  const handleScale = async (item: T, replicas: number) => {
    try {
      await kubeApi.scaleWorkload(activeContext, item.namespace, kind, item.name, replicas);
      onToast(`Scaled ${noun} "${item.name}" to ${replicas} ${replicas === 1 ? "replica" : "replicas"}`);
    } catch (err) {
      reportApiError(err, `scale ${noun} "${item.name}"`, item.namespace);
    }
    await fetchItems(true);
  };

  const handleConfirmAction = async () => {
    if (!confirmDialog) return;
    const { item, type } = confirmDialog;
    setIsConfirmSubmitting(true);
    setConfirmError(null);
    try {
      if (type === "restart") {
        await kubeApi.restartRollout(activeContext, item.namespace, kind, item.name);
        onToast(`Restarting the rollout of ${noun} "${item.name}"`);
      } else {
        await kubeApi.deleteWorkload(activeContext, item.namespace, kind, item.name);
        onToast(`${kind} "${item.name}" deleted`);
      }
      closeConfirmDialog();
    } catch (err: any) {
      setConfirmError(err?.message || String(err));
    } finally {
      setIsConfirmSubmitting(false);
    }
    await fetchItems(true);
  };

  const table = useTableColumns<TKey>({ resourceKey, columns });

  const handleCopyDetail = async (item: T) => {
    try {
      const text = await getCopyDetail(item);
      copy(text, `Copied ${copyDetailLabel} "${text}"`);
    } catch (err: any) {
      onToast(`Could not read the ${copyDetailLabel} of "${item.name}": ${err?.message || err}`);
    }
  };

  // Before the status filter, whose buttons show how many there are of each
  const found = useMemo(() => {
    const q = searchTerm.toLowerCase().trim();
    return items.filter(
      (item) =>
        (activeNamespace === "all" || item.namespace === activeNamespace) &&
        (!q || searchKeys.some((key) => String(item[key]).toLowerCase().includes(q)))
    );
  }, [items, activeNamespace, searchTerm, searchKeys]);

  const rows = useMemo(
    () =>
      sortRows(
        found.filter((item) => statusFilter === "ALL" || item.status === statusFilter),
        table.sortConfig,
        (column, a, b) => (column === "ready" ? compareReady(a, b) : undefined)
      ),
    [found, statusFilter, table.sortConfig]
  );

  const renderCell = (key: TKey, item: T) => {
    switch (key as string) {
      case "status":
        return (
          <StatusBadge tone={item.status === "Ready" ? "ok" : item.status === "Progressing" ? "busy" : "bad"}>
            {item.status}
          </StatusBadge>
        );
      case "name":
        return <NameCell name={item.name} onOpen={() => setDetails({ item, tab: "details" })} onToast={onToast} />;
      case "ready":
        return (
          <span className={item.readyReplicas === item.totalReplicas ? "" : "text-amber-400 font-medium"}>
            {item.ready}
          </span>
        );
      default: {
        const text = String(item[key as keyof T] ?? "");
        return <span title={text}>{text}</span>;
      }
    }
  };

  const title = `${kind}s`;

  return (
    <div className="flex flex-col h-full overflow-hidden">
      <ViewToolbar
        title={title}
        shown={rows.length}
        total={items.length}
        search={searchTerm}
        onSearch={setSearchTerm}
        searchLabel={`Search ${noun}s`}
        searchRef={searchRef}
        historyKey={`${resourceKey}-search`}
        onRefresh={() => fetchItems()}
        refreshing={loading}
        table={table}
      >
        <SegmentedFilter
          label="Status"
          options={[
            { value: "ALL", label: "All" },
            ...STATUSES.map((status) => ({
              value: status,
              label: status,
              count: found.filter((item) => item.status === status).length,
              alert: status === "Degraded",
            })),
          ]}
          value={statusFilter}
          onChange={setStatusFilter}
        />
      </ViewToolbar>

      <ResourceTable
        label={title}
        table={table}
        items={rows}
        getKey={(item) => `${item.namespace}/${item.name}`}
        getName={(item) => item.name}
        renderCell={renderCell}
        loading={loading && items.length === 0}
        empty={
          found.length > 0 ? (
            <TableMessage title={`No ${noun} is ${statusFilter.toLowerCase()}`}>
              <button type="button" onClick={() => setStatusFilter("ALL")} className="btn">
                Show all
              </button>
            </TableMessage>
          ) : (
            <EmptyList
              what={`${noun}s`}
              failed={loadFailed}
              search={searchTerm}
              onClearSearch={() => setSearchTerm("")}
              onRetry={() => fetchItems()}
              namespace={activeNamespace}
            />
          )
        }
        onOpen={(item) => setDetails({ item, tab: "details" })}
        onMenu={(item, position) => setRowMenu({ item, position })}
        searchRef={searchRef}
      />

      {rowMenu && (
        <WorkloadContextMenu
          {...rowMenu}
          kind={kind}
          onClose={() => setRowMenu(null)}
          onInspectDetails={(item, tab) => setDetails({ item, tab })}
          onShowPods={(item) => onShowPods(item.name, item.namespace)}
          onCopyName={(item) => copy(item.name, `Copied "${item.name}"`)}
          copyDetailLabel={copyDetailLabel}
          onCopyDetail={handleCopyDetail}
          onRestartRollout={(item) => setConfirmDialog({ type: "restart", item })}
          onScaleReplicas={setScaleItem}
          onDelete={(item) => setConfirmDialog({ type: "delete", item })}
          onViewLogs={onViewLogs}
          mutationsDisabled={mutationsDisabled}
        />
      )}

      {details && (
        <WorkloadDetailsModal item={details.item} kind={kind} initialTab={details.tab} onClose={() => setDetails(null)} />
      )}

      {scaleItem && (
        <ScaleReplicasModal
          isOpen
          onClose={() => setScaleItem(null)}
          onScale={(replicas) => handleScale(scaleItem, replicas)}
          itemName={scaleItem.name}
          resourceType={kind === "Deployment" ? "deployment" : "statefulset"}
          namespace={scaleItem.namespace}
          currentReplicas={scaleItem.totalReplicas}
          mutationsDisabled={mutationsDisabled}
        />
      )}

      {confirmDialog && (
        <ConfirmDialog
          isOpen
          onClose={closeConfirmDialog}
          onConfirm={handleConfirmAction}
          isSubmitting={isConfirmSubmitting}
          mutationsDisabled={mutationsDisabled}
          errorMessage={confirmError}
          title={confirmDialog.type === "restart" ? "Restart rollout" : `Delete ${noun}`}
          danger={confirmDialog.type === "delete"}
          context={activeContext}
          namespace={confirmDialog.item.namespace}
          itemName={confirmDialog.item.name}
          description={confirmDialog.type === "restart" ? restartNote : deleteNote}
        />
      )}
    </div>
  );
}
