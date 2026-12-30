<p align="center">
  <img width="128" alt="" src="build/appicon.png" />
</p>

<h1 align="center">Kermitt</h1>

<p align="center">
  A Kubernetes desktop app for people who spend their day in pod logs.
</p>

<p align="center">
  <a href="https://github.com/teeaa/kermitt/releases/latest">Download for macOS and Windows</a>
</p>

![Kermitt showing the combined logs of three pods, with one failed checkout request highlighted across all of them](assets/combined-logs.png)

In the picture, a checkout fails. The storefront, the checkout API and the payment service each logged their part of it, and all three are in one live stream with the trace ID highlighted. Kermitt is made for that kind of work.

## Logs

### Many pods, one stream

Select pods with <kbd>Cmd</kbd> or <kbd>Ctrl</kbd> and choose **View combined logs**, or open the logs of a whole deployment. Each pod gets its own colour, and you can mute, remove or add pods while the stream runs. One tab can follow up to 25 pods.

The log of a workload also picks up its new pods as they start, so you can watch a rollout from one tab. When a container restarts or the network drops, the log goes on where it stopped, and a line shows where the container restarted.

### Filters and highlights

Hide health checks, show only errors, or colour every trace ID, latency and HTTP 5xx. Rules can be plain text or regular expressions, and there are ready-made ones for the common cases. Save a set as a preset and apply it to any other log in two clicks.

<p align="center">
  <img width="600" alt="Dialog for log highlights, with rules for trace IDs and latency" src="assets/log-highlights.png" />
</p>

### Logs in their own window

Move a log to a separate window and it keeps streaming, even after you switch to another cluster in the main window. JSON lines open into a formatted view with one click.

![Separate log window with a JSON error line opened into a formatted view](assets/log-window.png)

You can also:

- jump to a time, such as `14:32:05` or `-5m`
- read the logs from before a container restarted
- copy the visible lines, or export them as `.log`, `.json` or `.txt`

## Clusters

### You can tell when you are in production

Kermitt reads the environment from the context name. If the guess is wrong, set it yourself with the label button in the list of contexts. In production the whole top bar turns red. Before Kermitt changes anything, it checks that the cluster on the screen is still the active one. Under **Settings > Safety** you can make it ask for the name before it deletes something, scales it to 0 or uploads files in production.

![Red top bar in a production context, with the list of contexts open and pinned pods in the sidebar](assets/production-context.png)

### Pins

Pin a pod and get back to it with one click, whichever cluster and namespace you are in. Pins follow the workload and not the single pod, so they still work after a new deployment. Give each one a name, colour and emoji.

### Shells and files

Open a shell in a container in a tab next to your logs. To copy files, browse the container's file system instead of typing paths for `kubectl cp`.

**Forward port…** in the menu of a pod or service makes one of its ports available on `127.0.0.1`. The top bar shows how many forwards are open, and lists them with a button to stop each. They all stop when you switch to another cluster.

<p align="center">
  <img width="600" alt="Dialog for copying files, with a folder of the container open" src="assets/copy-files.png" />
</p>

### Everyday work

- **Workloads:** see pods, deployments, stateful sets, jobs and cron jobs. Scale or restart deployments and stateful sets, and run or suspend cron jobs.
- **Cluster:** see nodes, services, ingresses, config maps and secrets. Secret values stay hidden until you ask for them.
- **Details:** see the events, YAML, labels and limits of a pod. CPU and memory use needs [metrics-server](https://github.com/kubernetes-sigs/metrics-server) in the cluster.
- **Alerts:** get a desktop notification when a pod fails, restarts or is replaced.
- **Logins:** plugins that log in through the browser, such as AWS SSO, run one at a time and never while the computer sleeps. You won't come back to a pile of login tabs.

## Themes

Kermitt, Catppuccin Mocha, Tokyo Night, Nord, Dracula and a light mode. You can also change the contrast, the log font, its size, the height of table rows, the columns and the buttons on each pod.

![The same view in all six themes](assets/themes.png)

## Install

Download the latest version from [Releases](https://github.com/teeaa/kermitt/releases/latest):

| System | File |
| --- | --- |
| macOS (Apple silicon) | `kermitt-darwin-arm64.zip` |
| Windows (x64) | the `.exe` file |

Kermitt uses your existing kubeconfig: the files in `KUBECONFIG`, or `~/.kube/config`.

### First start on macOS

The app is not signed with an Apple developer certificate, so macOS blocks it the first time:

1. Click **Done** in the warning.
2. Open **System Settings → Privacy & Security**.
3. Scroll down to the message about Kermitt and click **Open Anyway**.

## Keyboard shortcuts

| Key | Action |
| --- | --- |
| <kbd>/</kbd> | Search the list |
| <kbd>J</kbd> <kbd>K</kbd> or <kbd>↓</kbd> <kbd>↑</kbd> | Move in the list |
| <kbd>Enter</kbd> | Open the logs of a pod |
| <kbd>I</kbd> | Open the details of a pod |
| <kbd>Space</kbd> | Select a pod for combined logs |
| <kbd>Cmd/Ctrl</kbd> + <kbd>F</kbd> | Search the logs |
| <kbd>Cmd/Ctrl</kbd> + <kbd>B</kbd> | Show or hide the sidebar |
| <kbd>Cmd/Ctrl</kbd> + <kbd>,</kbd> | Open the settings |
| <kbd>Cmd/Ctrl</kbd> + <kbd>L</kbd> | Open Kermitt's own log |

## Build from source

You need [Go](https://go.dev/doc/install) 1.27 or newer, a C compiler (on macOS, `xcode-select --install`), [Task](https://taskfile.dev) 3.53.1 or newer and the [Wails](https://wails.io/) 3 command line tool:

```bash
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.2.0
```

Run these in the root of the repository:

```bash
task dev        # run in development mode, with console logs
task build      # build for your system into bin/
task package    # build the macOS .app
task check      # run go vet, the linter and the tests
```

If Kermitt misbehaves, development mode is the easiest way to see what is wrong.

To try the logs without a real app, start some test pods that write logs. Use a cluster that is safe to experiment in:

```bash
scripts/kermitt-test-pods.sh up --context <name>
scripts/kermitt-test-pods.sh down --context <name>
```

All their names start with `kermitt-test-`. With `--with-prod`, `up` also adds a context named `kermitt-prod`, which shows how Kermitt marks production.

## License

[MIT](LICENSE)
