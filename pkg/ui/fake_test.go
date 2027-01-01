package ui

import (
	"cmp"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/teeaa/kermitt/pkg/ipc"
	"github.com/teeaa/wails-shared/uitest"
)

// fakeBridge is a cluster with a few pods. A method that it does not have panics.
type fakeBridge struct {
	ipc.KubeBridgeContract
	mu    sync.Mutex
	calls []string
	extra []ipc.PodSummary // more pods of every workload

	forwards []ipc.PortForward
	stall    chan struct{} // input for a shell waits until this is closed, if there is one
	emit     func(name string, data ...any)
}

func (b *fakeBridge) called(format string, args ...any) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls = append(b.calls, fmt.Sprintf(format, args...))
}

func (b *fakeBridge) has(call string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, c := range b.calls {
		if c == call {
			return true
		}
	}
	return false
}

func fakePods() []ipc.PodSummary {
	pod := func(name, ns string, status ipc.PodPhase, ready, total int, restarts int32, age string) ipc.PodSummary {
		return ipc.PodSummary{Name: name, Namespace: ns, Status: status, ReadyContainers: ready, TotalContainers: total, RestartCount: restarts, Age: age,
			IP: "10.42.0.17", NodeName: "node-a", Containers: []string{"app"}, CPUUsage: "12m", CPULimit: "500m", MemoryUsage: "85Mi", MemoryLimit: "256Mi"}
	}
	return []ipc.PodSummary{
		pod("api-7d9f8b6c5d-x2x9k", "default", "Running", 1, 1, 0, "2d"), pod("worker-6b7c9d8f4-abcde", "default", "CrashLoopBackOff", 0, 1, 14, "3h"),
		pod("web-5f6d7c8b9-qwert", "shop", "Running", 2, 2, 1, "5d"), pod("migrate-x7k2p", "shop", "Completed", 0, 1, 0, "6d"),
		pod("postgres-0", "data", "Pending", 0, 1, 0, "12s"),
	}
}

func (b *fakeBridge) GetInitialState() (*ipc.InitialBootstrapState, error) {
	return &ipc.InitialBootstrapState{ActiveContext: "acme-prod", ActiveNamespace: "all", Pods: fakePods()}, nil
}
func (b *fakeBridge) GetContexts() ([]ipc.KubeContext, error) {
	return []ipc.KubeContext{{Name: "acme-prod", ClusterName: "acme"}, {Name: "acme-staging", ClusterName: "acme-st"}, {Name: "docker-desktop", ClusterName: "docker-desktop"}}, nil
}
func (b *fakeBridge) SwitchContext(name string) error {
	b.called("switch %s", name)
	return nil
}
func (b *fakeBridge) SetNamespace(ns string) error {
	b.called("namespace %s", ns)
	return nil
}
func (b *fakeBridge) GetNamespaces() ([]ipc.Namespace, error) {
	return []ipc.Namespace{{Name: "data"}, {Name: "default"}, {Name: "shop"}}, nil
}
func (b *fakeBridge) GetPods(string, bool) ([]ipc.PodSummary, error) { return fakePods(), nil }
func (b *fakeBridge) GetClusterOverview() (ipc.ClusterOverview, error) {
	return ipc.ClusterOverview{FailedPods: 1}, nil
}
func (b *fakeBridge) GetClusterHealthInfo() (ipc.ClusterHealthInfo, error) {
	return ipc.ClusterHealthInfo{Endpoint: "https://10.0.0.1:6443", ServerVersion: "v1.33.1", LatencyMs: 12, Status: "connected"}, nil
}
func (b *fakeBridge) GetClusterConfigCounts(string) (ipc.ClusterConfigCounts, error) {
	return ipc.ClusterConfigCounts{DeploymentCount: 3, NodeCount: 2, SecretCount: 4}, nil
}
func (b *fakeBridge) GetAppSettings() (ipc.AppSettingsDTO, error) { return ipc.AppSettingsDTO{}, nil }
func (b *fakeBridge) CopyToClipboard(text string) error {
	b.called("copy %s", text)
	return nil
}
func (b *fakeBridge) DeletePod(context, ns, name string, grace *int64) error {
	b.called("delete %s %s/%s", context, ns, name)
	return nil
}
func (b *fakeBridge) GetDeployments(string) ([]ipc.DeploymentSummary, error) {
	return []ipc.DeploymentSummary{{Name: "api", Namespace: "default", Status: "Ready", Ready: "2/2", ReadyReplicas: 2, TotalReplicas: 2, UpToDate: 2, Available: 2, Age: "2d"}}, nil
}

