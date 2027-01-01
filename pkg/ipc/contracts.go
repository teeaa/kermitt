package ipc

import (
	"fmt"
	"strings"
	"time"

	"github.com/teeaa/kermitt/pkg/kube"
)

// ============================================================================
// Event Constants
// ============================================================================

const (
	// EventLogStreamData delivers new log lines, grouped over a short interval and possibly from several streams.
	// Payload: []LogPayload
	EventLogStreamData = "k8s:log:data"

	// EventLogStreamError is fired when a log stream encounters a non-recoverable error.
	// Payload: StreamErrorPayload
	EventLogStreamError = "k8s:log:error"

	// EventLogStreamEnd is fired when a log stream reaches EOF or is closed.
	// Payload: StreamEndPayload
	EventLogStreamEnd = "k8s:log:end"

	// EventLogStreamStatus is fired when a log stream is interrupted, and when it goes on.
	// Payload: StreamStatusPayload
	EventLogStreamStatus = "k8s:log:status"

	// EventPortForwardsChanged is fired when a port forward starts or ends.
	// Payload: PortForwardsChanged
	EventPortForwardsChanged = "k8s:port-forwards:changed"

	// EventContextChanged is fired when the active Kubernetes context is changed.
	// Payload: KubeContext
	EventContextChanged = "k8s:context:changed"

	// EventContextsReady is fired when all kubeconfig contexts have been loaded.
	// Payload: []KubeContext
	EventContextsReady = "k8s:contexts:ready"

	// EventNamespacesReady is fired when cluster namespaces have been loaded.
	// Payload: []string
	EventNamespacesReady = "k8s:namespaces:ready"

	// EventResourceChanged is fired when a Kubernetes resource is added, updated, or deleted via informers.
	// Payload: ResourceChangeEvent
	EventResourceChanged = "k8s:resource:changed"

	// EventClusterRefresh is a debounced signal fired when cluster state changes and views should refresh.
	// Payload: RefreshFromWatch when a watched resource changed, nil when everything may have changed
	// (e.g. after a context switch or login).
	EventClusterRefresh = "k8s:cluster:refresh"

	// EventNamespaceChanged is fired when the active namespace is switched in session memory.
	EventNamespaceChanged = "k8s:namespace:changed"

	// EventExecStdoutPrefix is the prefix for exec stdout data events: "k8s:exec:stdout:" + sessionID
	EventExecStdoutPrefix = "k8s:exec:stdout:"

	// EventExecExitPrefix is the prefix for exec exit events: "k8s:exec:exit:" + sessionID
	EventExecExitPrefix = "k8s:exec:exit:"
)

// RefreshFromWatch is the EventClusterRefresh payload sent for informer changes.
const RefreshFromWatch = "watch"

// ResourceChangeEvent tells that a pod or namespace changed. It is the type that the informers send, as
// events go to the interface as they are.
type ResourceChangeEvent = kube.ResourceChangeEvent

// ============================================================================
// Error Envelope & Types
// ============================================================================

// ErrorCode defines standardized machine-readable error codes across the IPC bridge.
type ErrorCode string

const (
	ErrCodeAuthFailed        ErrorCode = "AUTH_FAILED"
	ErrCodeForbidden         ErrorCode = "FORBIDDEN"
	ErrCodeContextNotFound   ErrorCode = "CONTEXT_NOT_FOUND"
	ErrCodeConnectionRefused ErrorCode = "CONNECTION_REFUSED"
	ErrCodeClusterTimeout    ErrorCode = "CLUSTER_TIMEOUT"
	ErrCodePodNotFound       ErrorCode = "POD_NOT_FOUND"
	ErrCodeInternalError     ErrorCode = "INTERNAL_ERROR"
	ErrCodeInvalidRequest    ErrorCode = "INVALID_REQUEST"
)

