package ui

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/teeaa/kermitt/pkg/ipc"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
)

// The views of everything but pods.

func (m *mainWindow) newView(resource string) resourceView {
	switch resource {
	case "deployments":
		return newDeployments(m)
	case "statefulsets":
		return newStatefulSets(m)
	case "jobs":
		return newJobs(m)
	case "cronjobs":
		return newCronJobs(m)
	case "nodes":
		return newNodes(m)
	case "services":
		return newPair(m, newServices(m), newIngresses(m), "Services", "Ingresses")
	case "configmaps":
		return newPair(m, newConfigMaps(m), newSecrets(m), "ConfigMaps", "Secrets")
	}
	return m.pods
}

// col is a column that is only text.
func col[T any](key, label string, width, minWidth float64, text func(T) string) column[T] {
	return column[T]{key: key, label: label, width: width, minWidth: minWidth, text: text}
}

func nameCol[T any](width, minWidth float64, name func(T) string) column[T] {
	return column[T]{key: "name", label: "Name", width: width, minWidth: minWidth, required: true, text: name}
}

func ageCol[T any](width, minWidth float64, age func(T) string) column[T] {
	return column[T]{key: "age", label: "Age", width: width, minWidth: minWidth, text: age, compare: byAge(age)}
}

func numberCol[T any](key, label string, width, minWidth float64, align fluidui.TextAlign, n func(T) int) column[T] {
	return column[T]{key: key, label: label, width: width, minWidth: minWidth, align: align, text: func(it T) string { return strconv.Itoa(n(it)) }, compare: compareBy(n)}
}

// ---- Deployments and StatefulSets ----

// workload is what a Deployment and a StatefulSet have in common.
type workload struct {
	kind, name, namespace, status string
	ready, total                  int
	facts                         [][2]string // what only this kind has
}

func workloadFilters[T any](status func(T) string) []statusFilter[T] {
	var all []statusFilter[T]
	for _, s := range []string{"Ready", "Progressing", "Degraded"} {
		all = append(all, statusFilter[T]{value: s, label: s, alert: s == "Degraded", matches: func(it T) bool { return status(it) == s }})
	}
	return all
}

func workloadView[T any](m *mainWindow, v *listView[T], columns []column[T], of func(T) workload, copyDetail func(T) menuItem, restartNote, deleteNote string) *listView[T] {
	v.filters = workloadFilters(func(it T) string { return cmp.Or(of(it).status, "Ready") })
	v.table = &table[T]{
		key:  func(it T) string { return of(it).namespace + "/" + of(it).name },
		name: func(it T) string { return of(it).name },
		look: func(col string, it T) cellLook {
			switch w := of(it); {
			case col == "status":
				return cellLook{tone: workloadTone(w.status)}
			case col == "ready" && w.ready != w.total:
				return cellLook{ink: m.pal.amber, bold: true}
			}
			return cellLook{}
		},
		open: func(it T) { m.openWorkloadDetails(of(it), "details") },
		menu: func(it T) []menuItem {
			w := of(it)
			return []menuItem{
				{Icon: lucide.Box, Label: "Show pods", Do: func() {
					m.showPods(w.namespace, w.name, "ALL")
					m.toast("Showing the pods of " + w.name)
				}},
				{Icon: lucide.FileText, Label: "View logs", Do: func() { m.drawer.openWorkload(w.kind, w.name, w.namespace, "") }},
				{Icon: lucide.ScanSearch, Label: "View details", Do: func() { m.openWorkloadDetails(w, "details") }},
				{Icon: lucide.Activity, Label: "View events", Do: func() { m.openWorkloadDetails(w, "events") }},
				menuLine,
				m.copyItem(lucide.Copy, "Copy name", w.name),
				copyDetail(it),
				menuLine,
				{Icon: lucide.Scaling, Label: "Scale…", Disabled: m.switching, Do: func() { m.openScale(w, v.refresh) }},
				{Icon: lucide.RotateCw, Label: "Restart rollout", Disabled: m.switching, Do: func() {
					m.confirm(confirmation{title: "Restart rollout", namespace: w.namespace, name: w.name, description: restartNote, done: v.refresh,
						run: func(context string, _ bool) (string, error) {
							return fmt.Sprintf("Restarting the rollout of %s %q", v.one, w.name), m.Bridge.RestartRollout(context, w.namespace, w.kind, w.name)
						}})
				}},
				m.deleteItem(w.kind, v.one, w.namespace, w.name, deleteNote, v.refresh),
			}
		},
	}
	v.init(m, columns)
	return v
}