func (b *fakeBridge) GetStatefulSets(string) ([]ipc.StatefulSetSummary, error) { return nil, nil }
func (b *fakeBridge) GetJobs(string) ([]ipc.JobSummary, error)                 { return nil, nil }
func (b *fakeBridge) GetCronJobs(string) ([]ipc.CronJobSummary, error)         { return nil, nil }
func (b *fakeBridge) GetNodes() ([]ipc.NodeSummary, error) {
	return []ipc.NodeSummary{{Name: "node-a", Status: "Ready", Roles: "worker", Version: "v1.33.1", InternalIP: "10.0.0.5", OSImage: "Bottlerocket", Age: "90d"}}, nil
}
func (b *fakeBridge) GetServices(string) ([]ipc.ServiceSummary, error)     { return nil, nil }
func (b *fakeBridge) GetIngresses(string) ([]ipc.IngressSummary, error)    { return nil, nil }
func (b *fakeBridge) GetConfigMaps(string) ([]ipc.ConfigMapSummary, error) { return nil, nil }
func (b *fakeBridge) GetSecrets(string) ([]ipc.SecretSummary, error)       { return nil, nil }

func (b *fakeBridge) GetContainerDetails(string, string, string) ([]ipc.ContainerDetail, error) {
	return []ipc.ContainerDetail{{Name: "app", Ready: true, Image: "acme/api:1.4.2", Ports: []string{"8080/TCP (http)", "9090/TCP"}}, {Name: "sidecar", Image: "envoy:1.30"}}, nil
}
func (b *fakeBridge) GetControllerPods(string, string, string, string) ([]ipc.PodSummary, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append(fakePods()[:3], b.extra...), nil
}

var fakeLines = []string{
	`Starting server on :8080`,
	`{"level":"info","msg":"request","method":"GET","path":"/api/v1/orders","status":200,"ms":12.5,"cached":false}`,
	`level=warn msg="slow query" table=orders duration=1.8s`,
	`GET /healthz 200 0.1ms`,
	`ERROR could not reach payments: dial tcp 10.0.3.7:443: i/o timeout`,
	`user "Zoë 日本" logged in from 10.1.2.3`,
}

// StartLogStream sends the first lines before it returns the ID, like the real one can.
func (b *fakeBridge) StartLogStream(r ipc.LogStreamRequest) (string, error) {
	id := "log-" + r.PodName + "-" + r.ContainerName
	b.called("logs %s %s/%s %s", r.ContextName, r.Namespace, r.PodName, r.ContainerName)
	if r.Previous {
		return "", &ipc.AppError{Message: "previous terminated container not found"}
	}
	lines := make([]ipc.LogPayload, len(fakeLines))
	for i, l := range fakeLines {
		lines[i] = ipc.LogPayload{StreamID: id, PodName: r.PodName, ContainerName: r.ContainerName, Line: l, Timestamp: fmt.Sprintf("2026-12-24T10:15:%02d.000000000Z", i)}
	}
	b.emit(ipc.EventLogStreamData, lines)
	return id, nil
}

