import React, { useState, useMemo, useEffect, useRef } from "react";
import { Loader2 } from "lucide-react";
import { ipc } from "../../../wailsjs/go/models";
import { QuickToolItem, QuickToolId, ALL_QUICK_TOOLS } from "../../hooks/useQuickTools";
import { PodContextMenu } from "./PodContextMenu";
import { kubeApi } from "../../services/kubeApi";
import { useTableColumns, ColumnDefinition, sortRows } from "../../hooks/useTableColumns";
import { menuPointOf } from "../Common/ContextMenu";
import { EmptyList, NameCell, RowMenuCell, TableMessage } from "../Common/ResourceTable";
import { StatusBadge, StatusTone } from "../Common/StatusBadge";
import { SegmentedFilter, ViewToolbar } from "../Common/ViewToolbar";
import { useTableDensity } from "../../context/TableDensityContext";
import { useKeyboardNav } from "../../hooks/useKeyboardNav";
import { ResizableTableHead } from "../Common/ResizableTableHead";
import { useCopy } from "../../hooks/useCopy";
import { useVirtualRows } from "../../hooks/useVirtualRows";

export function isCompletedPod(pod: ipc.PodSummary): boolean {
  const s = String(pod.status || "").toLowerCase();
  return s === "completed" || s === "succeeded";
}

// A pod's status is whatever reason Kubernetes gives, so the healthy ones are listed, not the bad ones.
// GetClusterOverview in bridge.go counts the failing pods of the top bar by the same list.
const HEALTHY_STATUS = /^(Init:)?(Running|Pending|ContainerCreating|PodInitializing|Terminating)$/;

function hasIssue(pod: ipc.PodSummary): boolean {
  return !isCompletedPod(pod) && !HEALTHY_STATUS.test(pod.status);
}

const podKey = (pod: ipc.PodSummary) => `${pod.namespace}/${pod.name}`;

const STORAGE_KEY_SHOW_COMPLETED = "kermitt:show-completed-pods";

export type ColumnKey =
  | "status"
  | "name"
  | "namespace"
  | "ready"
  | "restarts"
  | "age"
  | "cpu"
  | "memory"
  | "ip"
  | "node"
  | "logs";

export const COLUMNS: ColumnDefinition<ColumnKey>[] = [
  {
    key: "status",
    label: "Status",
    defaultWidth: 170,
    minWidth: 80,
    align: "left",
    resizable: true,
    sortable: true,
  },
  {
    key: "name",
    label: "Name",
    defaultWidth: 280,
    minWidth: 120,
    align: "left",
    required: true,
    resizable: true,
    sortable: true,
  },
  {
    key: "namespace",
    label: "Namespace",
    defaultWidth: 130,
    minWidth: 80,
    align: "left",
    resizable: true,
    sortable: true,
  },
  {
    key: "ready",
    label: "Ready",
    defaultWidth: 90,
    minWidth: 70,
    align: "right",
    resizable: true,
    sortable: true,
  },
  {
    key: "restarts",
    label: "Restarts",
    defaultWidth: 90,
    minWidth: 70,
    align: "right",
    resizable: true,
    sortable: true,
  },
  {
    key: "age",
    label: "Age",
    defaultWidth: 80,
    minWidth: 65,
    align: "left",
    resizable: true,
    sortable: true,
  },
  {
    key: "cpu",
    label: "CPU",
    defaultWidth: 130,
    minWidth: 80,
    align: "left",
    resizable: true,
    sortable: true,
  },
  {
    key: "memory",
    label: "Memory",
    defaultWidth: 150,
    minWidth: 80,
    align: "left",
    resizable: true,
    sortable: true,
  },
  {
    key: "ip",
    label: "IP",
    defaultWidth: 125,
    minWidth: 80,
    align: "left",
    resizable: true,
    sortable: true,
  },
  {
    key: "node",
    label: "Node",
    defaultWidth: 150,
    minWidth: 80,
    align: "left",
    resizable: true,
    sortable: true,
  },
  {
    key: "logs",
    label: "Quick tools",
    defaultWidth: 180,
    minWidth: 120,
    align: "left",
    resizable: true,
    sortable: false,
  },
];