// AppError is what every error of the bridge is, so that the interface can tell failures apart by their code.
type AppError struct {
	Code      ErrorCode `json:"code"`
	Message   string    `json:"message"`
	Details   string    `json:"details,omitempty"`
	Retryable bool      `json:"retryable"`
	Timestamp time.Time `json:"timestamp"`
}

func (e *AppError) Error() string {
	if e.Details != "" {
		return fmt.Sprintf("[%s] %s: %s", e.Code, e.Message, e.Details)
	}
	return fmt.Sprintf("[%s] %s", e.Code, e.Message)
}

// NewAppError constructs a new standard AppError instance.
func NewAppError(code ErrorCode, message string, details string, retryable bool) *AppError {
	return &AppError{
		Code:      code,
		Message:   message,
		Details:   details,
		Retryable: retryable,
		Timestamp: time.Now().UTC(),
	}
}

// ============================================================================
// Kubernetes Data Transfer Objects (DTOs)
// ============================================================================

// KubeContext represents a parsed kubeconfig context entry.
type KubeContext struct {
	Name        string `json:"name"`
	ClusterName string `json:"clusterName"`
	UserName    string `json:"userName"`
	IsActive    bool   `json:"isActive"`
	Namespace   string `json:"namespace,omitempty"`
}

// InitialBootstrapState holds the minimal critical path data required to paint the UI immediately.
type InitialBootstrapState struct {
	ActiveContext   string       `json:"activeContext"`
	ActiveNamespace string       `json:"activeNamespace"`
	Pods            []PodSummary `json:"pods"`
	SearchedPaths   []string     `json:"searchedPaths,omitempty"` // where no context was found, if there is none at all
}

// NamespaceStatus represents the lifecycle phase of a Kubernetes namespace.
type NamespaceStatus string

const (
	NamespaceActive      NamespaceStatus = "Active"
	NamespaceTerminating NamespaceStatus = "Terminating"
	NamespaceUnknown     NamespaceStatus = "Unknown"
)

// Namespace represents a stripped, lightweight Kubernetes namespace DTO.
type Namespace struct {
	Name      string          `json:"name"`
	Status    NamespaceStatus `json:"status"`
	Age       string          `json:"age"`
	CreatedAt time.Time       `json:"createdAt"`
}

// PodPhase represents the high-level pod health classification.
type PodPhase string

const (
	PodPhaseRunning          PodPhase = "Running"
	PodPhasePending          PodPhase = "Pending"
	PodPhaseFailed           PodPhase = "Failed"
	PodPhaseSucceeded        PodPhase = "Succeeded"
	PodPhaseCrashLoopBackOff PodPhase = "CrashLoopBackOff"
	PodPhaseUnknown          PodPhase = "Unknown"
)

// Failing is whether a pod with this status has a problem. The status is whatever reason Kubernetes gives, so
// this lists those without one.
func (p PodPhase) Failing() bool {
	switch strings.TrimPrefix(string(p), "Init:") {
	case "Running", "Pending", "ContainerCreating", "PodInitializing", "Terminating", "Completed", "Succeeded":
		return false
	}
	return true
}

// PodSummary represents a flattened, performant DTO tailored for virtualized list views.
type PodSummary struct {
	Name            string    `json:"name"`
	Namespace       string    `json:"namespace"`
	Status          PodPhase  `json:"status"`
	TotalContainers int       `json:"totalContainers"`
	ReadyContainers int       `json:"readyContainers"`
	RestartCount    int32     `json:"restartCount"`
	Age             string    `json:"age"`
	CreatedAt       time.Time `json:"createdAt"`
	IP              string    `json:"ip"`
	NodeName        string    `json:"nodeName"`
	Containers      []string  `json:"containers"`
	InitContainers  []string  `json:"initContainers,omitempty"`
	ControllerUID   string    `json:"controllerUid,omitempty"` // empty if nothing would replace the pod

	// Resource metrics & requests/limits
	CPUUsage      string `json:"cpuUsage,omitempty"`
	CPULimit      string `json:"cpuLimit,omitempty"`
	CPURequest    string `json:"cpuRequest,omitempty"`
	MemoryUsage   string `json:"memoryUsage,omitempty"`
	MemoryLimit   string `json:"memoryLimit,omitempty"`
	MemoryRequest string `json:"memoryRequest,omitempty"`
}

