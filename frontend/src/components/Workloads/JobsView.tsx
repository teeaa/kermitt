import React, { useState, useEffect, useMemo, useCallback, useRef } from "react";
import { JobContextMenu, CronJobContextMenu } from "./JobContextMenu";
import { JobDetailsModal } from "./JobDetailsModal";
import { ConfirmDialog } from "../Common/ConfirmDialog";
import { useTableColumns, ColumnDefinition, parseAgeToSeconds, sortRows } from "../../hooks/useTableColumns";
import { kubeApi } from "../../services/kubeApi";
import { clearApiError, reportApiError } from "../../hooks/useNotificationStore";
import { useWorkloadRefresh } from "../../hooks/useWorkloadRefresh";
import { useCopy } from "../../hooks/useCopy";
import { EmptyList, NameCell, ResourceTable, TableMessage } from "../Common/ResourceTable";
import { StatusBadge, StatusTone } from "../Common/StatusBadge";
import { SegmentedFilter, ViewToolbar } from "../Common/ViewToolbar";

export interface JobItem {
  name: string;
  namespace: string;
  status: "Completed" | "Running" | "Failed";
  completions: string;
  duration: string;
  age: string;
  image: string;
}

export interface CronJobItem {
  name: string;
  namespace: string;
  schedule: string;
  scheduleDescription: string;
  suspend: boolean;
  activeJobs: number;
  lastSchedule: string;
  age: string;
}

export type JobColumnKey =
  | "status"
  | "name"
  | "namespace"
  | "completions"
  | "duration"
  | "age"
  | "image";