const STATUS_SEVERITY: Record<string, number> = {
  CrashLoopBackOff: 10,
  Failed: 9,
  Error: 8,
  Pending: 7,
  ContainerCreating: 6,
  Running: 5,
  Succeeded: 4,
  Completed: 3,
};

function parseCpuValue(val?: string): number {
  if (!val) return -1;
  const v = val.trim();
  if (v.endsWith("m")) {
    const n = parseFloat(v.slice(0, -1));
    return isNaN(n) ? -1 : n;
  }
  if (v.endsWith("u") || v.endsWith("n")) {
    const n = parseFloat(v.slice(0, -1));
    return isNaN(n) ? -1 : n / 1000;
  }
  const n = parseFloat(v);
  return isNaN(n) ? -1 : n * 1000;
}

function parseMemoryValue(val?: string): number {
  if (!val) return -1;
  const v = val.trim();
  if (v.endsWith("Ki")) return (parseFloat(v) || 0) * 1024;
  if (v.endsWith("Mi")) return (parseFloat(v) || 0) * 1024 * 1024;
  if (v.endsWith("Gi")) return (parseFloat(v) || 0) * 1024 * 1024 * 1024;
  if (v.endsWith("Ti")) return (parseFloat(v) || 0) * 1024 * 1024 * 1024 * 1024;
  const n = parseFloat(v);
  return isNaN(n) ? -1 : n;
}

/** Orders rows by columns whose text does not sort by itself */
function comparePods(column: ColumnKey, a: ipc.PodSummary, b: ipc.PodSummary): number | undefined {
  switch (column) {
    case "status":
      return (STATUS_SEVERITY[a.status] ?? 0) - (STATUS_SEVERITY[b.status] ?? 0) || a.status.localeCompare(b.status);
    case "ready": {
      const ratio = (pod: ipc.PodSummary) => (pod.totalContainers > 0 ? pod.readyContainers / pod.totalContainers : 0);
      return ratio(a) - ratio(b) || a.readyContainers - b.readyContainers;
    }
    case "restarts":
      return a.restartCount - b.restartCount;
    case "cpu":
      return parseCpuValue(a.cpuUsage || limitOf(a, "cpu")) - parseCpuValue(b.cpuUsage || limitOf(b, "cpu"));
    case "memory":
      return parseMemoryValue(a.memoryUsage || limitOf(a, "memory")) - parseMemoryValue(b.memoryUsage || limitOf(b, "memory"));
    case "node":
      return (a.nodeName || "").localeCompare(b.nodeName || "");
    default:
      return undefined;
  }
}

const limitOf = (pod: ipc.PodSummary, resource: "cpu" | "memory") =>
  (resource === "cpu" ? pod.cpuLimit || pod.cpuRequest : pod.memoryLimit || pod.memoryRequest) || "";

function statusTone(pod: ipc.PodSummary): StatusTone {
  if (hasIssue(pod)) return "bad";
  return pod.status === "Running" || isCompletedPod(pod) ? "ok" : "busy";
}

/** Text of a cell, to fit a column to it */
function cellText(pod: ipc.PodSummary, key: ColumnKey): string {
  switch (key) {
    case "ready":
      return `${pod.readyContainers}/${pod.totalContainers}`;
    case "restarts":
      return String(pod.restartCount);
    case "cpu":
      return `${pod.cpuUsage || "–"} / ${limitOf(pod, "cpu")}`;
    case "memory":
      return `${pod.memoryUsage || "–"} / ${limitOf(pod, "memory")}`;
    case "node":
      return pod.nodeName || "";
    case "logs":
      return "Quick tools";
    default:
      return pod[key] || "";
  }
}

/** What a pod uses now, and after the slash what it may use */
const Usage: React.FC<{ usage?: string; request?: string; limit?: string }> = ({ usage, request, limit }) => (
  <span title={`Uses ${usage || "an unknown amount"}. Requests ${request || "nothing"}, limited to ${limit || "nothing"}.`}>
    <span className="text-slate-200">{usage || "–"}</span>
    {(limit || request) && ` / ${limit || request}`}
  </span>
);

