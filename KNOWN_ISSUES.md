# Known issues and manual test guide

Kermitt was run in development mode on 1 January 2027 (commit `5269565`, macOS, Kubernetes 1.36) and used against a local cluster. This file has:

1. [The issues found](#issues)
2. [How to set up the same test](#set-up)
3. [Every test, with the expected outcome and the result](#tests)
4. [What was not tested](#not-tested)

It covers what `task check` can't: the real window, a real cluster, and the two together.

## Issues

`IS-01` to `IS-10` are fixed, and were tested in the app at commit `db2bdc6`. So are `IS-18` and `IS-19`, tested in the app on 1 January 2027, on top of commit `6f2ec43`. The fixes for `IS-13` work, but its cause is not proven. The others are open. The most important come first.

Each issue keeps its ID for good: don't renumber them or use an ID again. The next free one is `IS-20`. When one is fixed, leave it here and add a line "Fixed:" with what changed.

### Should be fixed

- **IS-01: Combined logs are not in time order.** When several pods are loaded, each pod's older lines are added in the order they arrive. With 2 pods and "Last 5m", 674 lines had 6 places where time jumped back, by up to 236 seconds. "Jump to" a time can therefore land in the wrong place: after a jump to `-1m`, 214 lines below the target were older than it. New lines looked correctly ordered as they came in. The agent tool `read_logs` does sort its lines.\
  Where: `append` in `pkg/ui/logpane.go` adds without merging, and `nearestRow` in `pkg/ui/logexport.go` expects sorted lines.\
  Fixed: The log pane sorts its lines by time when older ones arrive late.
- **IS-02: The YAML of a secret shows its values at once.** The Data tab hides them until asked, and the README says "Secret values stay hidden until you ask for them". The YAML tab shows them in base64. For a secret made with `kubectl apply` and `stringData`, it also shows them in plain text, in the `last-applied-configuration` annotation.\
  Where: `openConfigData` and `openYAML` in `pkg/ui/details.go`.\
  Fixed: The YAML tab hides the data and the annotations of a secret until you press "Show all values".
- **IS-03: Without a kubeconfig, the app says "No pods in default. Choose another namespace at the top to look elsewhere."** Nothing says that no cluster was found or where Kermitt looked. A new user sees this first.\
  Where: `message` in `pkg/ui/listview.go` has no case for a missing context.\
  Fixed: The list says that no cluster was found and which files Kermitt looked in.
- **IS-04: The sidebar shows "0" where the number is not known.** After a cluster switch, Nodes, Deployments and the rest show 0 for 1.3 to 2.9 seconds, then the right number. It also shows zeros beside "Not connected" while a cluster hangs, and without a kubeconfig.\
  Where: `switchContext` in `pkg/ui/mainwin.go` resets the counts to zero instead of `ipc.CountUnknown`.\
  Fixed: The sidebar shows no number until it is known, for pods too.

### Smaller

- **IS-05: A shell that ends with an exit code other than 0 is shown as failed.** After `exit 3` it says "The shell failed: command terminated with exit code 3", in red. Leaving a shell after a failed command does the same. "Exit code 3" would be enough.\
  Where: `pkg/kube/exec.go` passes the exit code on as an error too.\
  Fixed: It only says "Exit code 3", without an error.
- **IS-06: "Open a new shell" does not focus the terminal, and the keys go to the pod list instead.** Typing a command with an `l` in it, or pressing Enter, opens the log of the chosen pod. Click in the terminal first. "Make larger" takes the focus away in the same way. A shell in a new tab does get the focus.\
  Where: `start` in `pkg/ui/shell.go` does not set the focus, and `keyDown` in `pkg/ui/table.go` takes keys from wherever the focus is.\
  Fixed: A new shell gets the focus when it starts, and "Make larger" and "Make smaller" give it back to the terminal.
- **IS-07: "Save as preset…" does not focus the name field.** What you type goes nowhere until you click in it.\
  Where: `footer` in `pkg/ui/logfilter.go`.\
  Fixed: The name field gets the focus.
- **IS-08: The alert "A pod is replaced" comes for every new pod.** Its description is "It is deleted and its controller starts a new one", but scaling a deployment from 2 to 27 gave "25 pod alerts". New jobs cause it too.\
  Where: `update` in `pkg/ui/alerts.go`.\
  Fixed: The alert comes only when a new pod takes the place of a deleted one of the same controller.
- **IS-09: The namespaces are requested once per namespace at startup.** A cluster with 13 namespaces got 14 or 15 `GetNamespaces` calls within a second. This grows with the cluster.\
  Where: `event` in `pkg/ui/mainwin.go` calls `loadNamespaces` for every namespace event.\
  Fixed: Namespaces that are already in the list no longer cause a request, and other changes within half a second share one.
- **IS-10: The number of failing pods in the top bar can differ from the list.** It said "1 failing pod" above a list with 2. It is read again at most every 30 seconds.\
  Fixed: The number is read again every time the pod list is.
- **IS-11: The quick tools are out of view at the default window size.** At 1350 pixels wide, the pod table ends at Memory. IP, Node and the quick tools need a sideways scroll.
- **IS-12: The View menu has both "Toggle Full Screen" and "Enter Full Screen".** macOS adds the second one.
- **IS-18: Ctrl+C takes long to stop a shell command that prints a lot.** The terminal first works through the output that is waiting, and that grows for as long as the command runs. After `yes` had run for 3, 8 and 16 seconds, the shell took 7, 17 and 39 seconds to end, with a CPU core busy for most of it. Memory stays flat. Closing the tab stops it at once. This may be the 18 seconds of full CPU in IS-13.\
  Where: `listenToShells` in `pkg/ui/shell.go` makes output wait for the terminal. The rest waits in the connection to the cluster, up to about 11 MB. The terminal takes about 260 KB/s of `yes`, which prints about 4.5 MB/s: for each line, FluidUI's `ensureLineTabStops` goes through all lines it keeps.\
  Fixed: After Ctrl+C, Ctrl+Z or Ctrl+\\, Kermitt skips the output that waits and shows only the end of it, until the next Enter.\
  Tested: After `yes` had run for 3, 8 and 16 seconds, the shell took 0.9 seconds to end each time. With Ctrl+C alone, the prompt was there within a second, and the next command printed up to its last line. Not changed: a CPU core stays busy while such a command runs.
- **IS-19: The numbers above a list show "0" when they are not known.** It says "Pods 0, Running 0, Issues 0" beside "Not connected", and without a kubeconfig. IS-04 fixed this for the sidebar only.\
  Where: `titleElement` and `filterElement` in `pkg/ui/listview.go` count the rows, without asking whether they were read.\
  Fixed: The title, the filters and the tabs such as "Services" and "Ingresses" have no number until the list was read.\
  Tested: With a cluster that is off and without a kubeconfig, for pods and for services.

### Seen once, cause unknown

- **IS-13: High memory and CPU use.** After 35 minutes of heavy testing, the app had a footprint of 1.8 GB, 1.4 GB of it unlabelled memory, which is where Go keeps its heap. It also used a full CPU core for about 18 seconds with no logs open. After a restart it used about 460 MB. Opening a busy log, closing it, taking screenshots and switching clusters did not bring the problem back. To look for it, leave a log window open for an hour (test P4).\
  Fixed, cause not proven: Closed shells free their memory, shell output waits when the terminal can't keep up, and refreshes no longer pile up while the window is hidden. It is not proven that these caused the 1.8 GB.\
  Tested: After several shells with a lot of output, and `yes` in one, the live Go heap stayed at 70 to 90 MB. With 720,000 lines sent to a log window, part of them while it was minimised, it stayed under 140 MB. The footprint was 530 to 740 MB in that run, and up to 1.1 GB in a longer one with many automated screenshots. Not tested: a log window open for an hour (test P4).

### Maybe intended

- **IS-14:** The pod search stays filled in after a cluster switch, so the new list can look empty.
- **IS-15:** Switching to a context opens "All namespaces", not the namespace set for it in the kubeconfig.
- **IS-16:** Every change of a shell's height prints two more prompts in `busybox`.
- **IS-17:** An error card covers the search, refresh and column buttons until it is closed.

## Set-up

You need Docker Desktop with Kubernetes on, or another cluster where you may create a namespace. Only touch what starts with `kermitt-test-`.

**1. Create the test workloads.** They go into a namespace of their own, `kermitt-test-qa`.

<details>
<summary>The command and its manifest</summary>

```bash
kubectl --context docker-desktop apply -f - <<'EOF'
apiVersion: v1
kind: Namespace
metadata: {name: kermitt-test-qa}
---
apiVersion: apps/v1
kind: Deployment
metadata: {name: kermitt-test-web, namespace: kermitt-test-qa}
spec:
  replicas: 3
  selector: {matchLabels: {app: kermitt-test-web}}
  template:
    metadata: {labels: {app: kermitt-test-web}}
    spec:
      terminationGracePeriodSeconds: 1
      containers:
        - name: web
          image: busybox:1.36
          command: [sh, -c, 'mkdir -p /www; echo "hello from $HOSTNAME" > /www/index.html; httpd -p 8080 -h /www; i=1; while true; do case $((i%5)) in 0) echo "{\"level\":\"ERROR\",\"trace_id\":\"abc$i\",\"status\":500,\"msg\":\"payment failed\"}";; 1) echo "GET /healthz 200";; *) echo "INFO request $i trace=t$((i%3)) took $((i%90))ms";; esac; i=$((i+1)); sleep 1; done']
          ports: [{containerPort: 8080, name: http}]
---
apiVersion: v1
kind: Service
metadata: {name: kermitt-test-web, namespace: kermitt-test-qa}
spec:
  selector: {app: kermitt-test-web}
  ports: [{name: http, port: 80, targetPort: 8080}]
---
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata: {name: kermitt-test-web, namespace: kermitt-test-qa}
spec:
  rules: [{host: kermitt-test.example.test, http: {paths: [{path: /, pathType: Prefix, backend: {service: {name: kermitt-test-web, port: {number: 80}}}}]}}]
---
apiVersion: apps/v1
kind: StatefulSet
metadata: {name: kermitt-test-db, namespace: kermitt-test-qa}
spec:
  serviceName: kermitt-test-db
  replicas: 2
  selector: {matchLabels: {app: kermitt-test-db}}
  template:
    metadata: {labels: {app: kermitt-test-db}}
    spec:
      terminationGracePeriodSeconds: 1
      containers: [{name: db, image: 'busybox:1.36', command: [sh, -c, 'while true; do echo db tick; sleep 3; done']}]
---
apiVersion: batch/v1
kind: Job
metadata: {name: kermitt-test-job-ok, namespace: kermitt-test-qa}
spec:
  template: {spec: {restartPolicy: Never, containers: [{name: job, image: 'busybox:1.36', command: [sh, -c, 'echo job done']}]}}
---
apiVersion: batch/v1
kind: Job
metadata: {name: kermitt-test-job-bad, namespace: kermitt-test-qa}
spec:
  backoffLimit: 0
  template: {spec: {restartPolicy: Never, containers: [{name: job, image: 'busybox:1.36', command: [sh, -c, 'echo job failing; exit 3']}]}}
---
apiVersion: batch/v1
kind: CronJob
metadata: {name: kermitt-test-cron, namespace: kermitt-test-qa}
spec:
  schedule: "*/30 * * * *"
  jobTemplate: {spec: {template: {spec: {restartPolicy: Never, containers: [{name: cron, image: 'busybox:1.36', command: [sh, -c, 'echo cron ran']}]}}}}
---
apiVersion: v1
kind: ConfigMap
metadata: {name: kermitt-test-config, namespace: kermitt-test-qa}
data: {APP_MODE: test, config.yaml: "a: 1\nb: 2\n"}
---
apiVersion: v1
kind: Secret
metadata: {name: kermitt-test-secret, namespace: kermitt-test-qa}
stringData: {username: qa-user, token: not-a-real-secret}
---
apiVersion: v1
kind: Pod
metadata: {name: kermitt-test-crash, namespace: kermitt-test-qa}
spec:
  containers: [{name: crash, image: 'busybox:1.36', command: [sh, -c, 'echo about to crash; sleep 20; echo fatal >&2; exit 1']}]
---
apiVersion: v1
kind: Pod
metadata: {name: kermitt-test-burst, namespace: kermitt-test-qa}
spec:
  terminationGracePeriodSeconds: 1
  containers: [{name: burst, image: 'busybox:1.36', command: [sh, -c, 'i=0; while true; do n=0; while [ $n -lt 200 ]; do i=$((i+1)); n=$((n+1)); echo "burst line $i lorem ipsum dolor sit amet"; done; sleep 1; done'], resources: {limits: {cpu: 200m, memory: 32Mi}}}]
---
apiVersion: v1
kind: Pod
metadata: {name: kermitt-test-two, namespace: kermitt-test-qa}
spec:
  terminationGracePeriodSeconds: 1
  initContainers: [{name: setup, image: 'busybox:1.36', command: [sh, -c, 'echo setup done']}]
  containers:
    - {name: app, image: 'busybox:1.36', command: [sh, -c, 'i=0; while true; do i=$((i+1)); echo "{\"level\":\"info\",\"n\":$i,\"msg\":\"app says hi\",\"nested\":{\"a\":[1,2]}}"; sleep 2; done']}
    - {name: side, image: 'busybox:1.36', command: [sh, -c, 'while true; do echo "WARN side line"; echo "side error" >&2; sleep 2; done']}
EOF
```

</details>

**2. Get the other clusters.** `scripts/kermitt-test-pods.sh up --with-prod` adds the context `kermitt-prod`, which Kermitt marks as production. For the error tests, keep one context whose cluster is off (a stopped minikube works).

**3. Start Kermitt with settings of its own**, so that your real ones stay as they are. Kermitt reads its settings from `HOME`.

```bash
mkdir -p /tmp/kermitt-qa && (umask 077; kubectl config view --raw > /tmp/kermitt-qa/kubeconfig)
```

```bash
GOPATH=$(go env GOPATH) GOCACHE=$(go env GOCACHE) GOMODCACHE=$(go env GOMODCACHE) KUBECONFIG=/tmp/kermitt-qa/kubeconfig WAILS_FLUIDUI_MCP=127.0.0.1:8765 HOME=/tmp/kermitt-qa task dev
```

**4. Clean up afterwards.** The copied kubeconfig has your credentials in it, so do delete it.

```bash
kubectl --context docker-desktop delete namespace kermitt-test-qa
```

```bash
rm -r /tmp/kermitt-qa
```

### If a script or an agent drives the window

`WAILS_FLUIDUI_MCP` opens a server for screenshots and input, in development builds only.

- Table cells, log lines and terminal text are drawn, not widgets. `inspect` does not list them, so check them in a screenshot.
- Widgets have no size right after a redraw. Look again after a moment.
- Keep your hands off the mouse. Real movement gets mixed into the automated input, which made clicks miss and opened tabs that nobody asked for.
- Send the move and the click in one call.
- Open row menus with a right-click. The position of the "…" button depends on the columns.
- Copying in Kermitt replaces what is on your real clipboard. Save it first.
- The window must be visible for screenshots. A covered one stops drawing.

## Tests

"Pass" means that the outcome was seen on 1 January 2027, and changes in the cluster were checked with `kubectl`. An ID such as `IS-01` points to the issue that was found.

### A. Start and clusters

| # | Do this | Expected | Result |
|---|---|---|---|
| A1 | Start the app | Connects and lists the pods of the last namespace | Pass |
| A2 | Look at the log during startup | The namespaces are requested once or twice | Pass |
| A3 | Switch to another cluster | The new list within about 2 seconds. Log and shell tabs close | Pass |
| A4 | Watch the sidebar and the numbers above the list during A3 | No numbers until they are known | Pass |
| A5 | Switch to a production context | Red top bar and a PROD label | Pass |
| A6 | Switch to a cluster that is off | "Not connected", a readable error with details, "Try again". No numbers in the sidebar or above the list | Pass |
| A7 | Choose a working cluster while the other still hangs | It connects, without waiting for the first to fail | Pass |
| A8 | Choose a namespace by typing and Enter | The list and the numbers follow | Pass |
| A9 | Press "n failing pods" | All namespaces, filtered to Issues, with the same number | Pass |
| A10 | Press the tag beside a context and choose an environment | The label changes at once and is saved. "Auto" goes back to the guess | Pass |
| A11 | Quit and start again | Same view, cluster, namespace and settings | Pass |
| A12 | Start with a damaged `settings.json` | A message, default settings, and the old file kept as `settings.json.damaged` | Pass |
| A13 | Start without a kubeconfig | Says that no cluster was found and where it looked. No numbers in the sidebar or above the list | Pass |

### B. Lists

| # | Do this | Expected | Result |
|---|---|---|---|
| B1 | Open every view in the sidebar | Each loads without an error, and its number matches the list | Pass |
| B2 | Use the filters above the pods | Running, Issues, Pending and Completed show the right pods. An empty one offers "Show all" | Pass |
| B3 | Tick "Include completed" | Finished pods appear, and the choice is saved | Pass |
| B4 | Press `/` and type part of a name | The list narrows. No match offers "Clear search" | Pass |
| B5 | Click a column header | Sorts, with an arrow | Pass |
| B6 | Drag a column's edge, then double-click it | Resizes, then fits the longest text. Saved | Pass |
| B7 | Hide, show and reset columns | The table follows, and it is saved | Pass |
| B8 | Look at the pods at the default window size | The quick tools are in view | IS-11 |
| B9 | Press each quick tool | Logs, details and a shell open. Restart and delete ask first | Pass |
| B10 | Keyboard: `J`, `K`, `I`, `L`, Home, Space, Esc | Move, details, logs, first row, select, back | Pass |
| B11 | Cmd-click several pods | "View combined logs (n)" and "Clear selection" | Pass |
| B12 | Right-click a row in every view | A menu that fits the kind | Pass |
| B13 | CPU and memory without metrics-server | A dash, not an error or 0 | Pass |

### C. Details, config and secrets

| # | Do this | Expected | Result |
|---|---|---|---|
| C1 | Open a pod's details | Containers, Resources, Labels, Events and YAML have content | Pass |
| C2 | View the YAML of a node, service and ingress, and copy it | The full YAML, also on the clipboard | Pass |
| C3 | View the data of `kermitt-test-config` and search it | Keys and values. The search finds both | Pass |
| C4 | View the data of `kermitt-test-secret` | "Hidden", with only the sizes. Also hidden from screen readers | Pass |
| C5 | Search for a part of a hidden value | No match, as a match would give it away | Pass |
| C6 | Show one value, then all | Only what you asked for appears | Pass |
| C7 | Open the secret's YAML tab | The values are hidden until you ask | Pass |

### D. Logs

| # | Do this | Expected | Result |
|---|---|---|---|
| D1 | Open a pod's log | The last 500 lines, then new ones as they come | Pass |
| D2 | Open 2 pods together and choose "Last 5m" | All lines in time order | Pass |
| D3 | Click a pod's chip | Its lines hide and come back | Pass |
| D4 | Add a pod, then remove it | Its chip and lines come and go | Pass |
| D5 | View the logs of a deployment with 27 pods | 25 are followed, and the tab says "25 of 27 pods" | Pass |
| D6 | Restart the rollout while its log is open | The new pods join. The old ones say "terminated" | Pass |
| D7 | Choose another container of `kermitt-test-two` | app, side and setup can be chosen, and the log changes | Pass |
| D8 | View previous logs of `kermitt-test-crash` | "about to crash" and "fatal". Right after a restart, Kubernetes may answer "unable to retrieve container logs" | Pass |
| D9 | Follow `kermitt-test-crash` through a restart | "Reconnecting…", then the new lines | Pass |
| D10 | Search with Cmd+F or Ctrl+F; Enter and Shift+Enter | A count. Next and previous match. Esc closes | Pass |
| D11 | Jump to `-1m`, `-1m30s` and a clock time in UTC | Goes to the nearest line | Pass |
| D12 | Jump to `nonsense` and `25:99:00` | "Could not parse timestamp" | Pass |
| D13 | Add filters: hide, show only, regular expression | The lines and the count follow. An invalid expression is refused with a reason | Pass |
| D14 | Add a highlight | The text is coloured | Pass |
| D15 | Save a preset and type its name right away | The name field has the focus | Pass |
| D16 | Use that preset in another log, then delete it | Applied, then gone | Pass |
| D17 | Press `{}` beside a JSON line | It unfolds with indentation | Pass |
| D18 | Select text by dragging, then Cmd+C | Exactly that text is copied | Pass |
| D19 | Turn on and off timestamps, wrap lines and pod names | The lines follow. The first two are saved | Pass |
| D20 | Copy all lines; clear the log | A message with the count. After clearing, only new lines | Pass |
| D21 | Export as `.json` | A save dialog with a name ready. One record per line, with time, pod, container and level | Pass |
| D22 | Rename a tab by double-click | The new name stays | Pass |
| D23 | Drag the edge of the drawer, and use "Make larger" | The height follows and is saved | Pass |
| D24 | Open a log in its own window, then switch cluster | It keeps streaming. Changing its time range says that its logs are in the other context | Pass |
| D25 | Follow `kermitt-test-burst` (200 lines a second) | The window stays quick. About 10 to 20% of a CPU core | Pass |

### E. Shell and files

| # | Do this | Expected | Result |
|---|---|---|---|
| E1 | Open a shell and type | The focus is in the terminal. Commands run, and Ctrl+C stops them | Pass |
| E2 | Run `stty size`, press "Make larger", and run it again | More rows the second time, and the earlier output is still there | Pass |
| E3 | Type `exit 3` | Says that it ended, with exit code 3 | Pass |
| E4 | Press "Open a new shell" and type | The new shell gets the text | Pass |
| E5 | Ctrl+D; Shift+F6 | Ends the shell; moves the focus to the tabs | Pass |
| E6 | Download `/etc/hostname` from `kermitt-test-burst` | The same content here | Pass |
| E7 | Upload a folder with a subfolder and a link, and download it again | The same files both times. Says "1 link skipped" | Pass |
| E8 | Download a file that does not exist | An error with the reason, and no empty file left here | Pass |
| E9 | Save to a folder where you may not write | An error with the reason | Pass |
| E10 | Browse the files in the container | Folders, sizes and dates. The path follows | Pass |
| E11 | Run `yes` for 15 seconds and press Ctrl+C | The prompt is back within about a second | Pass |

### F. Port forwards

| # | Do this | Expected | Result |
|---|---|---|---|
| F1 | Forward a port of a `kermitt-test-web` pod | 8080 is filled in. `curl` gives "hello from" and the pod's name | Pass |
| F2 | Forward port 80 of the service, with no local port | A free port is chosen, and `curl` works | Pass |
| F3 | Use a local port that is taken | "Another program may be using it. Choose another port." | Pass |
| F4 | Type port `99999` | "A port is a number from 1 to 65535." | Pass |
| F5 | Open the list in the top bar; copy and stop | The address is copied. The stopped port refuses connections | Pass |
| F6 | Switch cluster | All forwards stop | Pass |

### G. Changes in the cluster

Every one of these asks first, except scaling outside production.

| # | Do this | Expected | Result |
|---|---|---|---|
| G1 | Restart a pod that has a controller | It is replaced. Cancel has the focus at first | Pass |
| G2 | Restart `kermitt-test-burst`, which has none | Refused with the reason, and the pod stays | Pass |
| G3 | Delete a pod; delete one with "Force delete" | Gone; a StatefulSet makes a new one | Pass |
| G4 | Cancel a delete | Nothing changes | Pass |
| G5 | Scale a deployment and a StatefulSet | The number changes, and the list follows within seconds | Pass |
| G6 | Type `abc` in the scale field | The button can't be pressed | Pass |
| G7 | Scale to 0 outside production | A warning in the dialog, and no second question | Pass |
| G8 | Restart the rollout of a deployment and a StatefulSet | New pods | Pass |
| G9 | Rerun a job; run a CronJob now | A new job with a name of its own | Pass |
| G10 | Suspend and resume a CronJob | The Status column says "Suspended", and the menu offers the other one | Pass |
| G11 | Delete a deployment, StatefulSet, job, CronJob, ConfigMap and secret | Gone, and their pods too | Pass |

### H. Production safety

Mark `docker-desktop` as Production (A10) and turn on "Type the name…" in Settings > Safety. Set both back afterwards.

| # | Do this | Expected | Result |
|---|---|---|---|
| H1 | Delete a pod | The button can't be pressed until you type the exact name | Pass |
| H2 | Scale to 0 | A second question, where you type the name | Pass |
| H3 | Upload a file | A question with both paths, where you type the name | Pass |
| H4 | Restart a pod | A normal question, without typing | Pass |

### I. Pins

| # | Do this | Expected | Result |
|---|---|---|---|
| I1 | Pin a pod from its menu | A pin for its workload, in the sidebar. The menu now says "Unpin" | Pass |
| I2 | Make a pin with a name, emoji, colour and pod name | One pin, saved | Pass |
| I3 | Edit and delete a pin | Changed, then gone | Pass |
| I4 | Click a pin while another cluster is active | Switches to its cluster and namespace, and filters the pods | Pass |

### J. Settings

| # | Do this | Expected | Result |
|---|---|---|---|
| J1 | Cmd+, and Esc | Opens and closes | Pass |
| J2 | Choose each of the 5 dark themes | Changes at once, and is saved | Pass |
| J3 | Light; Same as system | The whole window follows, the log too | Pass for Light. "Same as system" is saved, but the system's theme was not changed |
| J4 | Drag "Extra contrast" | Darker background, clearer lines. Saved | Pass |
| J5 | Row height: Compact | Lower rows | Pass |
| J6 | Log font, text size, "Reset font" | The size changes open logs. The font applies to new windows, and it says so | Pass |
| J7 | Quick tools: turn off, move, reset | Saved. The last one can't be turned off | Pass |
| J8 | Turn alerts off | The other options can't be changed | Pass |
| J9 | "Send a test alert" | The button says "Test alert sent", and a notification appears | Button: pass. Notification: look yourself |
| J10 | Let a pod crash | One alert, "Pod failed" | Pass, in the log |
| J11 | Scale a deployment up | No alert that says pods were replaced | Pass |

### K. AI agents

The server uses `127.0.0.1:27650`, so quit any other Kermitt first.

| # | Do this | Expected | Result |
|---|---|---|---|
| K1 | Connect before it is turned on | Refused | Pass |
| K2 | Turn it on; connect with no token, a wrong one and the right one | 401, 401, 200. Only on `127.0.0.1` | Pass |
| K3 | Connect as a web page (an `Origin` header) | 403 | Pass |
| K4 | Look for the token in the app's log and window | In neither | Pass |
| K5 | "New token" | The old one gets 401 at once | Pass |
| K6 | Use all 6 tools | They answer, and the log opens, filters and highlights in the window | Pass |
| K7 | Ask `find_resources` for secrets | Refused | Pass |
| K8 | Type in a shell, then call `what_am_i_looking_at` | The text of the shell is not in the answer | Pass |
| K9 | Open a log in another cluster | Kermitt asks. "No" and Esc keep the cluster, "Switch cluster" opens the log | Pass |
| K10 | Call a tool through `kermitt mcp` | The same answer, and only JSON on stdout | Pass |
| K11 | The same with agents turned off | A message that says where to allow it | Pass |

### L. Window and menus

| # | Do this | Expected | Result |
|---|---|---|---|
| L1 | Ctrl+B | The sidebar hides and comes back. Saved | Pass |
| L2 | View > Zoom In, Zoom Out, Actual Size | 5% at a time, from 80% to 130% | Pass; the limits not tried |
| L3 | Look at the View menu | One item for full screen | IS-12 |
| L4 | Kermitt > About | Name, version and a link | Pass |
| L5 | Window > Show Application Log; search, copy, clear | The log of Kermitt itself. Copies only the lines found | Pass |
| L6 | Tab through the window | The focus moves through every control, in order | Pass for the list and sidebar |

### P. Speed and memory

Measured in a development build. Watch for large changes rather than these exact numbers.

| # | Do this | Expected | Result |
|---|---|---|---|
| P1 | Leave the app alone after starting | Under 10% CPU, about 450 to 480 MB | Pass |
| P2 | Follow `kermitt-test-burst` for 45 seconds | 10 to 13% CPU, under 600 MB | Pass |
| P3 | Close that log | Back to where it started within half a minute | Pass |
| P4 | Leave a log window open for an hour while you use the app | No steady growth, and a quiet CPU when idle | Not run as such; see IS-13 |

To measure on macOS, use `footprint <pid>` and `ps -o time= -p <pid>`.

## Not tested

These need something that was not available, or would have disturbed the person at the computer.

| What | How | Expected |
|---|---|---|
| Sleep and sign-in | Use an EKS or SSO cluster with an expired session. Sleep or lock the Mac, and wake it | One browser tab at most. No new attempt while asleep or in the background. The lists refresh after you sign in |
| A user with few rights | Use an account that can only read one namespace | The pods of that namespace load. What is forbidden says so, and has no number in the sidebar |
| CPU and memory | Install metrics-server | Real numbers in the list and in Resources |
| Notifications, sound, "Bring Kermitt to the front" | J9 with each one on | You see, hear and get it. Sounds only come when a container with an open log goes away |
| Full screen | Ctrl+Cmd+F | In and out, also with a log window open |
| Export as `.log` and `.txt`, and the native file pickers in "Copy files" | D21, E6 and E7 with "Choose…" | The file or path you chose |
| A cluster with thousands of pods | Any large cluster | Lists scroll smoothly, and the startup stays quick |
| `kermitt mcp` while Kermitt is closed | Call a tool | Kermitt opens and answers |
| Packaged app, Windows | `task package`; a Windows build | The same as here |