// GetLogWindow gives every pod a line each second of the first minute after 10:15.
func (b *fakeBridge) GetLogWindow(r ipc.LogWindowRequest) (*ipc.LogWindow, error) {
	b.called("window %s %s/%s %s", r.ContextName, r.Namespace, r.PodName, r.ContainerName)
	if strings.HasPrefix(r.PodName, "worker") {
		return nil, &ipc.AppError{Message: "timed out"}
	}
	w := &ipc.LogWindow{}
	if strings.HasPrefix(r.PodName, "web") {
		w.Note = "The pod is newer than that."
	}
	for i := range 60 {
		w.Lines = append(w.Lines, ipc.LogPayload{PodName: r.PodName, ContainerName: r.ContainerName, Line: fakeLines[i%len(fakeLines)], Timestamp: fmt.Sprintf("2026-12-24T10:15:%02dZ", i)})
	}
	return w, nil
}
func (b *fakeBridge) StopLogStream(id string) error {
	b.called("stop %s", id)
	return nil
}
func (b *fakeBridge) StartPodExec(r ipc.ExecRequest) (string, error) {
	b.called("exec %s %s/%s %dx%d", r.ContextName, r.Namespace, r.PodName, r.Cols, r.Rows)
	b.emit(ipc.EventExecStdoutPrefix+"s1", "\x1b[1;32mroot@api\x1b[0m:/app# ")
	return "s1", nil
}
func (b *fakeBridge) ExecWrite(id, data string) error {
	if b.stall != nil {
		<-b.stall
	}
	b.called("write %s %s", id, data)
	b.emit(ipc.EventExecStdoutPrefix+id, data)
	return nil
}
func (b *fakeBridge) ExecResize(id string, cols, rows uint16) error {
	b.called("resize %s", id)
	return nil
}
func (b *fakeBridge) StopPodExec(id string) error {
	b.called("stop %s", id)
	return nil
}

func (b *fakeBridge) StartPortForward(r ipc.PortForwardRequest) (*ipc.PortForward, error) {
	b.called("forward %s %s %s/%s %d to %d", r.ContextName, r.Kind, r.Namespace, r.Name, r.Port, r.LocalPort)
	if r.LocalPort == 9999 {
		return nil, &ipc.AppError{Message: "Port 9999 on this computer can't be used."}
	}
	f := ipc.PortForward{ID: r.Name, Namespace: r.Namespace, Kind: r.Kind, Name: r.Name, Port: r.Port, LocalPort: cmp.Or(r.LocalPort, 50123)}
	b.mu.Lock()
	b.forwards = append(b.forwards, f)
	active := slices.Clone(b.forwards)
	b.mu.Unlock()
	b.emit(ipc.EventPortForwardsChanged, ipc.PortForwardsChanged{Active: active})
	return &f, nil
}
func (b *fakeBridge) StopPortForward(id string) error {
	b.called("stop %s", id)
	b.mu.Lock()
	b.forwards = slices.DeleteFunc(b.forwards, func(f ipc.PortForward) bool { return f.ID == id })
	active := slices.Clone(b.forwards)
	b.mu.Unlock()
	b.emit(ipc.EventPortForwardsChanged, ipc.PortForwardsChanged{Active: active})
	return nil
}