// ContainerStateRunning holds timing details for a running container.
type ContainerStateRunning struct {
	StartedAt time.Time `json:"startedAt"`
}

// ContainerStateWaiting holds the reason and message for a waiting container (e.g. CrashLoopBackOff, ContainerCreating).
type ContainerStateWaiting struct {
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
}

// ContainerStateTerminated holds exit status and metadata for a terminated container.
type ContainerStateTerminated struct {
	ExitCode    int32      `json:"exitCode"`
	Signal      int32      `json:"signal,omitempty"`
	Reason      string     `json:"reason,omitempty"`
	Message     string     `json:"message,omitempty"`
	StartedAt   *time.Time `json:"startedAt,omitempty"`
	FinishedAt  *time.Time `json:"finishedAt,omitempty"`
	ContainerID string     `json:"containerId,omitempty"`
}

// ContainerState encapsulates running, waiting, or terminated container statuses.
type ContainerState struct {
	Status     string                    `json:"status"` // "running", "waiting", "terminated"
	Running    *ContainerStateRunning    `json:"running,omitempty"`
	Waiting    *ContainerStateWaiting    `json:"waiting,omitempty"`
	Terminated *ContainerStateTerminated `json:"terminated,omitempty"`
}

// ContainerDetail represents detailed state for a container inside a pod.
type ContainerDetail struct {
	Name         string         `json:"name"`
	Image        string         `json:"image"`
	Ready        bool           `json:"ready"`
	RestartCount int32          `json:"restartCount"`
	State        ContainerState `json:"state"`
	// LastTermination is how the run before the current one ended.
	LastTermination *ContainerStateTerminated `json:"lastTermination,omitempty"`
	// Ports lists declared container ports, e.g. "8080/TCP (http)".
	Ports []string `json:"ports"`
}

// ResourceEvent is a Kubernetes event recorded against a single resource.
type ResourceEvent struct {
	Type     string    `json:"type"` // "Normal" or "Warning"
	Reason   string    `json:"reason"`
	Message  string    `json:"message"`
	Count    int32     `json:"count"`
	Source   string    `json:"source"`
	Age      string    `json:"age"`
	LastSeen time.Time `json:"lastSeen"`
}

// ResourceMetadata carries the live labels, annotations, and pod selector of a resource.
type ResourceMetadata struct {
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations"`
	// Selector is the formatted pod selector for workloads that have one, e.g. "app=api,tier=web".
	Selector string `json:"selector"`
}

// DeploymentSummary represents a flattened Kubernetes apps/v1 Deployment DTO.
type DeploymentSummary struct {
	Name          string `json:"name"`
	Namespace     string `json:"namespace"`
	Status        string `json:"status"`
	Ready         string `json:"ready"`
	ReadyReplicas int32  `json:"readyReplicas"`
	TotalReplicas int32  `json:"totalReplicas"`
	UpToDate      int32  `json:"upToDate"`
	Available     int32  `json:"available"`
	Age           string `json:"age"`
	Conditions    string `json:"conditions"`
}

// StatefulSetSummary represents a flattened Kubernetes apps/v1 StatefulSet DTO.
type StatefulSetSummary struct {
	Name          string `json:"name"`
	Namespace     string `json:"namespace"`
	Status        string `json:"status"`
	Ready         string `json:"ready"`
	ReadyReplicas int32  `json:"readyReplicas"`
	TotalReplicas int32  `json:"totalReplicas"`
	Age           string `json:"age"`
	ServiceName   string `json:"serviceName"`
}