func workloadTone(status string) statusTone {
	switch status {
	case "", "Ready":
		return toneOK
	case "Progressing":
		return toneBusy
	}
	return toneBad
}

func (m *mainWindow) deleteItem(kind, one, namespace, name, note string, done func()) menuItem {
	return menuItem{Icon: lucide.Trash, Label: "Delete " + one, Danger: true, Disabled: m.switching, Do: func() {
		m.confirm(confirmation{title: "Delete " + one, danger: true, namespace: namespace, name: name, description: note, done: done,
			run: func(context string, _ bool) (string, error) {
				return fmt.Sprintf("%s %q deleted", kind, name), m.Bridge.DeleteWorkload(context, namespace, kind, name)
			}})
	}}
}

func newDeployments(m *mainWindow) resourceView {
	type item = ipc.DeploymentSummary
	center := fluidui.TextAlignCenter
	v := &listView[item]{title: "Deployments", what: "deployments", one: "deployment", resource: "deployments", fetch: m.Bridge.GetDeployments,
		fields: func(d item) []string { return []string{d.Name, d.Namespace} }}
	return workloadView(m, v, []column[item]{
		col("status", "Status", 130, 80, func(d item) string { return cmp.Or(d.Status, "Ready") }),
		nameCol(260, 120, func(d item) string { return d.Name }),
		col("namespace", "Namespace", 140, 100, func(d item) string { return d.Namespace }),
		{key: "ready", label: "Ready", width: 110, minWidth: 80, align: center, text: func(d item) string { return d.Ready }, compare: func(a, b item) int {
			return compareReady(int(a.ReadyReplicas), int(a.TotalReplicas), int(b.ReadyReplicas), int(b.TotalReplicas))
		}},
		numberCol("upToDate", "Up to date", 110, 80, center, func(d item) int { return int(d.UpToDate) }),
		numberCol("available", "Available", 110, 80, center, func(d item) int { return int(d.Available) }),
		ageCol(90, 65, func(d item) string { return d.Age }),
		col("conditions", "Conditions", 180, 120, func(d item) string { return d.Conditions }),
	}, func(d item) workload {
		return workload{"Deployment", d.Name, d.Namespace, d.Status, int(d.ReadyReplicas), int(d.TotalReplicas),
			[][2]string{{"Age", d.Age}, {"Up to date", strconv.Itoa(int(d.UpToDate))}, {"Conditions", d.Conditions}}}
	}, func(d item) menuItem {
		return menuItem{Icon: lucide.Tag, Label: "Copy pod selector", Do: func() {
			context := m.context
			async(m.win, func() (ipc.ResourceMetadata, error) {
				return m.Bridge.GetResourceMetadata(context, "Deployment", d.Namespace, d.Name)
			}, func(meta ipc.ResourceMetadata, err error) {
				if err != nil {
					m.toast(fmt.Sprintf("Could not read the pod selector of %q: %s", d.Name, errorText(err)))
					return
				}
				m.copy(meta.Selector, fmt.Sprintf("Copied pod selector %q", meta.Selector))
			})
		}}
	}, "Its pods are replaced a few at a time.", "This cannot be undone. Its pods are deleted too.")
}