export type PodStatusFilter = "ALL" | "RUNNING" | "ISSUES" | "PENDING" | "COMPLETED";

const MATCHES: Record<PodStatusFilter, (pod: ipc.PodSummary) => boolean> = {
  ALL: () => true,
  RUNNING: (pod) => pod.status === "Running",
  ISSUES: hasIssue,
  PENDING: (pod) => pod.status === "Pending",
  COMPLETED: isCompletedPod,
};

const FILTER_LABELS: Record<PodStatusFilter, string> = {
  ALL: "All",
  RUNNING: "Running",
  ISSUES: "Issues",
  PENDING: "Pending",
  COMPLETED: "Completed",
};

interface PodTableProps {
  pods: ipc.PodSummary[];
  selectedPod: ipc.PodSummary | null;
  onSelectPod: (pod: ipc.PodSummary, previous?: boolean) => void;
  loading?: boolean;
  loadFailed?: boolean;
  onRefresh: () => void;
  activeNamespace: string;
  isPodPinned?: (pod: ipc.PodSummary) => boolean;
  onTogglePin?: (pod: ipc.PodSummary) => void;
  searchTerm: string;
  onSearchTermChange: (term: string) => void;
  statusFilter: PodStatusFilter;
  onStatusFilterChange: (filter: PodStatusFilter) => void;
  enabledTools?: QuickToolItem[];
  onExecuteTool?: (toolId: QuickToolId, pod: ipc.PodSummary) => void;
  mutationsDisabled?: boolean;
  onInspectPod?: (pod: ipc.PodSummary, tab?: "containers" | "metadata" | "resources" | "events" | "yaml") => void;
  onToast?: (message: string) => void;
  onViewCombinedLogs?: (pods: ipc.PodSummary[]) => void;
  onCopyFiles?: (pod: ipc.PodSummary) => void;
}

/** Stands in for the rows outside the visible part of the list */
const SpacerRow = ({ height }: { height: number }) => (
  <tr aria-hidden="true">
    <td style={{ height, padding: 0 }} />
  </tr>
);