// JobSummary represents a flattened Kubernetes batch/v1 Job DTO.
type JobSummary struct {
	Name        string `json:"name"`
	Namespace   string `json:"namespace"`
	Status      string `json:"status"`
	Completions string `json:"completions"`
	Duration    string `json:"duration"`
	Age         string `json:"age"`
	Image       string `json:"image"`
}

// CronJobSummary represents a flattened Kubernetes batch/v1 CronJob DTO.
type CronJobSummary struct {
	Name                string `json:"name"`
	Namespace           string `json:"namespace"`
	Schedule            string `json:"schedule"`
	ScheduleDescription string `json:"scheduleDescription"`
	Suspend             bool   `json:"suspend"`
	ActiveJobs          int    `json:"activeJobs"`
	LastSchedule        string `json:"lastSchedule"`
	Age                 string `json:"age"`
}

// AppSettingsDTO holds persisted application context, namespace, and UI preferences.
type AppSettingsDTO struct {
	LastContext       string            `json:"lastContext,omitempty"`
	LastNamespace     string            `json:"lastNamespace,omitempty"`
	ContextNamespaces map[string]string `json:"contextNamespaces,omitempty"`
	Preferences       map[string]string `json:"preferences,omitempty"`
}

// LogStreamRequest defines the parameters required to establish an event-driven log stream.
type LogStreamRequest struct {
	// ContextName is the context the pod is in. The request is refused if another one is active.
	ContextName   string `json:"contextName"`
	Namespace     string `json:"namespace"`
	PodName       string `json:"podName"`
	ContainerName string `json:"containerName"`
	TailLines     *int64 `json:"tailLines,omitempty"`
	SinceSeconds  *int64 `json:"sinceSeconds,omitempty"`
	Previous      bool   `json:"previous,omitempty"` // those of the container's last run, which end; others are followed
	AllLines      bool   `json:"allLines,omitempty"`
}

// LogWindowRequest asks for the lines around a moment, or for the newest ones, without following the log.
type LogWindowRequest struct {
	// ContextName is the context the pod is in. The request is refused if another one is active.
	ContextName   string        `json:"contextName"`
	Namespace     string        `json:"namespace"`
	PodName       string        `json:"podName"`
	ContainerName string        `json:"containerName,omitempty"`
	At            time.Time     `json:"at"` // zero for the newest lines
	Around        time.Duration `json:"around"`
	MaxLines      int           `json:"maxLines"` // on each side of At
}

// LogWindow is a part of a log, oldest line first.
type LogWindow struct {
	Lines       []LogPayload `json:"lines"`
	EarlierLeft bool         `json:"earlierLeft"` // lines before these were left out because of MaxLines
	LaterLeft   bool         `json:"laterLeft"`
	Note        string       `json:"note,omitempty"` // why the log does not go back as far as asked, if it doesn't
}

// CopyToPodRequest specifies parameters for uploading a local file/directory to a container.
type CopyToPodRequest struct {
	ContextName   string `json:"contextName"`
	Namespace     string `json:"namespace"`
	PodName       string `json:"podName"`
	ContainerName string `json:"containerName,omitempty"`
	LocalPath     string `json:"localPath"`
	RemotePath    string `json:"remotePath"`
}

// CopyFromPodRequest specifies parameters for downloading a file/directory from a container.
type CopyFromPodRequest struct {
	ContextName   string `json:"contextName"`
	Namespace     string `json:"namespace"`
	PodName       string `json:"podName"`
	ContainerName string `json:"containerName,omitempty"`
	RemotePath    string `json:"remotePath"`
	LocalPath     string `json:"localPath"`
}

// CopyFileResult summarizes a completed file transfer to or from a pod container.
type CopyFileResult struct {
	LocalPath        string `json:"localPath"`
	RemotePath       string `json:"remotePath"`
	BytesTransferred int64  `json:"bytesTransferred"`
	FilesCount       int    `json:"filesCount"`
	SkippedLinks     int    `json:"skippedLinks"` // counted for uploads only
	DurationMs       int64  `json:"durationMs"`
}