func newStatefulSets(m *mainWindow) resourceView {
	type item = ipc.StatefulSetSummary
	v := &listView[item]{title: "StatefulSets", what: "StatefulSets", one: "StatefulSet", resource: "statefulsets", fetch: m.Bridge.GetStatefulSets,
		fields: func(s item) []string { return []string{s.Name, s.Namespace, s.ServiceName} }}
	return workloadView(m, v, []column[item]{
		col("status", "Status", 130, 95, func(s item) string { return cmp.Or(s.Status, "Ready") }),
		nameCol(260, 160, func(s item) string { return s.Name }),
		col("namespace", "Namespace", 140, 100, func(s item) string { return s.Namespace }),
		{key: "ready", label: "Ready", width: 110, minWidth: 80, align: fluidui.TextAlignCenter, text: func(s item) string { return s.Ready }, compare: func(a, b item) int {
			return compareReady(int(a.ReadyReplicas), int(a.TotalReplicas), int(b.ReadyReplicas), int(b.TotalReplicas))
		}},
		col("serviceName", "Service", 220, 140, func(s item) string { return s.ServiceName }),
		ageCol(90, 65, func(s item) string { return s.Age }),
	}, func(s item) workload {
		return workload{"StatefulSet", s.Name, s.Namespace, s.Status, int(s.ReadyReplicas), int(s.TotalReplicas),
			[][2]string{{"Age", s.Age}, {"Service", s.ServiceName}}}
	}, func(s item) menuItem {
		return menuItem{Icon: lucide.Tag, Label: "Copy service name", Do: func() { m.copy(s.ServiceName, fmt.Sprintf("Copied service name %q", s.ServiceName)) }}
	}, "Its pods are replaced one at a time, from the last to the first.",
		"This cannot be undone. Its pods are deleted too, but its PersistentVolumeClaims stay.")
}

// ---- Jobs and CronJobs ----

var jobTones = map[string]statusTone{"Completed": toneOK, "Running": toneBusy, "Suspended": toneIdle, "Failed": toneBad}

func newJobs(m *mainWindow) resourceView {
	type item = ipc.JobSummary
	status := func(j item) string { return cmp.Or(j.Status, "Running") }
	v := &listView[item]{title: "Jobs", what: "jobs", one: "job", resource: "jobs", fetch: m.Bridge.GetJobs,
		fields: func(j item) []string { return []string{j.Name, j.Namespace} }}
	for _, s := range []string{"Completed", "Running", "Suspended", "Failed"} {
		v.filters = append(v.filters, statusFilter[item]{value: s, label: s, alert: s == "Failed", matches: func(j item) bool { return status(j) == s }})
	}
	v.table = &table[item]{
		key: func(j item) string { return j.Namespace + "/" + j.Name }, name: func(j item) string { return j.Name },
		look: func(col string, j item) cellLook {
			switch col {
			case "status":
				if tone, ok := jobTones[status(j)]; ok {
					return cellLook{tone: tone}
				}
				return cellLook{tone: toneBad}
			case "image":
				return cellLook{mono: true}
			}
			return cellLook{}
		},
		open: func(j item) { m.openJobDetails("Job", j.Namespace, j.Name, "yaml") },
		menu: func(j item) []menuItem {
			return []menuItem{
				{Icon: lucide.FileText, Label: "View logs", Do: func() { m.openJobLogs("Job", j.Name, j.Namespace, false) }},
				{Icon: lucide.Rewind, Label: "View previous logs", Do: func() { m.openJobLogs("Job", j.Name, j.Namespace, true) }},
				{Icon: lucide.ScanSearch, Label: "View details", Do: func() { m.openJobDetails("Job", j.Namespace, j.Name, "yaml") }},
				{Icon: lucide.Activity, Label: "View events", Do: func() { m.openJobDetails("Job", j.Namespace, j.Name, "events") }},
				menuLine,
				m.copyItem(lucide.Copy, "Copy name", j.Name),
				m.copyItem(lucide.Box, "Copy container image", j.Image),
				menuLine,
				{Icon: lucide.RotateCw, Label: "Rerun job", Disabled: m.switching, Do: func() {
					m.confirm(confirmation{title: "Rerun job", namespace: j.Namespace, name: j.Name, done: v.refresh,
						description: "This starts a new job with the same settings. The old one stays.",
						run: func(context string, _ bool) (string, error) {
							return started(m.Bridge.RerunJob(context, j.Namespace, j.Name))
						}})
				}},
				m.deleteItem("Job", "job", j.Namespace, j.Name, "This cannot be undone. Its pods and their logs are deleted too.", v.refresh),
			}
		},
	}
	v.init(m, []column[item]{
		col("status", "Status", 130, 95, status),
		nameCol(260, 160, func(j item) string { return j.Name }),
		col("namespace", "Namespace", 140, 100, func(j item) string { return j.Namespace }),
		{key: "completions", label: "Completions", width: 120, minWidth: 90, align: fluidui.TextAlignCenter, text: func(j item) string { return j.Completions }},
		{key: "duration", label: "Duration", width: 110, minWidth: 80, text: func(j item) string { return j.Duration }, compare: byAge(func(j item) string { return j.Duration })},
		ageCol(90, 65, func(j item) string { return j.Age }),
		col("image", "Image", 240, 120, func(j item) string { return j.Image }),
	})
	return v
}

