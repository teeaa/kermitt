import React, { useState, useEffect, useMemo, useCallback, useRef } from "react";
import { HistoryInput } from "../Common/HistoryInput";
import {
  Search,
  CheckCircle2,
  AlertCircle,
  RotateCw,
  Copy,
  Check,
  XCircle,
  Layers,
  LucideIcon,
  Sliders,
} from "lucide-react";
import {
  useTableColumns,
  ColumnDefinition,
  parseAgeToSeconds,
} from "../../hooks/useTableColumns";
import { ColumnVisibilityMenu } from "../Common/ColumnVisibilityMenu";
import { ResizableTableHead } from "../Common/ResizableTableHead";
import { WorkloadContextMenu, WorkloadItem } from "./WorkloadContextMenu";
import { WorkloadDetailsModal } from "./WorkloadDetailsModal";
import { ScaleReplicasModal } from "../Common/ScaleReplicasModal";
import { ConfirmDialog } from "../Common/ConfirmDialog";
import { kubeApi } from "../../services/kubeApi";
import { clearApiError, reportApiError } from "../../hooks/useNotificationStore";
import { useCopy } from "../../hooks/useCopy";
import { menuPositionAt } from "../../hooks/useDismissableMenu";
import { useWorkloadRefresh } from "../../hooks/useWorkloadRefresh";
import { useTableDensity } from "../../context/TableDensityContext";

export interface WorkloadsViewProps<T extends WorkloadItem> {
  activeNamespace: string;
  activeContext?: string;
  onToast: (msg: string) => void;
  onSwitchToPods: () => void;
  mutationsDisabled?: boolean;
  onShowPods?: (workloadName: string, namespace: string) => void;
  onViewLogs?: (item: T) => void;
}

/** What differs between workload kinds. Define it outside the component: its values are hook dependencies. */
export interface WorkloadKindConfig<T extends WorkloadItem, TKey extends string> {
  kind: "Deployment" | "StatefulSet";
  resourceKey: "deployments" | "statefulsets";
  icon: LucideIcon;
  columns: ColumnDefinition<TKey>[];
  searchKeys: (keyof T)[];
  list: (namespace: string) => Promise<T[]>;
  copyDetailLabel: string;
  getCopyDetail: (item: T) => string | Promise<string>;
  restartNote: string;
  deleteNote: string;
}

const STATUS_FILTERS = [
  { value: "ALL", label: "All", active: "bg-slate-800 text-slate-100", hover: "hover:text-slate-200" },
  {
    value: "READY",
    label: "Ready",
    active: "bg-emerald-950 text-emerald-300 border border-emerald-800",
    hover: "hover:text-emerald-400",
  },
  {
    value: "PROGRESSING",
    label: "Progressing",
    active: "bg-blue-950 text-blue-300 border border-blue-800",
    hover: "hover:text-blue-400",
  },
  {
    value: "DEGRADED",
    label: "Degraded",
    active: "bg-rose-950 text-rose-300 border border-rose-800",
    hover: "hover:text-rose-400",
  },
];

function StatusBadge({ status, padding }: { status: string; padding: string }) {
  const base = `inline-flex items-center space-x-1 ${padding} rounded-full text-[11px] font-sans font-medium border`;
  if (status === "Ready") {
    return (
      <span className={`${base} bg-emerald-500/10 text-emerald-400 border-emerald-500/30`}>
        <CheckCircle2 className="w-3 h-3 flex-shrink-0" />
        <span>Ready</span>
      </span>
    );
  }
  if (status === "Progressing") {
    return (
      <span className={`${base} bg-blue-500/10 text-blue-400 border-blue-500/30`}>
        <span className="w-1.5 h-1.5 rounded-full bg-blue-400 animate-ping" />
        <span>Progressing</span>
      </span>
    );
  }
  return (
    <span className={`${base} bg-rose-500/10 text-rose-400 border-rose-500/30`}>
      <AlertCircle className="w-3 h-3 flex-shrink-0" />
      <span>Degraded</span>
    </span>
  );
}

