import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { ipc } from "../../../wailsjs/go/models";
import { CronJobContextMenu, JobContextMenu } from "./JobContextMenu";
import { CronJobItem, JobItem } from "./JobsView";
import { PodContextMenu } from "./PodContextMenu";
import { WorkloadContextMenu, WorkloadItem } from "./WorkloadContextMenu";

const mutate = vi.fn();
const noop = () => {};
const target = { name: "api", namespace: "ns", status: "Ready" };
const shared = { position: { x: 0, y: 0 }, onClose: noop, onInspectDetails: noop, onViewLogs: noop };

const menus: [string, string[], (mutationsDisabled: boolean) => React.ReactElement][] = [
  ...(["Deployment", "StatefulSet"] as const).map((kind): (typeof menus)[number] => [
    kind,
    ["Restart rollout", "Scale…", `Delete ${kind === "Deployment" ? "deployment" : kind}`],
    (mutationsDisabled) => (
      <WorkloadContextMenu
        {...shared}
        kind={kind}
        item={target as WorkloadItem}
        onShowPods={noop}
        onCopyName={noop}
        copyDetailLabel="service name"
        onCopyDetail={noop}
        onRestartRollout={mutate}
        onScaleReplicas={mutate}
        onDelete={mutate}
        mutationsDisabled={mutationsDisabled}
      />
    ),
  ]),
  [
    "job",
    ["Rerun job", "Delete job"],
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
    ["Run now", "Suspend schedule", "Delete CronJob"],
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
    ["Restart pod", "Delete pod"],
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
