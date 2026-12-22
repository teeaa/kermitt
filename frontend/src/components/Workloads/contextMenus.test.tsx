import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { ipc } from "../../../wailsjs/go/models";
import { DeploymentContextMenu } from "./DeploymentContextMenu";
import { DeploymentItem } from "./DeploymentsView";
import { CronJobContextMenu, JobContextMenu } from "./JobContextMenu";
import { CronJobItem, JobItem } from "./JobsView";
import { PodContextMenu } from "./PodContextMenu";
import { StatefulSetContextMenu } from "./StatefulSetContextMenu";
import { StatefulSetItem } from "./StatefulSetsView";

const mutate = vi.fn();
const noop = () => {};
const target = { name: "api", namespace: "ns", status: "Ready" };
const shared = { position: { x: 0, y: 0 }, onClose: noop, onInspectDetails: noop, onViewLogs: noop };

const menus: [string, string[], (mutationsDisabled: boolean) => React.ReactElement][] = [
  [
    "deployment",
    ["Restart Rollout", "Scale Replicas...", "Delete Deployment"],
    (mutationsDisabled) => (
      <DeploymentContextMenu
        {...shared}
        deployment={target as DeploymentItem}
        onShowPods={noop}
        onShowEvents={noop}
        onCopyName={noop}
        onCopySelector={noop}
        onRestartRollout={mutate}
        onScaleReplicas={mutate}
        onDelete={mutate}
        mutationsDisabled={mutationsDisabled}
      />
    ),
  ],
  [
    "statefulset",
    ["Restart Rollout", "Scale Replicas...", "Delete StatefulSet"],
    (mutationsDisabled) => (
      <StatefulSetContextMenu
        {...shared}
        statefulSet={target as StatefulSetItem}
        onShowPods={noop}
        onShowEvents={noop}
        onCopyName={noop}
        onCopyServiceName={noop}
        onRestartRollout={mutate}
        onScaleReplicas={mutate}
        onDelete={mutate}
        mutationsDisabled={mutationsDisabled}
      />
    ),
  ],
  [
    "job",
    ["Rerun Job", "Delete Job"],
    (mutationsDisabled) => (
      <JobContextMenu
        {...shared}
        job={target as unknown as JobItem}
        onCopyName={noop}
        onCopyImage={noop}
        onRerunJob={mutate}
        onDeleteJob={mutate}
        mutationsDisabled={mutationsDisabled}
      />
    ),
  ],
  [
    "cronjob",
    ["Trigger Run Now", "Suspend Schedule", "Delete CronJob"],
    (mutationsDisabled) => (
      <CronJobContextMenu
        {...shared}
        cronJob={target as unknown as CronJobItem}
        onCopyName={noop}
        onCopySchedule={noop}
        onTriggerRun={mutate}
        onToggleSuspend={mutate}
        onDeleteCronJob={mutate}
        mutationsDisabled={mutationsDisabled}
      />
    ),
  ],
  [
    "pod",
    ["Restart Pod", "Delete / Kill Pod"],
    (mutationsDisabled) => (
      <PodContextMenu
        {...shared}
        pod={target as ipc.PodSummary}
        isPinned={false}
        onTogglePin={noop}
        onCopyName={noop}
        onCopyIP={noop}
        onCopyImage={noop}
        onRestartPod={mutate}
        onKillPod={mutate}
        mutationsDisabled={mutationsDisabled}
      />
    ),
  ],
];

describe.each(menus)("%s context menu", (_kind, actions, menu) => {
  it.each([
    [false, actions.length],
    [true, 0],
  ])("with mutationsDisabled=%s runs %i mutations", (mutationsDisabled, calls) => {
    mutate.mockReset();
    render(menu(mutationsDisabled));
    actions.forEach((label) => fireEvent.click(screen.getByText(label)));
    expect(mutate).toHaveBeenCalledTimes(calls);
  });
});