func started(job *ipc.JobSummary, err error) (string, error) {
	if err != nil || job == nil {
		return "Job started", err
	}
	return fmt.Sprintf("Job %q started", job.Name), nil
}

func suspendedText(c ipc.CronJobSummary) string {
	if c.Suspend {
		return "Suspended"
	}
	return "Active"
}

func newCronJobs(m *mainWindow) resourceView {
	type item = ipc.CronJobSummary
	v := &listView[item]{title: "CronJobs", what: "CronJobs", one: "CronJob", resource: "cronjobs", fetch: m.Bridge.GetCronJobs,
		fields: func(c item) []string { return []string{c.Name, c.Namespace, c.Schedule} }}
	for _, s := range []string{"Active", "Suspended"} {
		v.filters = append(v.filters, statusFilter[item]{value: s, label: s, matches: func(c item) bool { return suspendedText(c) == s }})
	}
	v.table = &table[item]{
		key: func(c item) string { return c.Namespace + "/" + c.Name }, name: func(c item) string { return c.Name },
		look: func(col string, c item) cellLook {
			if col == "suspend" {
				if c.Suspend {
					return cellLook{tone: toneIdle}
				}
				return cellLook{tone: toneOK}
			}
			return cellLook{}
		},
		open: func(c item) { m.openJobDetails("CronJob", c.Namespace, c.Name, "yaml") },
		menu: func(c item) []menuItem {
			title, note, done, glyph := "Suspend schedule", "No new jobs start until you resume the schedule. Jobs that are running continue.", "suspended", lucide.Pause
			if c.Suspend {
				title, note, done, glyph = "Resume schedule", "New jobs start again at the scheduled times.", "resumed", lucide.Play
			}
			return []menuItem{
				{Icon: lucide.FileText, Label: "View latest run's logs", Do: func() { m.openJobLogs("CronJob", c.Name, c.Namespace, false) }},
				{Icon: lucide.ScanSearch, Label: "View details", Do: func() { m.openJobDetails("CronJob", c.Namespace, c.Name, "yaml") }},
				{Icon: lucide.Activity, Label: "View events", Do: func() { m.openJobDetails("CronJob", c.Namespace, c.Name, "events") }},
				menuLine,
				m.copyItem(lucide.Copy, "Copy name", c.Name),
				m.copyItem(lucide.Clock, "Copy schedule", c.Schedule),
				menuLine,
				{Icon: lucide.Play, Label: "Run now", Disabled: m.switching, Do: func() {
					m.confirm(confirmation{title: "Run now", namespace: c.Namespace, name: c.Name, done: v.refresh,
						description: "This starts a job right away. The schedule stays the same.",
						run: func(context string, _ bool) (string, error) {
							return started(m.Bridge.TriggerCronJob(context, c.Namespace, c.Name))
						}})
				}},
				{Icon: glyph, Label: title, Disabled: m.switching, Do: func() {
					m.confirm(confirmation{title: title, namespace: c.Namespace, name: c.Name, description: note, done: v.refresh,
						run: func(context string, _ bool) (string, error) {
							return fmt.Sprintf("Schedule of %q %s", c.Name, done), m.Bridge.SetCronJobSuspend(context, c.Namespace, c.Name, !c.Suspend)
						}})
				}},
				m.deleteItem("CronJob", "CronJob", c.Namespace, c.Name, "This cannot be undone. The jobs it started are deleted too.", v.refresh),
			}
		},
	}
	v.init(m, []column[item]{
		nameCol(260, 160, func(c item) string { return c.Name }),
		col("namespace", "Namespace", 140, 100, func(c item) string { return c.Namespace }),
		col("schedule", "Schedule", 280, 140, func(c item) string { return strings.TrimSpace(c.Schedule + "   " + c.ScheduleDescription) }),
		col("suspend", "Status", 120, 95, suspendedText),
		numberCol("active", "Running", 90, 70, fluidui.TextAlignCenter, func(c item) int { return c.ActiveJobs }),
		{key: "lastSchedule", label: "Last run", width: 130, minWidth: 90, text: func(c item) string { return c.LastSchedule }, compare: byAge(func(c item) string { return c.LastSchedule })},
		ageCol(90, 65, func(c item) string { return c.Age }),
	})
	return v
}

