import React from "react";
import { ColumnDefinition } from "../../hooks/useTableColumns";
import { kubeApi } from "../../services/kubeApi";
import { WorkloadItem } from "./WorkloadContextMenu";
import { WorkloadKindConfig, WorkloadsView, WorkloadsViewProps } from "./WorkloadsView";

export interface DeploymentItem extends WorkloadItem {
  upToDate: number;
  available: number;
  conditions: string;
}

export type DeploymentColumnKey =
  | "status"
  | "name"
  | "namespace"
  | "ready"
  | "upToDate"
  | "available"
  | "age"
  | "conditions";

export const DEPLOYMENT_COLUMNS: ColumnDefinition<DeploymentColumnKey>[] = [
  {
    key: "status",
    label: "Status",
    defaultWidth: 130,
    minWidth: 80,
    align: "left",
    resizable: true,
    sortable: true,
  },
  {
    key: "name",
    label: "Name",
    defaultWidth: 260,
    minWidth: 120,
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
    key: "ready",
    label: "Ready",
    defaultWidth: 110,
    minWidth: 80,
    align: "center",
    resizable: true,
    sortable: true,
  },
  {
    key: "upToDate",
    label: "Up to date",
    defaultWidth: 110,
    minWidth: 80,
    align: "center",
    resizable: true,
    sortable: true,
  },
  {
    key: "available",
    label: "Available",
    defaultWidth: 110,
    minWidth: 80,
    align: "center",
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
    key: "conditions",
    label: "Conditions",
    defaultWidth: 180,
    minWidth: 120,
    align: "left",
    resizable: true,
    sortable: true,
  },
];

const CONFIG: WorkloadKindConfig<DeploymentItem, DeploymentColumnKey> = {
  kind: "Deployment",
  resourceKey: "deployments",
  columns: DEPLOYMENT_COLUMNS,
  searchKeys: ["name", "namespace"],
  list: (namespace) => kubeApi.getDeployments(namespace),
  copyDetailLabel: "pod selector",
  getCopyDetail: async ({ namespace, name }) =>
    (await kubeApi.getResourceMetadata("Deployment", namespace, name)).selector,
  restartNote: "Its pods are replaced a few at a time.",
  deleteNote: "This cannot be undone. Its pods are deleted too.",
};

export const DeploymentsView: React.FC<WorkloadsViewProps<DeploymentItem>> = (props) => (
  <WorkloadsView config={CONFIG} {...props} />
);