export const JOB_COLUMNS: ColumnDefinition<JobColumnKey>[] = [
  {
    key: "status",
    label: "Status",
    defaultWidth: 130,
    minWidth: 95,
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
    key: "namespace",
    label: "Namespace",
    defaultWidth: 140,
    minWidth: 100,
    align: "left",
    resizable: true,
    sortable: true,
  },
  {
    key: "completions",
    label: "Completions",
    defaultWidth: 120,
    minWidth: 90,
    align: "center",
    resizable: true,
    sortable: true,
  },
  {
    key: "duration",
    label: "Duration",
    defaultWidth: 110,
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
  {
    key: "image",
    label: "Image",
    defaultWidth: 240,
    minWidth: 120,
    align: "left",
    resizable: true,
    sortable: true,
  },
];

export type CronJobColumnKey =
  | "name"
  | "namespace"
  | "schedule"
  | "suspend"
  | "active"
  | "lastSchedule"
  | "age";

export const CRONJOB_COLUMNS: ColumnDefinition<CronJobColumnKey>[] = [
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
    defaultWidth: 140,
    minWidth: 100,
    align: "left",
    resizable: true,
    sortable: true,
  },
  {
    key: "schedule",
    label: "Schedule",
    defaultWidth: 280,
    minWidth: 140,
    align: "left",
    resizable: true,
    sortable: true,
  },
  {
    key: "suspend",
    label: "Status",
    defaultWidth: 120,
    minWidth: 95,
    align: "left",
    resizable: true,
    sortable: true,
  },
  {
    key: "active",
    label: "Running",
    defaultWidth: 90,
    minWidth: 70,
    align: "center",
    resizable: true,
    sortable: true,
  },
  {
    key: "lastSchedule",
    label: "Last run",
    defaultWidth: 130,
    minWidth: 90,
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

const JOB_TONES: Record<JobItem["status"], StatusTone> = { Completed: "ok", Running: "busy", Failed: "bad" };

// Text of the cells that show something else than the field with the column's name
const cronJobCellText = (cron: CronJobItem, key: CronJobColumnKey) => {
  if (key === "schedule") return `${cron.schedule} ${cron.scheduleDescription}`;
  if (key === "suspend") return cron.suspend ? "Suspended" : "Active";
  if (key === "active") return String(cron.activeJobs);
  return cron[key];
};

interface JobsViewProps {
  resourceType: "jobs" | "cronjobs";
  activeNamespace: string;
  activeContext?: string;
  onToast: (msg: string) => void;
  mutationsDisabled?: boolean;
  onViewJobLogs: (kind: "Job" | "CronJob", name: string, namespace: string, previous?: boolean) => void;
}

/** Jobs or CronJobs. Give it `resourceType` as its key too, so that a filter for one is not kept for the other. */
export const JobsView: React.FC<JobsViewProps> = ({
  resourceType,
  activeNamespace,
  activeContext = "",
  onToast,
  mutationsDisabled = false,
  onViewJobLogs,
}) => {
  const [searchTerm, setSearchTerm] = useState("");
  const searchRef = useRef<HTMLInputElement>(null);
  const [statusFilter, setStatusFilter] = useState("ALL");
  const { copy } = useCopy(onToast);

  const [jobsList, setJobsList] = useState<JobItem[]>([]);
  const [cronJobsList, setCronJobsList] = useState<CronJobItem[]>([]);
  const [loading, setLoading] = useState(false);
  const [loadFailed, setLoadFailed] = useState(false);

  const fetchWorkloads = useCallback(async () => {
    setLoading(true);
    try {
      if (resourceType === "jobs") {
        const data = await kubeApi.getJobs(activeNamespace);
        setJobsList(
          (data || []).map((j) => ({
            ...j,
            status: (j.status as "Completed" | "Running" | "Failed") || "Running",
          }))
        );
      } else {
        const data = await kubeApi.getCronJobs(activeNamespace);
        setCronJobsList(data || []);
      }
      setLoadFailed(false);
      clearApiError(`load ${resourceType}`);
    } catch (err) {
      console.error("[JOBS/CRONJOBS] Failed to fetch data:", err);
      if (resourceType === "jobs") {
        setJobsList([]);
      } else {
        setCronJobsList([]);
      }
      setLoadFailed(true);
      reportApiError(err, `load ${resourceType}`, activeNamespace);
    } finally {
      setLoading(false);
    }
  }, [resourceType, activeNamespace]);

  const activeNamespaceRef = useRef(activeNamespace);
  activeNamespaceRef.current = activeNamespace;

  // Background refresh: keeps the last known rows if a list fails or the namespace changed meanwhile
  const refreshWorkloads = useCallback(async () => {
    const [jobsResult, cronResult] = await Promise.allSettled([
      kubeApi.getJobs(activeNamespace),
      kubeApi.getCronJobs(activeNamespace),
    ]);
    if (activeNamespaceRef.current !== activeNamespace) return;
    if (jobsResult.status === "fulfilled") {
      setJobsList(
        (jobsResult.value || []).map((j) => ({
          ...j,
          status: (j.status as "Completed" | "Running" | "Failed") || "Running",
        }))
      );
    }
    if (cronResult.status === "fulfilled") {
      setCronJobsList(cronResult.value || []);
    }
    if ((resourceType === "jobs" ? jobsResult : cronResult).status === "fulfilled") {
      setLoadFailed(false);
      clearApiError(`load ${resourceType}`);
    }
  }, [resourceType, activeNamespace]);

  useWorkloadRefresh(refreshWorkloads);

  useEffect(() => {
    fetchWorkloads();
  }, [fetchWorkloads]);

  type Position = { x: number; y: number };
  const [jobMenu, setJobMenu] = useState<{ position: Position; job: JobItem } | null>(null);
  const [cronJobMenu, setCronJobMenu] = useState<{ position: Position; cronJob: CronJobItem } | null>(null);
  const [details, setDetails] = useState<{
    item: JobItem | CronJobItem;
    kind: "Job" | "CronJob";
    tab?: "yaml" | "events";
  } | null>(null);
  const [confirmDialog, setConfirmDialog] = useState<{
    title: string;
    danger?: boolean;
    item: JobItem | CronJobItem;
    description: string;
    /** Does the work and returns what to tell the user */
    run: () => Promise<string>;
  } | null>(null);
  const [isConfirmSubmitting, setIsConfirmSubmitting] = useState(false);
  const [confirmError, setConfirmError] = useState<string | null>(null);

  const closeConfirmDialog = () => {
    setConfirmDialog(null);
    setConfirmError(null);
  };

  const handleConfirmAction = async () => {
    if (!confirmDialog) return;
    setIsConfirmSubmitting(true);
    setConfirmError(null);
    try {
      onToast(await confirmDialog.run());
      closeConfirmDialog();
      await refreshWorkloads();
    } catch (err: any) {
      console.error("[JOBS] Confirmation action failed:", err);
      setConfirmError(err?.message || String(err));
    } finally {
      setIsConfirmSubmitting(false);
    }
  };

  const isJobs = resourceType === "jobs";
  const what = isJobs ? "jobs" : "CronJobs";

  const jobsCols = useTableColumns<JobColumnKey>({ resourceKey: "jobs", columns: JOB_COLUMNS });
  const cronJobsCols = useTableColumns<CronJobColumnKey>({ resourceKey: "cronjobs", columns: CRONJOB_COLUMNS });

  // Before the status filter, whose buttons show how many there are of each
  const foundJobs = useMemo(() => {
    const q = searchTerm.toLowerCase().trim();
    return jobsList.filter(
      (job) =>
        (activeNamespace === "all" || job.namespace === activeNamespace) &&
        [job.name, job.namespace].some((value) => value.toLowerCase().includes(q))
    );
  }, [jobsList, activeNamespace, searchTerm]);

  const jobs = useMemo(
    () =>
      sortRows(
        foundJobs.filter((job) => statusFilter === "ALL" || job.status === statusFilter),
        jobsCols.sortConfig,
        (column, a, b) =>
          column === "duration" ? parseAgeToSeconds(a.duration) - parseAgeToSeconds(b.duration) : undefined
      ),
    [foundJobs, statusFilter, jobsCols.sortConfig]
  );

  const foundCronJobs = useMemo(() => {
    const q = searchTerm.toLowerCase().trim();
    return cronJobsList.filter(
      (cron) =>
        (activeNamespace === "all" || cron.namespace === activeNamespace) &&
        [cron.name, cron.namespace, cron.schedule].some((value) => value.toLowerCase().includes(q))
    );
  }, [cronJobsList, activeNamespace, searchTerm]);

  const cronJobs = useMemo(
    () =>
      sortRows(
        foundCronJobs.filter((cron) => statusFilter === "ALL" || cron.suspend === (statusFilter === "Suspended")),
        cronJobsCols.sortConfig,
        (column, a, b) => {
          if (column === "active") return a.activeJobs - b.activeJobs;
          if (column === "suspend") return Number(a.suspend) - Number(b.suspend);
          if (column === "lastSchedule") return parseAgeToSeconds(a.lastSchedule) - parseAgeToSeconds(b.lastSchedule);
          return undefined;
        }
      ),
    [foundCronJobs, statusFilter, cronJobsCols.sortConfig]
  );

  const renderJobCell = (key: JobColumnKey, job: JobItem) => {
    switch (key) {
      case "status":
        return <StatusBadge tone={JOB_TONES[job.status] ?? "bad"}>{job.status}</StatusBadge>;
      case "name":
        return <NameCell name={job.name} onOpen={() => setDetails({ item: job, kind: "Job" })} onToast={onToast} />;
      case "image":
        return (
          <span className="font-mono" title={job.image}>
            {job.image}
          </span>
        );
      default:
        return <span title={job[key]}>{job[key]}</span>;
    }
  };

  const renderCronJobCell = (key: CronJobColumnKey, cron: CronJobItem) => {
    switch (key) {
      case "name":
        return <NameCell name={cron.name} onOpen={() => setDetails({ item: cron, kind: "CronJob" })} onToast={onToast} />;
      case "schedule":
        return (
          <span title={cronJobCellText(cron, "schedule")}>
            <span className="font-mono text-slate-100 mr-3">{cron.schedule}</span>
            {cron.scheduleDescription}
          </span>
        );
      case "suspend":
        return <StatusBadge tone={cron.suspend ? "idle" : "ok"}>{cronJobCellText(cron, "suspend")}</StatusBadge>;
      default:
        return cronJobCellText(cron, key);
    }
  };

  const toolbar = {
    title: isJobs ? "Jobs" : "CronJobs",
    search: searchTerm,
    onSearch: setSearchTerm,
    searchLabel: `Search ${what}`,
    searchRef,
    historyKey: `${resourceType}-search`,
    onRefresh: fetchWorkloads,
    refreshing: loading,
  };
  const shared = {
    label: toolbar.title,
    getKey: (item: JobItem | CronJobItem) => `${item.namespace}/${item.name}`,
    getName: (item: JobItem | CronJobItem) => item.name,
    searchRef,
    empty:
      (isJobs ? foundJobs : foundCronJobs).length > 0 ? (
        <TableMessage title={`No ${isJobs ? "job" : "CronJob"} is ${statusFilter.toLowerCase()}`}>
          <button type="button" onClick={() => setStatusFilter("ALL")} className="btn">
            Show all
          </button>
        </TableMessage>
      ) : (
        <EmptyList
          what={what}
          failed={loadFailed}
          search={searchTerm}
          onClearSearch={() => setSearchTerm("")}
          onRetry={fetchWorkloads}
          namespace={activeNamespace}
        />
      ),
  };

  return (
    <div className="flex flex-col h-full overflow-hidden">
      {isJobs ? (
        <>
          <ViewToolbar {...toolbar} shown={jobs.length} total={jobsList.length} table={jobsCols}>
            <SegmentedFilter
              label="Status"
              options={[
                { value: "ALL", label: "All" },
                ...["Completed", "Running", "Failed"].map((status) => ({
                  value: status,
                  label: status,
                  count: foundJobs.filter((job) => job.status === status).length,
                  alert: status === "Failed",
                })),
              ]}
              value={statusFilter}
              onChange={setStatusFilter}
            />
          </ViewToolbar>
          <ResourceTable
            {...shared}
            table={jobsCols}
            items={jobs}
            loading={loading && jobsList.length === 0}
            renderCell={renderJobCell}
            onOpen={(item) => setDetails({ item, kind: "Job" })}
            onMenu={(job, position) => setJobMenu({ job, position })}
          />
        </>
      ) : (
        <>
          <ViewToolbar {...toolbar} shown={cronJobs.length} total={cronJobsList.length} table={cronJobsCols}>
            <SegmentedFilter
              label="Status"
              options={[
                { value: "ALL", label: "All" },
                { value: "Active", label: "Active", count: foundCronJobs.filter((cron) => !cron.suspend).length },
                { value: "Suspended", label: "Suspended", count: foundCronJobs.filter((cron) => cron.suspend).length },
              ]}
              value={statusFilter}
              onChange={setStatusFilter}
            />
          </ViewToolbar>
          <ResourceTable
            {...shared}
            table={cronJobsCols}
            items={cronJobs}
            cellText={cronJobCellText}
            loading={loading && cronJobsList.length === 0}
            renderCell={renderCronJobCell}
            onOpen={(item) => setDetails({ item, kind: "CronJob" })}
            onMenu={(cronJob, position) => setCronJobMenu({ cronJob, position })}
          />
        </>
      )}

      {jobMenu && (
        <JobContextMenu
          {...jobMenu}
          onClose={() => setJobMenu(null)}
          onViewLogs={(job, previous) => onViewJobLogs("Job", job.name, job.namespace, previous)}
          onInspectDetails={(item, tab) => setDetails({ item, kind: "Job", tab })}
          onCopyName={(job) => copy(job.name, `Copied "${job.name}"`)}
          onCopyImage={(job) => copy(job.image, `Copied "${job.image}"`)}
          onRerunJob={(job) =>
            setConfirmDialog({
              title: "Rerun job",
              item: job,
              description: "This starts a new job with the same settings. The old one stays.",
              run: async () => {
                const created = await kubeApi.rerunJob(activeContext, job.namespace, job.name);
                return `Job "${created?.name || `${job.name}-rerun`}" started`;
              },
            })
          }
          onDeleteJob={(job) =>
            setConfirmDialog({
              title: "Delete job",
              danger: true,
              item: job,
              description: "This cannot be undone. Its pods and their logs are deleted too.",
              run: async () => {
                await kubeApi.deleteWorkload(activeContext, job.namespace, "Job", job.name);
                return `Job "${job.name}" deleted`;
              },
            })
          }
          mutationsDisabled={mutationsDisabled}
        />
      )}

      {cronJobMenu && (
        <CronJobContextMenu
          {...cronJobMenu}
          onClose={() => setCronJobMenu(null)}
          onTriggerRun={(cron) =>
            setConfirmDialog({
              title: "Run now",
              item: cron,
              description: "This starts a job right away. The schedule stays the same.",
              run: async () => {
                const created = await kubeApi.triggerCronJob(activeContext, cron.namespace, cron.name);
                return `Job "${created?.name || `${cron.name}-manual`}" started`;
              },
            })
          }
          onToggleSuspend={(cron) => {
            const suspend = !cron.suspend;
            setConfirmDialog({
              title: suspend ? "Suspend schedule" : "Resume schedule",
              item: cron,
              description: suspend
                ? "No new jobs start until you resume the schedule. Jobs that are running continue."
                : "New jobs start again at the scheduled times.",
              run: async () => {
                await kubeApi.setCronJobSuspend(activeContext, cron.namespace, cron.name, suspend);
                return `Schedule of "${cron.name}" ${suspend ? "suspended" : "resumed"}`;
              },
            });
          }}
          onViewLogs={(cron) => onViewJobLogs("CronJob", cron.name, cron.namespace)}
          onInspectDetails={(item, tab) => setDetails({ item, kind: "CronJob", tab })}
          onCopyName={(cron) => copy(cron.name, `Copied "${cron.name}"`)}
          onCopySchedule={(cron) => copy(cron.schedule, `Copied "${cron.schedule}"`)}
          onDeleteCronJob={(cron) =>
            setConfirmDialog({
              title: "Delete CronJob",
              danger: true,
              item: cron,
              description: "This cannot be undone. The jobs it started are deleted too.",
              run: async () => {
                await kubeApi.deleteWorkload(activeContext, cron.namespace, "CronJob", cron.name);
                return `CronJob "${cron.name}" deleted`;
              },
            })
          }
          mutationsDisabled={mutationsDisabled}
        />
      )}

      {details && (
        <JobDetailsModal item={details.item} kind={details.kind} initialTab={details.tab} onClose={() => setDetails(null)} />
      )}

      {confirmDialog && (
        <ConfirmDialog
          isOpen
          onClose={closeConfirmDialog}
          onConfirm={handleConfirmAction}
          title={confirmDialog.title}
          danger={confirmDialog.danger}
          context={activeContext}
          namespace={confirmDialog.item.namespace}
          itemName={confirmDialog.item.name}
          description={confirmDialog.description}
          isSubmitting={isConfirmSubmitting}
          mutationsDisabled={mutationsDisabled}
          errorMessage={confirmError}
        />
      )}
    </div>
  );
};