// openJobLogs shows the logs of a job's newest pod.
func (m *mainWindow) openJobLogs(kind, name, namespace string, previous bool) {
	context := m.context
	async(m.win, func() (*ipc.PodSummary, error) { return m.Bridge.GetJobLatestPod(context, kind, namespace, name) }, func(pod *ipc.PodSummary, err error) {
		if context != m.context {
			return
		}
		m.reportIn(fmt.Sprintf("open logs of %s %q", kind, name), namespace, err)
		if err == nil && pod != nil {
			m.drawer.openPod(*pod, previous)
		}
	})
}

// ---- Cluster and config ----

// isSet is false for the placeholders that stand for "no value".
func isSet(value string) bool {
	return !slices.Contains([]string{"", "<none>", "<pending>", "*"}, value)
}

func (m *mainWindow) copyIfSet(glyph lucide.Icon, label, value, said string) []menuItem {
	if !isSet(value) {
		return nil
	}
	return []menuItem{{Icon: glyph, Label: label, Do: func() { m.copy(value, said) }}}
}

func newNodes(m *mainWindow) resourceView {
	type item = ipc.NodeSummary
	v := &listView[item]{title: "Nodes", what: "nodes", one: "node", resource: "nodes", global: true,
		fetch:  func(string) ([]item, error) { return m.Bridge.GetNodes() },
		fields: func(n item) []string { return []string{n.Name, n.Roles, n.InternalIP, n.Version} },
		table: &table[item]{
			key: func(n item) string { return n.Name }, name: func(n item) string { return n.Name },
			look: func(col string, n item) cellLook {
				if col == "status" {
					if n.Status == "Ready" {
						return cellLook{tone: toneOK}
					}
					return cellLook{tone: toneBad}
				}
				return cellLook{mono: col == "internalIp"}
			},
			open: func(n item) { m.openYAML("node", "", n.Name) },
			menu: func(n item) []menuItem {
				return []menuItem{
					{Icon: lucide.FileCode, Label: "View YAML", Do: func() { m.openYAML("node", "", n.Name) }},
					menuLine,
					{Icon: lucide.Copy, Label: "Copy name", Do: func() { m.copy(n.Name, "Node name copied") }},
					{Icon: lucide.Network, Label: "Copy internal IP", Do: func() { m.copy(n.InternalIP, "Internal IP copied") }},
					{Icon: lucide.Tag, Label: "Copy kubelet version", Do: func() { m.copy(n.Version, "Kubelet version copied") }},
				}
			},
		}}
	v.init(m, []column[item]{
		col("status", "Status", 110, 85, func(n item) string { return n.Status }),
		nameCol(260, 160, func(n item) string { return n.Name }),
		col("roles", "Roles", 150, 100, func(n item) string { return n.Roles }),
		col("version", "Version", 130, 90, func(n item) string { return n.Version }),
		col("internalIp", "Internal IP", 140, 100, func(n item) string { return n.InternalIP }),
		col("osImage", "OS image", 190, 120, func(n item) string { return n.OSImage }),
		ageCol(90, 65, func(n item) string { return n.Age }),
	})
	v.cols.sortKey = "name"
	return v
}