// ListPodFilesRequest specifies which directory of a container to list.
type ListPodFilesRequest struct {
	ContextName   string `json:"contextName"`
	Namespace     string `json:"namespace"`
	PodName       string `json:"podName"`
	ContainerName string `json:"containerName,omitempty"`
	Path          string `json:"path"`
}

// PodFileEntry represents a single entry returned when browsing a container directory.
type PodFileEntry struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	IsDir       bool   `json:"isDir"`
	Size        string `json:"size"`
	Permissions string `json:"permissions"`
	Modified    string `json:"modified"`
}

// LogPayload is a single log line, as EventLogStreamData delivers it.
type LogPayload struct {
	StreamID      string `json:"streamId"`
	PodName       string `json:"podName,omitempty"`
	Timestamp     string `json:"timestamp,omitempty"`
	Line          string `json:"line"`
	ContainerName string `json:"containerName"`
	IsStderr      bool   `json:"isStderr"`
}

// StreamErrorPayload describes an error that forced an active log stream to abort.
type StreamErrorPayload struct {
	StreamID string    `json:"streamId"`
	Error    *AppError `json:"error"`
}

// StreamEndPayload indicates that a log stream completed gracefully (EOF or stopped).
type StreamEndPayload struct {
	StreamID string `json:"streamId"`
	Reason   string `json:"reason"` // "eof" or "stopped"
}

// Values of StreamStatusPayload.Status.
const (
	StreamReconnecting = kube.LogReconnecting
	StreamReconnected  = kube.LogReconnected
	StreamRestarted    = kube.LogRestarted // reconnected, and the container has restarted
)

// StreamStatusPayload tells that a log stream was interrupted, or goes on. It arrives between the lines
// from before and after.
type StreamStatusPayload struct {
	StreamID string `json:"streamId"`
	Status   string `json:"status"`
}

// PortForwardRequest asks to make a port of a pod or service available on this computer.
type PortForwardRequest struct {
	ContextName string `json:"contextName"`
	Namespace   string `json:"namespace"`
	Kind        string `json:"kind"` // "Pod" or "Service"
	Name        string `json:"name"`
	Port        int    `json:"port"`
	LocalPort   int    `json:"localPort"` // 0 for any free one
}

// PortForward is a port on 127.0.0.1 that leads to one in the cluster.
type PortForward struct {
	ID        string `json:"id"`
	Namespace string `json:"namespace"`
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Port      int    `json:"port"`
	LocalPort int    `json:"localPort"`
}

// PortForwardsChanged holds the port forwards that are open now.
type PortForwardsChanged struct {
	Active []PortForward `json:"active"`
	Lost   *PortForward  `json:"lost,omitempty"` // one that just ended by itself
}

// ExecRequest defines the parameters required to establish an interactive pod exec session.
type ExecRequest struct {
	ContextName   string `json:"contextName"`
	Namespace     string `json:"namespace"`
	PodName       string `json:"podName"`
	ContainerName string `json:"containerName,omitempty"`
	Command       string `json:"command,omitempty"`
	Cols          uint16 `json:"cols"`
	Rows          uint16 `json:"rows"`
}

// ExecExitPayload indicates that an interactive exec session has exited.
type ExecExitPayload struct {
	SessionID string `json:"sessionId"`
	ExitCode  int    `json:"exitCode"`
	Error     string `json:"error,omitempty"`
}

// ClusterOverview provides a high-level summary of the connected cluster.
type ClusterOverview struct {
	ContextName string `json:"contextName"`
	PodCount    int    `json:"podCount"`
	RunningPods int    `json:"runningPods"`
	PendingPods int    `json:"pendingPods"`
	FailedPods  int    `json:"failedPods"`
}

// ClusterHealthInfo provides detailed connectivity, latency, and identity metadata for the active context.
type ClusterHealthInfo struct {
	Endpoint      string `json:"endpoint"`
	ServerVersion string `json:"serverVersion"`
	LatencyMs     int64  `json:"latencyMs"`
	AuthIdentity  string `json:"authIdentity"`
	Status        string `json:"status"` // "connected", "degraded", "disconnected"
	Error         string `json:"error,omitempty"`
}

