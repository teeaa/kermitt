import * as models from "../../bindings/github.com/teeaa/kermitt/pkg/ipc/models";

export namespace ipc {
    export type AppSettingsDTO = models.AppSettingsDTO;
    export type ClusterConfigCounts = models.ClusterConfigCounts;
    export type ClusterHealthInfoType = models.ClusterHealthInfo;
    export type ClusterOverviewType = models.ClusterOverview;
    export type ConfigData = models.ConfigData;
    export type ConfigMapSummary = models.ConfigMapSummary;
    export type ContainerDetail = models.ContainerDetail;
    export type ContainerState = models.ContainerState;
    export type ContainerStateRunning = models.ContainerStateRunning;
    export type ContainerStateTerminated = models.ContainerStateTerminated;
    export type ContainerStateWaiting = models.ContainerStateWaiting;
    export type CopyFileResult = models.CopyFileResult;
    export type CopyFromPodRequest = models.CopyFromPodRequest;
    export type CopyToPodRequest = models.CopyToPodRequest;
    export type CronJobSummary = models.CronJobSummary;
    export type DeploymentSummary = models.DeploymentSummary;
    export type ExecRequestType = models.ExecRequest;
    export type IngressSummary = models.IngressSummary;
    export type InitialBootstrapStateType = models.InitialBootstrapState;
    export type JobSummary = models.JobSummary;
    export type KubeContext = models.KubeContext;
    export type LogStreamRequestType = models.LogStreamRequest;
    export type NamespaceType = models.Namespace;
    export type NodeSummary = models.NodeSummary;
    export type PodFileEntry = models.PodFileEntry;
    export type PodSummary = models.PodSummary;
    export type ResourceEvent = models.ResourceEvent;
    export type ResourceMetadata = models.ResourceMetadata;
    export type SecretSummary = models.SecretSummary;
    export type ServiceSummary = models.ServiceSummary;
    export type StatefulSetSummary = models.StatefulSetSummary;

    // Helper classes for instantiation compatibility
    export class Namespace implements models.Namespace {
        name: string = "";
        status: any = "Active";
        age: string = "-";
        createdAt: any = "";
        constructor(source: any = {}) {
            Object.assign(this, source);
        }
    }

    export class LogStreamRequest implements models.LogStreamRequest {
        contextName: string = "";
        namespace: string = "";
        podName: string = "";
        containerName: string = "";
        tailLines?: number | null;
        follow: boolean = true;
        timestamps: boolean = true;
        sinceSeconds?: number | null;
        previous?: boolean;
        allLines?: boolean;
        constructor(source: any = {}) {
            Object.assign(this, source);
        }
    }

    export class InitialBootstrapState implements models.InitialBootstrapState {
        activeContext: string = "";
        activeNamespace: string = "";
        pods: models.PodSummary[] = [];
        constructor(source: any = {}) {
            Object.assign(this, source);
        }
    }

    export class ClusterOverview implements models.ClusterOverview {
        contextName: string = "";
        podCount: number = 0;
        runningPods: number = 0;
        pendingPods: number = 0;
        failedPods: number = 0;
        constructor(source: any = {}) {
            Object.assign(this, source);
        }
    }

    export class ClusterHealthInfo implements models.ClusterHealthInfo {
        endpoint: string = "";
        serverVersion: string = "";
        latencyMs: number = 0;
        authIdentity: string = "";
        status: string = "disconnected";
        error?: string;
        constructor(source: any = {}) {
            Object.assign(this, source);
        }
    }

    export class ExecRequest implements models.ExecRequest {
        contextName: string = "";
        namespace: string = "";
        podName: string = "";
        containerName?: string = "";
        command?: string = "";
        cols: number = 80;
        rows: number = 24;
        constructor(source: any = {}) {
            Object.assign(this, source);
        }
    }
}