func newServices(m *mainWindow) *listView[ipc.ServiceSummary] {
	type item = ipc.ServiceSummary
	v := &listView[item]{title: "Services", what: "services", one: "service", resource: "services", history: "services-ingress-services-search", fetch: m.Bridge.GetServices,
		fields: func(s item) []string {
			return []string{s.Name, s.Namespace, s.Type, s.ClusterIP, s.ExternalIP, s.Ports}
		},
		table: &table[item]{
			key: func(s item) string { return s.Namespace + "/" + s.Name }, name: func(s item) string { return s.Name },
			look: func(col string, _ item) cellLook {
				return cellLook{mono: col == "clusterIp" || col == "externalIp" || col == "ports"}
			},
			open: func(s item) { m.openYAML("service", s.Namespace, s.Name) },
			menu: func(s item) []menuItem {
				return slices.Concat([]menuItem{
					{Icon: lucide.FileCode, Label: "View YAML", Do: func() { m.openYAML("service", s.Namespace, s.Name) }},
					m.forwardServiceItem(s),
					menuLine,
					{Icon: lucide.Copy, Label: "Copy name", Do: func() { m.copy(s.Name, "Service name copied") }},
				}, m.copyIfSet(lucide.Network, "Copy cluster IP", s.ClusterIP, "Cluster IP copied"),
					m.copyIfSet(lucide.Globe, "Copy external IP", s.ExternalIP, "External IP copied"),
					m.copyIfSet(lucide.Plug, "Copy ports", s.Ports, "Ports copied"))
			},
		}}
	v.init(m, []column[item]{
		nameCol(240, 150, func(s item) string { return s.Name }),
		col("namespace", "Namespace", 130, 90, func(s item) string { return s.Namespace }),
		col("type", "Type", 130, 90, func(s item) string { return s.Type }),
		col("clusterIp", "Cluster IP", 140, 100, func(s item) string { return s.ClusterIP }),
		col("externalIp", "External IP", 140, 100, func(s item) string { return s.ExternalIP }),
		col("ports", "Ports", 180, 120, func(s item) string { return s.Ports }),
		ageCol(90, 65, func(s item) string { return s.Age }),
	})
	v.cols.sortKey = "name"
	return v
}

func newIngresses(m *mainWindow) *listView[ipc.IngressSummary] {
	type item = ipc.IngressSummary
	v := &listView[item]{title: "Ingresses", what: "ingresses", one: "ingress", resource: "ingresses", history: "services-ingress-ingresses-search", fetch: m.Bridge.GetIngresses,
		fields: func(i item) []string { return []string{i.Name, i.Namespace, i.Hosts, i.Endpoints, i.ClassName} },
		table: &table[item]{
			key: func(i item) string { return i.Namespace + "/" + i.Name }, name: func(i item) string { return i.Name },
			look: func(col string, _ item) cellLook { return cellLook{mono: col == "hosts" || col == "endpoints"} },
			open: func(i item) { m.openYAML("ingress", i.Namespace, i.Name) },
			menu: func(i item) []menuItem {
				return slices.Concat([]menuItem{
					{Icon: lucide.FileCode, Label: "View YAML", Do: func() { m.openYAML("ingress", i.Namespace, i.Name) }},
					menuLine,
					{Icon: lucide.Copy, Label: "Copy name", Do: func() { m.copy(i.Name, "Ingress name copied") }},
				}, m.copyIfSet(lucide.Globe, "Copy hosts", i.Hosts, "Hosts copied"),
					m.copyIfSet(lucide.Network, "Copy endpoints", i.Endpoints, "Endpoints copied"))
			},
		}}
	v.init(m, []column[item]{
		nameCol(240, 150, func(i item) string { return i.Name }),
		col("namespace", "Namespace", 130, 90, func(i item) string { return i.Namespace }),
		col("hosts", "Hosts", 200, 120, func(i item) string { return i.Hosts }),
		col("endpoints", "Endpoints", 180, 100, func(i item) string { return i.Endpoints }),
		col("className", "Class", 120, 80, func(i item) string { return i.ClassName }),
		ageCol(90, 65, func(i item) string { return i.Age }),
	})
	v.cols.sortKey = "name"
	return v
}

// configMenu is the menu of a ConfigMap or a Secret. one is what to call it in a sentence.
func (m *mainWindow) configMenu(kind, one, namespace, name string, remove func(context, namespace, name string) error, done func()) []menuItem {
	called := strings.ToUpper(one[:1]) + one[1:]
	return []menuItem{
		{Icon: lucide.KeyRound, Label: "View data", Do: func() { m.openConfigData(kind, namespace, name) }},
		{Icon: lucide.FileCode, Label: "View YAML", Do: func() { m.openYAML(kind, namespace, name) }},
		menuLine,
		{Icon: lucide.Copy, Label: "Copy name", Do: func() { m.copy(name, called+" name copied") }},
		{Icon: lucide.Layers, Label: "Copy namespace", Do: func() { m.copy(namespace, "Namespace copied") }},
		menuLine,
		{Icon: lucide.Trash, Label: "Delete " + one, Danger: true, Disabled: m.switching, Do: func() {
			m.confirm(confirmation{title: "Delete " + one, danger: true, namespace: namespace, name: name,
				description: "This cannot be undone. Pods that use it may fail, or not start again.",
				run: func(context string, _ bool) (string, error) {
					return fmt.Sprintf("%s %q deleted", called, name), remove(context, namespace, name)
				},
				done: func() {
					done()
					m.loadCounts()
				}})
		}},
	}
}