// NodeSummary represents a flattened Kubernetes core/v1 Node DTO.
type NodeSummary struct {
	Name       string `json:"name"`
	Status     string `json:"status"`
	Roles      string `json:"roles"`
	Version    string `json:"version"`
	InternalIP string `json:"internalIp"`
	OSImage    string `json:"osImage"`
	Age        string `json:"age"`
}

// ServiceSummary represents a flattened Kubernetes core/v1 Service DTO.
type ServiceSummary struct {
	Name       string            `json:"name"`
	Namespace  string            `json:"namespace"`
	Type       string            `json:"type"`
	ClusterIP  string            `json:"clusterIp"`
	ExternalIP string            `json:"externalIp"`
	Ports      string            `json:"ports"`
	Age        string            `json:"age"`
	Selector   map[string]string `json:"selector,omitempty"`
}

// IngressSummary represents a flattened Kubernetes networking/v1 Ingress DTO.
type IngressSummary struct {
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
	Hosts     string `json:"hosts"`
	Endpoints string `json:"endpoints"`
	ClassName string `json:"className"`
	Age       string `json:"age"`
}

// ConfigMapSummary represents a flattened Kubernetes core/v1 ConfigMap DTO.
type ConfigMapSummary struct {
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
	KeysCount int    `json:"keysCount"`
	Age       string `json:"age"`
}

// SecretSummary represents a flattened Kubernetes core/v1 Secret DTO.
type SecretSummary struct {
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
	Type      string `json:"type"` // "Opaque", "kubernetes.io/tls", etc.
	KeysCount int    `json:"keysCount"`
	Age       string `json:"age"`
}

// ConfigData holds the entries of a ConfigMap or Secret.
type ConfigData struct {
	Values     map[string]string `json:"values"`
	BinaryKeys []string          `json:"binaryKeys"` // keys whose value isn't text and is given as base64
}

// CountUnknown stands for a total that could not be read, for example without the right to list the resource.
const CountUnknown = -1

// ClusterConfigCounts holds the totals beside the views in the sidebar, except for pods. Each can be CountUnknown.
type ClusterConfigCounts struct {
	DeploymentCount  int `json:"deploymentCount"`
	StatefulSetCount int `json:"statefulSetCount"`
	JobCount         int `json:"jobCount"`
	CronJobCount     int `json:"cronJobCount"`
	NodeCount        int `json:"nodeCount"`
	ServiceCount     int `json:"serviceCount"`
	IngressCount     int `json:"ingressCount"`
	ConfigMapCount   int `json:"configMapCount"`
	SecretCount      int `json:"secretCount"`
}

// UnknownCounts are the totals before any is read.
func UnknownCounts() ClusterConfigCounts {
	return ClusterConfigCounts{CountUnknown, CountUnknown, CountUnknown, CountUnknown, CountUnknown, CountUnknown, CountUnknown, CountUnknown, CountUnknown}
}

// ============================================================================
// Service Interface Contract
// ============================================================================