export const PodTable: React.FC<PodTableProps> = ({
  pods,
  selectedPod,
  onSelectPod,
  loading = false,
  loadFailed = false,
  onRefresh,
  activeNamespace,
  isPodPinned,
  onTogglePin,
  searchTerm,
  onSearchTermChange,
  statusFilter,
  onStatusFilterChange,
  enabledTools = ALL_QUICK_TOOLS,
  onExecuteTool,
  mutationsDisabled = false,
  onInspectPod,
  onToast,
  onViewCombinedLogs,
  onCopyFiles,
}) => {
  const [showCompleted, setShowCompleted] = useState<boolean>(() => {
    try {
      return localStorage.getItem(STORAGE_KEY_SHOW_COMPLETED) === "true";
    } catch {
      return false;
    }
  });
  const { copy } = useCopy(onToast);

  const changeShowCompleted = (next: boolean) => {
    setShowCompleted(next);
    try {
      localStorage.setItem(STORAGE_KEY_SHOW_COMPLETED, String(next));
    } catch {}
  };

  // Multi-pod selection state
  const [selectedPodKeys, setSelectedPodKeys] = useState<string[]>([]);
  const [lastClickedIndex, setLastClickedIndex] = useState<number | null>(null);

  // Keep selectedPodKeys in sync if single selectedPod prop is passed externally
  useEffect(() => {
    if (selectedPod) {
      setSelectedPodKeys((prev) => {
        const key = podKey(selectedPod);
        return prev.includes(key) ? prev : [key];
      });
    }
  }, [selectedPod]);

  const [rowMenu, setRowMenu] = useState<{
    position: { x: number; y: number };
    pod: ipc.PodSummary;
    selectedPods: ipc.PodSummary[];
  } | null>(null);

  const table = useTableColumns<ColumnKey>({ resourceKey: "pods", columns: COLUMNS });
  const { visibleColumns, sortConfig } = table;

  // Before the status filter, whose buttons show how many there are of each
  const found = useMemo(() => {
    const term = searchTerm.toLowerCase().trim().replace(/\*+$/, "");
    return pods.filter((pod) =>
      [pod.name, pod.namespace, pod.ip, pod.nodeName].some((value) => value?.toLowerCase().includes(term))
    );
  }, [pods, searchTerm]);

  const completedCount = useMemo(() => found.filter(isCompletedPod).length, [found]);

  const shownPods = useMemo(
    () =>
      sortRows(
        found.filter(
          (pod) => MATCHES[statusFilter](pod) && (statusFilter !== "ALL" || showCompleted || !isCompletedPod(pod))
        ),
        sortConfig,
        comparePods
      ),
    [found, statusFilter, showCompleted, sortConfig]
  );

  const { density, densityClasses } = useTableDensity();
  const searchInputRef = useRef<HTMLInputElement>(null);
  const tableContainerRef = useRef<HTMLDivElement>(null);

  const rowKeys = useMemo(() => shownPods.map(podKey), [shownPods]);
  const rows = useVirtualRows({
    containerRef: tableContainerRef,
    keys: rowKeys,
    estimate: density === "compact" ? 29 : 41,
  });

  const openLogs = (pod: ipc.PodSummary) => {
    setSelectedPodKeys([podKey(pod)]);
    onSelectPod(pod);
  };

  const { focusedIndex, setFocusedIndex } = useKeyboardNav<ipc.PodSummary>({
    items: shownPods,
    onEnter: openLogs,
    onInspect: (pod) => onInspectPod?.(pod),
    searchInputRef,
    containerRef: tableContainerRef,
    scrollToIndex: rows.scrollToIndex,
  });

  // One row at a time is a Tab stop. Rows outside the visible part are not in the document.
  const tabStop = focusedIndex >= rows.start && focusedIndex < rows.end ? focusedIndex : rows.start;

  const toggleSelected = (key: string, index: number) => {
    setSelectedPodKeys((prev) => (prev.includes(key) ? prev.filter((k) => k !== key) : [...prev, key]));
    setLastClickedIndex(index);
  };

  const handleRowClick = (e: React.MouseEvent, pod: ipc.PodSummary, index: number) => {
    if (e.metaKey || e.ctrlKey) {
      toggleSelected(podKey(pod), index);
    } else if (e.shiftKey && lastClickedIndex !== null) {
      setSelectedPodKeys(rowKeys.slice(Math.min(lastClickedIndex, index), Math.max(lastClickedIndex, index) + 1));
    } else {
      setLastClickedIndex(index);
      openLogs(pod);
    }
  };

  const selectedPods = shownPods.filter((pod) => selectedPodKeys.includes(podKey(pod)));

  const openMenu = (pod: ipc.PodSummary, index: number, position: { x: number; y: number }) => {
    const key = podKey(pod);
    // A menu on one of several selected pods is for all of them
    const isForAll = selectedPods.length > 1 && selectedPodKeys.includes(key);
    if (!isForAll) {
      setSelectedPodKeys([key]);
      setLastClickedIndex(index);
    }
    setRowMenu({ position, pod, selectedPods: isForAll ? selectedPods : [pod] });
  };

  const renderCell = (key: ColumnKey, pod: ipc.PodSummary, isTabStop: boolean) => {
    switch (key) {
      case "status":
        return (
          <StatusBadge tone={statusTone(pod)} title={pod.status}>
            {pod.status}
          </StatusBadge>
        );
      case "name":
        return <NameCell name={pod.name} onToast={onToast} />;
      case "ready":
        return (
          <span
            className={
              pod.readyContainers === pod.totalContainers || isCompletedPod(pod) ? "" : "text-amber-400 font-medium"
            }
          >
            {cellText(pod, "ready")}
          </span>
        );
      case "restarts":
        return <span className={pod.restartCount > 0 ? "text-amber-400 font-medium" : ""}>{pod.restartCount}</span>;
      case "cpu":
        return <Usage usage={pod.cpuUsage} request={pod.cpuRequest} limit={pod.cpuLimit} />;
      case "memory":
        return <Usage usage={pod.memoryUsage} request={pod.memoryRequest} limit={pod.memoryLimit} />;
      case "ip":
        return <span className="font-mono">{pod.ip || "–"}</span>;
      case "logs":
        return (
          <div className="flex gap-0.5 -ml-1.5">
            {enabledTools.map(({ id, label, icon: Icon, isDestructive }) => (
              <button
                key={id}
                type="button"
                onClick={(e) => {
                  e.stopPropagation();
                  onExecuteTool?.(id, pod);
                }}
                disabled={isDestructive && mutationsDisabled}
                tabIndex={isTabStop ? 0 : -1}
                aria-label={`${label}: ${pod.name}`}
                title={label}
                className={`icon-btn icon-btn-sm ${id === "kill" ? "hover:!text-rose-400" : ""}`}
              >
                <Icon />
              </button>
            ))}
          </div>
        );
      default:
        return <span title={cellText(pod, key)}>{cellText(pod, key) || "–"}</span>;
    }
  };

  const renderEmpty = () => {
    if (found.length === 0) {
      return (
        <EmptyList
          what="pods"
          failed={loadFailed && pods.length === 0}
          search={searchTerm}
          onClearSearch={() => onSearchTermChange("")}
          onRetry={onRefresh}
          namespace={activeNamespace}
        />
      );
    }
    // Something was found, so what is left are completed pods that All leaves out, or another status
    return statusFilter === "ALL" ? (
      <TableMessage title="Every pod here has completed">
        <button type="button" onClick={() => changeShowCompleted(true)} className="btn">
          Show completed pods
        </button>
      </TableMessage>
    ) : (
      <TableMessage title={statusFilter === "ISSUES" ? "No pod has issues" : `No pod is ${statusFilter.toLowerCase()}`}>
        <button type="button" onClick={() => onStatusFilterChange("ALL")} className="btn">
          Show all
        </button>
      </TableMessage>
    );
  };

  const isInitialLoad = loading && pods.length === 0;

  return (
    <div className="relative flex flex-col h-full overflow-hidden">
      <ViewToolbar
        title="Pods"
        shown={shownPods.length}
        total={pods.length}
        search={searchTerm}
        onSearch={onSearchTermChange}
        searchLabel="Search pods"
        searchRef={searchInputRef}
        historyKey="pods-search"
        onRefresh={onRefresh}
        refreshing={loading}
        table={table}
      >
        <SegmentedFilter
          label="Status"
          options={(Object.keys(FILTER_LABELS) as PodStatusFilter[]).map((value) => ({
            value,
            label: FILTER_LABELS[value],
            count: value === "ALL" ? undefined : found.filter(MATCHES[value]).length,
            alert: value === "ISSUES",
          }))}
          value={statusFilter}
          onChange={onStatusFilterChange}
        />
        {statusFilter === "ALL" && completedCount > 0 && (
          <label className="flex items-center gap-2 text-xs text-slate-300 whitespace-nowrap cursor-pointer">
            <input
              type="checkbox"
              checked={showCompleted}
              onChange={(e) => changeShowCompleted(e.target.checked)}
              className="w-4 h-4"
            />
            Include completed
          </label>
        )}
      </ViewToolbar>

      <div ref={tableContainerRef} className="flex-1 overflow-auto">
        <table aria-label="Pods" aria-busy={loading} className="w-full text-left border-collapse table-fixed">
          <ResizableTableHead table={table} onAutoFit={(key) => table.handleAutoFitColumn(key, pods, cellText)} />
          <tbody className="divide-y divide-slate-800">
            {isInitialLoad || shownPods.length === 0 ? (
              <tr>
                <td colSpan={visibleColumns.length + 1} className="py-16 text-center">
                  {isInitialLoad ? (
                    <TableMessage icon={<Loader2 className="w-6 h-6 text-cyan-400 animate-spin" />} title="Loading pods…" />
                  ) : (
                    renderEmpty()
                  )}
                </td>
              </tr>
            ) : (
              <>
                {rows.padTop > 0 && <SpacerRow height={rows.padTop} />}
                {shownPods.slice(rows.start, rows.end).map((pod, i) => {
                  const index = rows.start + i;
                  const key = podKey(pod);
                  const isSelected =
                    selectedPodKeys.includes(key) || (selectedPod !== null && podKey(selectedPod) === key);
                  return (
                    <tr
                      key={key}
                      data-row-index={index}
                      aria-selected={isSelected}
                      tabIndex={index === tabStop ? 0 : -1}
                      onFocus={() => setFocusedIndex(index)}
                      onClick={(e) => handleRowClick(e, pod, index)}
                      onKeyDown={(e) => {
                        // The keyboard's Cmd+click
                        if (e.key !== " " || e.target !== e.currentTarget) return;
                        e.preventDefault();
                        toggleSelected(key, index);
                      }}
                      onContextMenu={(e) => {
                        e.preventDefault();
                        openMenu(pod, index, menuPointOf(e));
                      }}
                      className={`group select-none cursor-pointer ${densityClasses.rowHeight} ${
                        isSelected ? "bg-cyan-950" : "hover:bg-slate-900 focus:bg-slate-900"
                      }`}
                    >
                      {visibleColumns.map((col) => (
                        <td
                          key={col.key}
                          className={`${densityClasses.cellPadding} ${densityClasses.textSize} truncate tabular-nums text-slate-400 ${
                            col.align === "right" ? "text-right" : ""
                          }`}
                        >
                          {renderCell(col.key, pod, index === tabStop)}
                        </td>
                      ))}
                      <RowMenuCell
                        name={pod.name}
                        tabStop={index === tabStop}
                        selected={isSelected}
                        onOpen={(position) => openMenu(pod, index, position)}
                      />
                    </tr>
                  );
                })}
                {rows.padBottom > 0 && <SpacerRow height={rows.padBottom} />}
              </>
            )}
          </tbody>
        </table>
      </div>

      {/* Over the table, so that selecting does not move the rows */}
      {selectedPods.length > 1 && onViewCombinedLogs && (
        <div className="absolute bottom-4 left-1/2 -translate-x-1/2 z-20 p-1.5 flex gap-1 bg-slate-900 border border-slate-600 rounded-lg shadow-2xl">
          <button type="button" onClick={() => onViewCombinedLogs(selectedPods)} className="btn btn-primary">
            View combined logs ({selectedPods.length})
          </button>
          <button type="button" onClick={() => setSelectedPodKeys([])} className="btn btn-quiet">
            Clear selection
          </button>
        </div>
      )}

      {rowMenu && (
        <PodContextMenu
          {...rowMenu}
          onClose={() => setRowMenu(null)}
          isPinned={isPodPinned?.(rowMenu.pod) ?? false}
          onTogglePin={(pod) => onTogglePin?.(pod)}
          onViewLogs={onSelectPod}
          onOpenExec={(pod) => onExecuteTool?.("exec", pod)}
          onCopyFiles={onCopyFiles}
          onInspectDetails={(pod, tab) => onInspectPod?.(pod, tab)}
          onCopyName={(pod) => copy(pod.name, `Copied "${pod.name}"`)}
          onCopyIP={(pod) => (pod.ip ? copy(pod.ip, `Copied "${pod.ip}"`) : onToast?.(`Pod "${pod.name}" has no IP yet`))}
          onCopyImage={async (pod) => {
            try {
              const details = await kubeApi.getContainerDetails(pod.namespace, pod.name);
              const img = details[0]?.image;
              if (!img) throw new Error("no container image found");
              copy(img, `Copied "${img}"`);
            } catch (err: any) {
              onToast?.(`Could not copy the image of pod "${pod.name}": ${err?.message || err}`);
            }
          }}
          onRestartPod={(pod) => onExecuteTool?.("restart", pod)}
          onKillPod={(pod) => onExecuteTool?.("kill", pod)}
          mutationsDisabled={mutationsDisabled}
          onViewCombinedLogs={onViewCombinedLogs}
        />
      )}
    </div>
  );
};