func (b *fakeBridge) GetResourceYAML(_, kind, namespace, name string) (string, error) {
	if kind == "secret" {
		return `apiVersion: v1
data:
  password: aHVudGVyMg==
kind: Secret
metadata:
  annotations:
    kubectl.kubernetes.io/last-applied-configuration: |
      {"kind":"Secret","stringData":{"password":"hunter2"}}
  name: ` + name + "\n", nil
	}
	return "apiVersion: v1\nkind: " + kind + "\nmetadata:\n  name: " + name + "\n  namespace: " + namespace + "\n" + strings.Repeat("  # more\n", 60), nil
}
func (b *fakeBridge) GetResourceEvents(string, string, string, string) ([]ipc.ResourceEvent, error) {
	return []ipc.ResourceEvent{
		{Type: "Warning", Reason: "BackOff", Message: "Back-off restarting failed container app in pod worker-6b7c9d8f4-abcde_default(0f1e)", Count: 14, Source: "kubelet", Age: "2m"},
		{Type: "Normal", Reason: "Pulled", Message: "Container image \"acme/api:1.4.2\" already present on machine", Count: 1, Source: "kubelet", Age: "3h"},
	}, nil
}
func (b *fakeBridge) GetResourceMetadata(string, string, string, string) (ipc.ResourceMetadata, error) {
	return ipc.ResourceMetadata{Labels: map[string]string{"app": "api", "tier": "web"}, Annotations: map[string]string{"prometheus.io/scrape": "true"}, Selector: "app=api"}, nil
}
func (b *fakeBridge) GetConfigMapData(string, string, string) (*ipc.ConfigData, error) {
	return &ipc.ConfigData{Values: map[string]string{"app.yaml": "log:\n  level: info\nport: 8080\n", "empty": "", "logo.png": "iVBORw0KGgo="}, BinaryKeys: []string{"logo.png"}}, nil
}
func (b *fakeBridge) GetSecretData(string, string, string) (*ipc.ConfigData, error) {
	return &ipc.ConfigData{Values: map[string]string{"password": "hunter2", "username": "admin"}}, nil
}
func (b *fakeBridge) ListPodFiles(r ipc.ListPodFilesRequest) ([]ipc.PodFileEntry, error) {
	b.called("list %s %s", r.ContainerName, r.Path)
	return []ipc.PodFileEntry{{Name: "log", Path: "/var/log", IsDir: true, Modified: "2026-12-24 09:10"}, {Name: "dump.sql", Path: "/var/dump.sql", Size: "1.2M", Modified: "2026-12-23 18:00"}}, nil
}
func (b *fakeBridge) CopyFileFromPod(r ipc.CopyFromPodRequest) (*ipc.CopyFileResult, error) {
	b.called("download %s %s/%s %s %s to %s", r.ContextName, r.Namespace, r.PodName, r.ContainerName, r.RemotePath, r.LocalPath)
	return &ipc.CopyFileResult{BytesTransferred: 2048, FilesCount: 1}, nil
}
func (b *fakeBridge) CopyFileToPod(r ipc.CopyToPodRequest) (*ipc.CopyFileResult, error) {
	b.called("upload %s %s/%s %s %s to %s", r.ContextName, r.Namespace, r.PodName, r.ContainerName, r.LocalPath, r.RemotePath)
	return &ipc.CopyFileResult{BytesTransferred: 2048, FilesCount: 1}, nil
}
func (b *fakeBridge) ScaleWorkload(context, ns, kind, name string, replicas int32) error {
	b.called("scale %s %s %s/%s to %d", context, kind, ns, name, replicas)
	return nil
}
func (b *fakeBridge) GetApplicationLogs() ([]string, error) {
	return []string{`time=2026-12-24T10:00:00.5+01:00 level=INFO msg="[IPC] Loaded pods" count=5`, `time=2026-12-24T10:00:01Z level=ERROR msg="[LOGS] Could not start a stream" error="timed out"`}, nil
}

func fakeApp(t testing.TB, b ipc.KubeBridgeContract) *App {
	icon, err := os.ReadFile("../../build/appicon.png")
	if err != nil {
		t.Fatal(err)
	}
	a := New(Host{Bridge: b, Icon: icon, Version: "test", OpenLogWindow: func(LogTarget) error { return nil }, Notify: func(string, string, bool) error { return nil }, FocusMain: func() {}, Agents: func(string) error { return nil }})
	a.prefs = testPrefs(t)
	if f, ok := b.(*fakeBridge); ok {
		f.emit = a.Emit
	}
	return a
}

// openMain builds the main window without a screen.
func openMain(t *testing.T, b ipc.KubeBridgeContract) *mainWindow {
	t.Helper()
	return openApp(t, fakeApp(t, b))
}

func openApp(t *testing.T, a *App) *mainWindow {
	t.Helper()
	w := newWin(a)
	m := newMainWindow(w)
	a.mainOpened(m)
	m.start()
	if err := w.mount(m.element()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.view.Close)
	return m
}

// windows has the window that until made for each win.
var windows = map[*win]*uitest.Window{}

// until lets the window work until something is true.
func (w *win) until(t *testing.T, what string, is func() bool) {
	t.Helper()
	if windows[w] == nil {
		windows[w] = uitest.New(t, w.ui, 1300, 800)
		t.Cleanup(func() { delete(windows, w) })
	}
	windows[w].WaitFor(what, is)
}
