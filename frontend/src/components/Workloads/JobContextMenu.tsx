import React from "react";
import { Activity, Box, Clock, Copy, FileText, History, Pause, Play, RotateCw, ScanSearch, Trash2 } from "lucide-react";
import { ContextMenu, MenuItem, MenuSeparator } from "../Common/ContextMenu";
import { JobItem, CronJobItem } from "./JobsView";

export interface JobContextMenuProps {
  job: JobItem | null;
  position: { x: number; y: number } | null;
  onClose: () => void;
  onViewLogs: (job: JobItem, previous?: boolean) => void;
  onInspectDetails: (job: JobItem, tab?: "yaml" | "events") => void;
  onCopyName: (job: JobItem) => void;
  onCopyImage: (job: JobItem) => void;
  onRerunJob: (job: JobItem) => void;
  onDeleteJob: (job: JobItem) => void;
  mutationsDisabled?: boolean;
}

export const JobContextMenu: React.FC<JobContextMenuProps> = ({
  job,
  position,
  onClose,
  onViewLogs,
  onInspectDetails,
  onCopyName,
  onCopyImage,
  onRerunJob,
  onDeleteJob,
  mutationsDisabled = false,
}) => {
  if (!position || !job) return null;

  return (
    <ContextMenu position={position} label={job.name} onClose={onClose}>
      <MenuItem icon={FileText} onSelect={() => onViewLogs(job, false)}>
        View logs
      </MenuItem>
      <MenuItem icon={History} onSelect={() => onViewLogs(job, true)}>
        View previous logs
      </MenuItem>
      <MenuItem icon={ScanSearch} onSelect={() => onInspectDetails(job, "yaml")}>
        View details
      </MenuItem>
      <MenuItem icon={Activity} onSelect={() => onInspectDetails(job, "events")}>
        View events
      </MenuItem>
      <MenuSeparator />
      <MenuItem icon={Copy} onSelect={() => onCopyName(job)}>
        Copy name
      </MenuItem>
      <MenuItem icon={Box} onSelect={() => onCopyImage(job)}>
        Copy container image
      </MenuItem>
      <MenuSeparator />
      <MenuItem icon={RotateCw} disabled={mutationsDisabled} onSelect={() => onRerunJob(job)}>
        Rerun job
      </MenuItem>
      <MenuItem icon={Trash2} danger disabled={mutationsDisabled} onSelect={() => onDeleteJob(job)}>
        Delete job
      </MenuItem>
    </ContextMenu>
  );
};

export interface CronJobContextMenuProps {
  cronJob: CronJobItem | null;
  position: { x: number; y: number } | null;
  onClose: () => void;
  onTriggerRun: (cronJob: CronJobItem) => void;
  onToggleSuspend: (cronJob: CronJobItem) => void;
  onViewLogs: (cronJob: CronJobItem) => void;
  onInspectDetails: (cronJob: CronJobItem, tab?: "yaml" | "events") => void;
  onCopyName: (cronJob: CronJobItem) => void;
  onCopySchedule: (cronJob: CronJobItem) => void;
  onDeleteCronJob: (cronJob: CronJobItem) => void;
  mutationsDisabled?: boolean;
}

export const CronJobContextMenu: React.FC<CronJobContextMenuProps> = ({
  cronJob,
  position,
  onClose,
  onTriggerRun,
  onToggleSuspend,
  onViewLogs,
  onInspectDetails,
  onCopyName,
  onCopySchedule,
  onDeleteCronJob,
  mutationsDisabled = false,
}) => {
  if (!position || !cronJob) return null;

  return (
    <ContextMenu position={position} label={cronJob.name} onClose={onClose}>
      <MenuItem icon={FileText} onSelect={() => onViewLogs(cronJob)}>
        View latest run's logs
      </MenuItem>
      <MenuItem icon={ScanSearch} onSelect={() => onInspectDetails(cronJob, "yaml")}>
        View details
      </MenuItem>
      <MenuItem icon={Activity} onSelect={() => onInspectDetails(cronJob, "events")}>
        View events
      </MenuItem>
      <MenuSeparator />
      <MenuItem icon={Copy} onSelect={() => onCopyName(cronJob)}>
        Copy name
      </MenuItem>
      <MenuItem icon={Clock} onSelect={() => onCopySchedule(cronJob)}>
        Copy schedule
      </MenuItem>
      <MenuSeparator />
      <MenuItem icon={Play} disabled={mutationsDisabled} onSelect={() => onTriggerRun(cronJob)}>
        Run now
      </MenuItem>
      <MenuItem icon={cronJob.suspend ? Play : Pause} disabled={mutationsDisabled} onSelect={() => onToggleSuspend(cronJob)}>
        {cronJob.suspend ? "Resume schedule" : "Suspend schedule"}
      </MenuItem>
      <MenuItem icon={Trash2} danger disabled={mutationsDisabled} onSelect={() => onDeleteCronJob(cronJob)}>
        Delete CronJob
      </MenuItem>
    </ContextMenu>
  );
};