function compareBy<T extends WorkloadItem>(column: string, a: T, b: T): number {
  if (column === "age") return parseAgeToSeconds(a.age) - parseAgeToSeconds(b.age);
  if (column === "ready") {
    const ratio = (item: T) => (item.totalReplicas > 0 ? item.readyReplicas / item.totalReplicas : 0);
    return ratio(a) - ratio(b) || a.readyReplicas - b.readyReplicas;
  }
  const valA = a[column as keyof T];
  const valB = b[column as keyof T];
  return typeof valA === "number" && typeof valB === "number"
    ? valA - valB
    : String(valA).localeCompare(String(valB));
}

/** The list of Deployments or StatefulSets, with its menu, details and actions */
export function WorkloadsView<T extends WorkloadItem, TKey extends string>({
  config,
  activeNamespace,
  activeContext = "",
  onToast,
  onSwitchToPods,
  mutationsDisabled = false,
  onShowPods,
  onViewLogs,
}: WorkloadsViewProps<T> & { config: WorkloadKindConfig<T, TKey> }) {
  const { kind, resourceKey, icon: Icon, columns, searchKeys, list } = config;
  const { copyDetailLabel, getCopyDetail, restartNote, deleteNote } = config;
  const noun = kind === "Deployment" ? "deployment" : "statefulset";
  const [searchTerm, setSearchTerm] = useState("");
  const [statusFilter, setStatusFilter] = useState<string>("ALL");
  const { copiedItem, copy } = useCopy(onToast);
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

  // Context menu state
  const [rowContextMenu, setRowContextMenu] = useState<{
    x: number;
    y: number;
    item: T;
  } | null>(null);

  // Modals state
  const [detailsModal, setDetailsModal] = useState<{
    isOpen: boolean;
    item: T | null;
    tab: "yaml" | "spec" | "events";
  }>({
    isOpen: false,
    item: null,
    tab: "yaml",
  });

  const [scaleModal, setScaleModal] = useState<{
    isOpen: boolean;
    item: T | null;
  }>({
    isOpen: false,
    item: null,
  });

  const [confirmDialog, setConfirmDialog] = useState<{
    isOpen: boolean;
    type: "restart" | "delete";
    item: T | null;
  }>({
    isOpen: false,
    type: "restart",
    item: null,
  });

  const [isConfirmSubmitting, setIsConfirmSubmitting] = useState(false);
  const [confirmError, setConfirmError] = useState<string | null>(null);

  const closeConfirmDialog = () => {
    setConfirmDialog({ isOpen: false, type: "restart", item: null });
    setConfirmError(null);
  };

  const handleScale = async (item: T, replicas: number) => {
    try {
      await kubeApi.scaleWorkload(activeContext, item.namespace, kind, item.name, replicas);
      onToast(`Scaled ${noun} "${item.name}" to ${replicas} replicas.`);
    } catch (err) {
      reportApiError(err, `scale ${noun} "${item.name}"`, item.namespace);
    }
    await fetchItems(true);
  };

  const handleConfirmAction = async () => {
    const { item, type } = confirmDialog;
    if (!item) return;
    setIsConfirmSubmitting(true);
    setConfirmError(null);
    try {
      if (type === "restart") {
        await kubeApi.restartRollout(activeContext, item.namespace, kind, item.name);
        onToast(`Rollout restart triggered for "${item.name}".`);
      } else {
        await kubeApi.deleteWorkload(activeContext, item.namespace, kind, item.name);
        onToast(`${kind} "${item.name}" deleted.`);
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
  const { visibleColumns, sortConfig } = table;

  const { densityClasses } = useTableDensity();

  const handleCopy = (text: string, label: string) =>
    copy(text, `Copied ${label} "${text}" to clipboard.`);

  const handleCopyDetail = async (item: T) => {
    try {
      handleCopy(await getCopyDetail(item), copyDetailLabel.toLowerCase());
    } catch (err: any) {
      onToast(`Could not read ${copyDetailLabel.toLowerCase()} for "${item.name}": ${err?.message || err}`);
    }
  };

  // Row right-click context menu handler (never opens row details or log drawer)
  const handleRowContextMenu = (e: React.MouseEvent, item: T) => {
    e.preventDefault();
    e.stopPropagation();
    setRowContextMenu({ ...menuPositionAt(e, 240, 280), item });
  };

  const filteredItems = useMemo(() => {
    const q = searchTerm.toLowerCase().trim();
    return items.filter(
      (item) =>
        (activeNamespace === "all" || item.namespace === activeNamespace) &&
        (!q || searchKeys.some((key) => String(item[key]).toLowerCase().includes(q))) &&
        (statusFilter === "ALL" || item.status.toUpperCase() === statusFilter)
    );
  }, [items, activeNamespace, searchTerm, searchKeys, statusFilter]);

  const sortedItems = useMemo(() => {
    if (!sortConfig) return filteredItems;
    const { column, direction } = sortConfig;
    const factor = direction === "asc" ? 1 : -1;
    return [...filteredItems].sort((a, b) => compareBy(column, a, b) * factor);
  }, [filteredItems, sortConfig]);

  const renderCell = (key: TKey, item: T) => {
    switch (key as string) {
      case "status":
        return <StatusBadge status={item.status} padding={densityClasses.badgePadding} />;
      case "name":
        return (
          <div className="flex items-center space-x-1.5 font-medium text-slate-200">
            <span className="truncate" title={item.name}>
              {item.name}
            </span>
            <button
              type="button"
              onClick={() => handleCopy(item.name, `${noun} name`)}
              title={`Copy ${noun} name`}
              className="opacity-0 group-hover:opacity-100 focus-visible:opacity-100 p-0.5 text-slate-500 hover:text-slate-300 rounded transition-opacity"
            >
              {copiedItem === item.name ? (
                <Check className="w-3 h-3 text-emerald-400" />
              ) : (
                <Copy className="w-3 h-3" />
              )}
            </button>
          </div>
        );
      case "namespace":
        return (
          <span className={`text-[11px] ${densityClasses.badgePadding} rounded bg-slate-800/80 text-slate-300 border border-slate-700/50`}>
            {item.namespace}
          </span>
        );
      case "ready":
        return (
          <span
            className={`font-semibold ${
              item.readyReplicas === item.totalReplicas ? "text-emerald-400" : "text-amber-400"
            }`}
          >
            {item.ready}
          </span>
        );
      default: {
        const text = String(item[key as keyof T] ?? "");
        return (
          <span className={key === "age" ? "text-slate-400" : "text-slate-300"} title={text}>
            {text}
          </span>
        );
      }
    }
  };

  return (
    <div className="flex flex-col h-full bg-slate-950 text-slate-200 overflow-hidden font-sans">
      {/* Top Header Controls */}
      <div className="p-4 border-b border-slate-800 bg-slate-900/60 flex flex-col sm:flex-row sm:items-center justify-between gap-3 flex-shrink-0">
        <div className="flex items-center space-x-3">
          <div className="flex items-center space-x-2">
            <div className="w-8 h-8 rounded-lg bg-cyan-500/20 text-cyan-400 border border-cyan-500/30 flex items-center justify-center flex-shrink-0">
              <Icon className="w-4 h-4" />
            </div>
            <div>
              <h1 className="text-base font-semibold text-slate-100 flex items-center space-x-2">
                <span>{kind}s</span>
                <span className="text-xs px-2.5 py-0.5 bg-slate-800 text-slate-300 rounded-full font-mono font-normal border border-slate-700/60">
                  {activeNamespace === "all" ? "All Namespaces" : activeNamespace}
                </span>
              </h1>
              <p className="text-xs text-slate-400 mt-0.5">
                Showing {sortedItems.length} of {items.length} {resourceKey}
              </p>
            </div>
          </div>
        </div>

        {/* Search & Quick Status Filters */}
        <div className="flex items-center space-x-2.5">
          <div className="hidden md:flex items-center p-0.5 bg-slate-950 border border-slate-800 rounded-lg text-xs">
            {STATUS_FILTERS.map(({ value, label, active, hover }) => (
              <button
                key={value}
                type="button"
                onClick={() => setStatusFilter(value)}
                className={`px-2.5 py-1 rounded-md transition-colors ${
                  statusFilter === value ? `font-medium ${active}` : `text-slate-400 ${hover}`
                }`}
              >
                {label}
              </button>
            ))}
          </div>

          <div className="relative min-w-[200px]">
            <Search className="w-3.5 h-3.5 text-slate-500 absolute left-2.5 top-1/2 -translate-y-1/2 z-10 pointer-events-none" />
            <HistoryInput
              historyKey={`${resourceKey}-search`}
              placeholder={`Search ${resourceKey}...`}
              value={searchTerm}
              onChange={setSearchTerm}
              className="w-full bg-slate-950 border border-slate-800 focus:border-cyan-500 rounded-md pl-8 pr-7 py-1.5 text-xs text-slate-200 placeholder-slate-500 focus:outline-none transition-colors"
            />
            {searchTerm && (
              <button
                type="button"
                onClick={() => setSearchTerm("")}
                className="absolute right-2 top-1/2 -translate-y-1/2 text-slate-500 hover:text-slate-300"
              >
                <XCircle className="w-3.5 h-3.5" />
              </button>
            )}
          </div>

          {/* Quick Column Settings Trigger */}
          <button
            type="button"
            onClick={(e) => {
              const rect = e.currentTarget.getBoundingClientRect();
              table.setContextMenu({ x: rect.left, y: rect.bottom + 5 });
            }}
            title="Customize columns"
            className="p-1.5 rounded-md text-slate-400 hover:text-slate-200 hover:bg-slate-800 transition-colors border border-slate-700/60"
          >
            <Sliders className="w-3.5 h-3.5" />
          </button>
        </div>
      </div>

      {/* Main Table Area with Horizontal Scroll & Right Padding */}
      <div className="flex-1 overflow-auto select-text pr-4 sm:pr-6">
        <table className="w-full text-left border-collapse table-fixed select-none">
          <ResizableTableHead table={table} onAutoFit={(key) => table.handleAutoFitColumn(key, filteredItems)} />
          <tbody className="divide-y divide-slate-800/60 text-xs">
            {loading ? (
              <tr>
                <td
                  colSpan={visibleColumns.length}
                  className="py-16 text-center text-slate-500"
                >
                  <div className="table-message space-y-2">
                    <RotateCw className="w-8 h-8 text-cyan-400 animate-spin" />
                    <span className="text-slate-300 font-medium">
                      Loading {resourceKey}...
                    </span>
                  </div>
                </td>
              </tr>
            ) : sortedItems.length === 0 ? (
              <tr>
                <td
                  colSpan={visibleColumns.length}
                  className="py-16 text-center text-slate-500"
                >
                  <div className="table-message space-y-2">
                    <Icon className="w-8 h-8 text-slate-600" />
                    <span className="text-slate-300 font-medium">
                      {loadFailed
                        ? `Couldn't load ${resourceKey}`
                        : activeNamespace === "all"
                        ? `No ${resourceKey} found in cluster`
                        : `No ${resourceKey} found in namespace "${activeNamespace}"`}
                    </span>
                    <button
                      type="button"
                      onClick={onSwitchToPods}
                      className="text-cyan-400 hover:underline text-xs"
                    >
                      Return to Pods view
                    </button>
                  </div>
                </td>
              </tr>
            ) : (
              sortedItems.map((item) => (
                <tr
                  key={`${item.namespace}/${item.name}`}
                  onContextMenu={(e) => handleRowContextMenu(e, item)}
                  className={`transition-colors group hover:bg-slate-900/70 select-none ${densityClasses.rowHeight}`}
                >
                  {visibleColumns.map((col) => (
                    <td
                      key={col.key}
                      className={`${densityClasses.cellPadding} ${densityClasses.textSize} truncate font-mono ${
                        col.align === "center" ? "text-center" : ""
                      }`}
                    >
                      {renderCell(col.key, item)}
                    </td>
                  ))}
                </tr>
              ))
            )}
          </tbody>
        </table>
      </div>

      {/* Footer Banner */}
      <div className="px-4 py-2 bg-slate-900/80 border-t border-slate-800 text-[11px] text-slate-400 flex items-center justify-between flex-shrink-0">
        <div className="flex items-center space-x-2">
          <Layers className="w-3.5 h-3.5 text-cyan-400" />
          <span>{kind}s Engine • Apps/v1</span>
        </div>
        <button
          type="button"
          onClick={onSwitchToPods}
          className="text-xs text-cyan-400 hover:text-cyan-300 hover:underline flex items-center space-x-1"
        >
          <span>Switch back to Workload Pods →</span>
        </button>
      </div>

      {/* Header Context Menu Popover (Column Visibility) */}
      <ColumnVisibilityMenu
        columns={table.columns}
        columnVisibility={table.columnVisibility}
        onToggleVisibility={table.toggleColumnVisibility}
        onResetToDefaults={table.resetToDefaults}
        onClose={table.closeContextMenu}
        position={table.contextMenu}
        menuRef={table.contextMenuRef}
      />

      {/* Row Context Menu */}
      <WorkloadContextMenu
        kind={kind}
        item={rowContextMenu?.item ?? null}
        position={rowContextMenu}
        onClose={() => setRowContextMenu(null)}
        onInspectDetails={(item, tab) => setDetailsModal({ isOpen: true, item, tab })}
        onShowPods={(item) => (onShowPods ? onShowPods(item.name, item.namespace) : onSwitchToPods())}
        onCopyName={(item) => handleCopy(item.name, `${noun} name`)}
        copyDetailLabel={copyDetailLabel}
        onCopyDetail={handleCopyDetail}
        onRestartRollout={(item) => setConfirmDialog({ isOpen: true, type: "restart", item })}
        onScaleReplicas={(item) => setScaleModal({ isOpen: true, item })}
        onDelete={(item) => setConfirmDialog({ isOpen: true, type: "delete", item })}
        onViewLogs={onViewLogs}
        mutationsDisabled={mutationsDisabled}
      />

      {/* Workload Details Modal */}
      <WorkloadDetailsModal
        item={detailsModal.item}
        resourceType={noun}
        isOpen={detailsModal.isOpen}
        initialTab={detailsModal.tab}
        onClose={() => setDetailsModal((prev) => ({ ...prev, isOpen: false }))}
      />

      {/* Scale Replicas Modal */}
      {scaleModal.item && (
        <ScaleReplicasModal
          isOpen={scaleModal.isOpen}
          onClose={() => setScaleModal({ isOpen: false, item: null })}
          onScale={(newReplicas) => scaleModal.item && handleScale(scaleModal.item, newReplicas)}
          itemName={scaleModal.item.name}
          resourceType={noun}
          namespace={scaleModal.item.namespace}
          currentReplicas={scaleModal.item.totalReplicas}
          mutationsDisabled={mutationsDisabled}
        />
      )}

      {/* Confirm Dialog (Restart Rollout / Delete) */}
      {confirmDialog.item && (
        <ConfirmDialog
          isOpen={confirmDialog.isOpen}
          onClose={closeConfirmDialog}
          onConfirm={handleConfirmAction}
          isSubmitting={isConfirmSubmitting}
          mutationsDisabled={mutationsDisabled}
          errorMessage={confirmError}
          title={
            confirmDialog.type === "restart"
              ? `Restart ${kind} Rollout`
              : `Delete ${kind}`
          }
          actionType={confirmDialog.type === "restart" ? "restart" : "delete"}
          context={activeContext}
          namespace={confirmDialog.item.namespace}
          itemName={confirmDialog.item.name}
          confirmLabel={
            confirmDialog.type === "restart"
              ? "Confirm & Restart Rollout"
              : `Confirm & Delete ${kind}`
          }
          description={
            confirmDialog.type === "restart"
              ? `Are you sure you want to perform a rolling restart for ${noun} "${confirmDialog.item.name}"? ${restartNote}`
              : `Are you sure you want to permanently delete ${noun} "${confirmDialog.item.name}"? ${deleteNote}`
          }
        />
      )}
    </div>
  );
}