// KubeBridgeContract is what the interface (pkg/ui) may ask of the backend. Its tests replace it with a fake.
type KubeBridgeContract interface {
	// GetInitialState executes the Phase 1 Critical Path (active context, namespace, pods)
	// and triggers Phase 2 background warm-up goroutines.
	GetInitialState() (*InitialBootstrapState, error)

	// GetContexts returns all available Kubernetes contexts discovered from kubeconfig.
	GetContexts() ([]KubeContext, error)

	// SwitchContext switches the active Kubernetes context.
	SwitchContext(contextName string) error

	// SetNamespace updates the active namespace in session memory.
	SetNamespace(namespace string) error

	// GetNamespaces returns all namespaces in the currently active cluster context.
	GetNamespaces() ([]Namespace, error)

	// GetPods returns a stripped list of pods for a given namespace (or "" for all namespaces).
	// fromWatch allows answering from the informer's copy; pass it only in response to a watch event.
	GetPods(namespace string, fromWatch bool) ([]PodSummary, error)

	// GetDeployments returns all deployments in the specified namespace (or all if namespace is empty or "all").
	GetDeployments(namespace string) ([]DeploymentSummary, error)

	// GetStatefulSets returns all statefulsets in the specified namespace (or all if namespace is empty or "all").
	GetStatefulSets(namespace string) ([]StatefulSetSummary, error)

	// GetJobs returns all jobs in the specified namespace (or all if namespace is empty or "all").
	GetJobs(namespace string) ([]JobSummary, error)

	// GetCronJobs returns all cronjobs in the specified namespace (or all if namespace is empty or "all").
	GetCronJobs(namespace string) ([]CronJobSummary, error)

	// TriggerCronJob creates a new manual Job run from an existing CronJob.
	TriggerCronJob(contextName, namespace, cronJobName string) (*JobSummary, error)

	// RerunJob creates a new Job clone to rerun an existing Job.
	RerunJob(contextName, namespace, jobName string) (*JobSummary, error)

	// GetContainerDetails returns detailed container statuses for a specific pod.
	GetContainerDetails(contextName, namespace, podName string) ([]ContainerDetail, error)

	// StartLogStream initiates an asynchronous log stream and returns a unique stream session ID.
	// Log lines are emitted asynchronously as EventLogStreamData.
	StartLogStream(req LogStreamRequest) (string, error)

	// StopLogStream terminates an active log stream by its session ID.
	StopLogStream(streamID string) error

	// GetLogWindow reads the lines around a moment, also from before the container's last restart.
	GetLogWindow(req LogWindowRequest) (*LogWindow, error)

	// GetClusterOverview returns aggregate cluster metrics for the active context.
	GetClusterOverview() (ClusterOverview, error)

	// GetClusterHealthInfo returns connectivity, latency, endpoint, and server version details for active context.
	GetClusterHealthInfo() (ClusterHealthInfo, error)

	// DeletePod deletes a pod by name in the given namespace with an optional grace period.
	DeletePod(contextName, namespace, podName string, gracePeriodSeconds *int64) error

	// RestartPod gracefully deletes a controller-managed pod so that its controller recreates it.
	RestartPod(contextName, namespace, podName string) error

	// GetJobLatestPod returns the newest pod of a Job, or of the newest run of a CronJob.
	GetJobLatestPod(contextName, kind, namespace, name string) (*PodSummary, error)

	// GetControllerPods returns all active matching pods for a given workload controller or Service.
	GetControllerPods(contextName, namespace, kind, name string) ([]PodSummary, error)

	// GetApplicationLogs returns all log lines currently stored in the in-memory application ring buffer.
	GetApplicationLogs() ([]string, error)

	// ClearApplicationLogs clears all log lines currently stored in the in-memory application ring buffer.
	ClearApplicationLogs() error

	// GetNodes returns all cluster nodes.
	GetNodes() ([]NodeSummary, error)

	// GetServices returns all services in the specified namespace (or all if namespace is "all" or "").
	GetServices(namespace string) ([]ServiceSummary, error)

	// GetIngresses returns all ingresses in the specified namespace (or all if namespace is "all" or "").
	GetIngresses(namespace string) ([]IngressSummary, error)

	// GetConfigMaps returns all configmaps in the specified namespace (or all if namespace is "all" or "").
	GetConfigMaps(namespace string) ([]ConfigMapSummary, error)

	// GetSecrets returns all secrets in the specified namespace (or all if namespace is "all" or "").
	GetSecrets(namespace string) ([]SecretSummary, error)

	// GetClusterConfigCounts returns the totals for the sidebar. With an error, all are CountUnknown.
	GetClusterConfigCounts(namespace string) (ClusterConfigCounts, error)

	// GetResourceYAML fetches a resource by kind, namespace, and name, returning its authentic YAML manifest.
	GetResourceYAML(contextName, kind, namespace, name string) (string, error)

	// GetResourceEvents returns the events recorded against a resource, newest first.
	GetResourceEvents(contextName, kind, namespace, name string) ([]ResourceEvent, error)

	// GetResourceMetadata returns the live labels, annotations, and pod selector of a resource.
	GetResourceMetadata(contextName, kind, namespace, name string) (ResourceMetadata, error)

	// ScaleWorkload sets the replica count of a Deployment or StatefulSet.
	ScaleWorkload(contextName, namespace, kind, name string, replicas int32) error

	// RestartRollout triggers a rolling restart of a Deployment or StatefulSet.
	RestartRollout(contextName, namespace, kind, name string) error

	// DeleteWorkload deletes a Deployment, StatefulSet, Job, or CronJob and its dependents.
	DeleteWorkload(contextName, namespace, kind, name string) error

	// SetCronJobSuspend suspends or resumes a CronJob's schedule.
	SetCronJobSuspend(contextName, namespace, name string, suspend bool) error

	// GetConfigMapData returns all key-value entries for a configmap.
	GetConfigMapData(contextName, namespace, name string) (*ConfigData, error)

	// GetSecretData returns all decoded key-value entries for a secret.
	GetSecretData(contextName, namespace, name string) (*ConfigData, error)

	// DeleteConfigMap deletes a configmap by name in the specified namespace.
	DeleteConfigMap(contextName, namespace, name string) error

	// DeleteSecret deletes a secret by name in the specified namespace.
	DeleteSecret(contextName, namespace, name string) error

	// StartPodExec starts an interactive PTY exec session in the specified pod container.
	StartPodExec(req ExecRequest) (string, error)

	// ExecWrite sends raw input characters (stdin) to the active exec session.
	ExecWrite(sessionID, data string) error

	// ExecResize adjusts the PTY terminal window dimensions for the active exec session.
	ExecResize(sessionID string, cols, rows uint16) error

	// StopPodExec gracefully terminates an active pod exec session.
	StopPodExec(sessionID string) error

	// StartPortForward makes a port of a pod or service available on 127.0.0.1.
	StartPortForward(req PortForwardRequest) (*PortForward, error)

	// StopPortForward ends a port forward.
	StopPortForward(id string) error

	// CopyToClipboard copies text to the native system clipboard using Wails runtime.
	CopyToClipboard(text string) error

	// GetAppSettings returns persisted context, namespace, and UI preferences.
	GetAppSettings() (AppSettingsDTO, error)

	// ExportLogsToFile opens a native save dialog and writes exported log content to disk.
	ExportLogsToFile(defaultFilename, format, content string) (string, error)

	// PickLocalFile opens a native file picker dialog and returns the selected path.
	PickLocalFile(title string, allowDirectories bool) (string, error)

	// PickSaveFile opens a native save dialog and returns the chosen path.
	PickSaveFile(title, defaultFilename string) (string, error)

	// CopyFileToPod transfers a local file or directory into a running container.
	CopyFileToPod(req CopyToPodRequest) (*CopyFileResult, error)

	// CopyFileFromPod downloads a file or directory from a running container to local disk.
	CopyFileFromPod(req CopyFromPodRequest) (*CopyFileResult, error)

	// ListPodFiles lists entries inside a directory of a running container.
	ListPodFiles(req ListPodFilesRequest) ([]PodFileEntry, error)
}

// ============================================================================
// EventEmitter
// ============================================================================

// EventEmitter is an optional callback interface used to broadcast IPC events.
type EventEmitter interface {
	Emit(eventName string, optionalData ...interface{})
}

// NoopEventEmitter is a default null-object implementation of EventEmitter.
type NoopEventEmitter struct{}

func (NoopEventEmitter) Emit(string, ...interface{}) {}