func newConfigMaps(m *mainWindow) *listView[ipc.ConfigMapSummary] {
	type item = ipc.ConfigMapSummary
	v := &listView[item]{title: "ConfigMaps", what: "ConfigMaps", one: "ConfigMap", resource: "configmaps", history: "config-configmaps-search", fetch: m.Bridge.GetConfigMaps,
		fields: func(c item) []string { return []string{c.Name, c.Namespace} }}
	v.table = &table[item]{
		key: func(c item) string { return c.Namespace + "/" + c.Name }, name: func(c item) string { return c.Name },
		open: func(c item) { m.openConfigData("configmap", c.Namespace, c.Name) },
		menu: func(c item) []menuItem {
			return m.configMenu("configmap", "ConfigMap", c.Namespace, c.Name, m.Bridge.DeleteConfigMap, v.load)
		},
	}
	v.init(m, []column[item]{
		nameCol(280, 160, func(c item) string { return c.Name }),
		col("namespace", "Namespace", 160, 100, func(c item) string { return c.Namespace }),
		numberCol("keysCount", "Keys", 120, 80, fluidui.TextAlignEnd, func(c item) int { return c.KeysCount }),
		ageCol(100, 70, func(c item) string { return c.Age }),
	})
	v.cols.sortKey = "name"
	return v
}

func newSecrets(m *mainWindow) *listView[ipc.SecretSummary] {
	type item = ipc.SecretSummary
	v := &listView[item]{title: "Secrets", what: "secrets", one: "secret", resource: "secrets", history: "config-secrets-search", fetch: m.Bridge.GetSecrets,
		fields: func(s item) []string { return []string{s.Name, s.Namespace, s.Type} }}
	v.table = &table[item]{
		key: func(s item) string { return s.Namespace + "/" + s.Name }, name: func(s item) string { return s.Name },
		open: func(s item) { m.openConfigData("secret", s.Namespace, s.Name) },
		menu: func(s item) []menuItem {
			return m.configMenu("secret", "secret", s.Namespace, s.Name, m.Bridge.DeleteSecret, v.load)
		},
	}
	v.init(m, []column[item]{
		nameCol(260, 160, func(s item) string { return s.Name }),
		col("namespace", "Namespace", 150, 100, func(s item) string { return s.Namespace }),
		col("type", "Type", 180, 110, func(s item) string { return s.Type }),
		numberCol("keysCount", "Keys", 120, 80, fluidui.TextAlignEnd, func(s item) int { return s.KeysCount }),
		ageCol(100, 70, func(s item) string { return s.Age }),
	})
	v.cols.sortKey = "name"
	return v
}

// pair is two lists in one view, with a switch between them.
type pair struct {
	m      *mainWindow
	both   [2]resourceView
	active int
}

func newPair[A, B any](m *mainWindow, a *listView[A], b *listView[B], titleA, titleB string) resourceView {
	p := &pair{m: m, both: [2]resourceView{a, b}}
	tabs := func() fluidui.Element {
		return m.segmented("Resource type", []choice{{value: "0", label: titleA, count: a.ifKnown(len(a.items))}, {value: "1", label: titleB, count: b.ifKnown(len(b.items))}}, strconv.Itoa(p.active), func(to string) {
			if to == strconv.Itoa(p.active) {
				return
			}
			p.active = 0
			search := a.query.Get()
			if to == "1" {
				p.active = 1
			} else {
				search = b.query.Get()
			}
			// One search for both
			a.query.Set(search)
			b.query.Set(search)
			a.update()
			b.update()
			m.redraw("view")
		})
	}
	a.tabs, b.tabs = tabs, tabs
	return p
}

func (p *pair) element() fluidui.Element { return p.both[p.active].element() }
func (p *pair) lists() []any {
	return append(p.both[p.active].lists(), p.both[1-p.active].lists()...)
}
func (p *pair) load() {
	p.both[0].load()
	p.both[1].load()
}
func (p *pair) refresh() {} // like nodes, they are read again only when asked for
func (p *pair) key(key fluidui.Key, mods fluidui.Modifiers) bool {
	return p.both[p.active].key(key, mods)
}
