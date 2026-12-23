import React from "react";
import { FolderGit2 } from "lucide-react";
import { ColumnDefinition } from "../../hooks/useTableColumns";
import { kubeApi } from "../../services/kubeApi";
import { WorkloadItem } from "./WorkloadContextMenu";
import { WorkloadKindConfig, WorkloadsView, WorkloadsViewProps } from "./WorkloadsView";

export interface StatefulSetItem extends WorkloadItem {
  serviceName: string;
}

export type StatefulSetColumnKey =
  | "status"
  | "name"
  | "namespace"
  | "ready"
  | "serviceName"
  | "age";

export const STATEFULSET_COLUMNS: ColumnDefinition<StatefulSetColumnKey>[] = [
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
    label: "StatefulSet Name",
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
    key: "ready",
    label: "Ready",
    defaultWidth: 110,
    minWidth: 80,
    align: "center",
    resizable: true,
    sortable: true,
  },
  {
    key: "serviceName",
    label: "Service Name",
    defaultWidth: 220,
    minWidth: 140,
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

const CONFIG: WorkloadKindConfig<StatefulSetItem, StatefulSetColumnKey> = {
  kind: "StatefulSet",
  resourceKey: "statefulsets",
  icon: FolderGit2,
  columns: STATEFULSET_COLUMNS,
  searchKeys: ["name", "namespace", "serviceName"],
  list: (namespace) => kubeApi.getStatefulSets(namespace),
  copyDetailLabel: "Service Name",
  getCopyDetail: ({ serviceName }) => serviceName,
  restartNote: "Pods will be recreated sequentially in reverse order.",
  deleteNote: "Note that associated PersistentVolumeClaims will be preserved.",
};

export const StatefulSetsView: React.FC<WorkloadsViewProps<StatefulSetItem>> = (props) => (
  <WorkloadsView config={CONFIG} {...props} />
);
