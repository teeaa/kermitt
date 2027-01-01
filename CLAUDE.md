# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

Kermitt is a Kubernetes desktop GUI in Go: a client-go backend and a native interface drawn with FluidUI, the experimental GPU toolkit in Wails v3.2. There is no webview, HTML or JavaScript. It requires Go 1.27+, cgo on macOS and Linux, and the `wails3` CLI v3.2.0+.

## Commands

Run everything through the `Taskfile`, from the repository root. Do not call `go`, `golangci-lint` or `wails3` directly; if a command is missing, add a task. Extra arguments go after `--`.

```bash
task dev                      # run in development mode, with console logs
task build                    # build for the host OS into bin/
task package                  # build the macOS .app bundle

task check                    # tidy, vet, lint and test; stops at the first that fails
task test                     # all tests
task test -- -run TestAuthGate -v
task test:benchmark           # compare benchmarks: last commit against the working tree (BASE=main for another commit)
task test:backend             # without the tests of pkg/ui, as CI does

task lint                     # golangci-lint (.golangci.yml)
```

- CI runs the linter (`lint.yml`, called by `test.yml`) and then the tests. The golangci-lint version comes from wails-shared. CI leaves out the tests of `pkg/ui`, so run those locally. Releases are built locally with `task release`, which runs `task check` on the tagged commit first, so run `task check` before you tag.
- `scripts/kermitt-test-pods.sh up|down|status|restart` manages log-producing test workloads in a real cluster. Pass `--context <name>`, otherwise it acts on the current kubectl context. `up --with-prod` adds a context `kermitt-prod` that Kermitt marks as production. When testing against a cluster, only touch pods whose names start with `kermitt-test-`.
- The `main` branch ruleset must require the checks "Lint / golangci-lint" and "Backend tests", so renaming a CI job means updating the ruleset. Both are needed: a failed lint skips the tests, and GitHub counts a skipped check as passed. Don't add `paths` filters there.

## Shared code

Building, testing and releasing come from wails-shared, and so do the Go packages `files`, `dialogs`, `menus`, `about`, `draw` and `uitest`. Before you change any of them, or add something another Wails app could use, read https://raw.githubusercontent.com/teeaa/wails-shared/v0.0.1/README.md

- **Ask the user before you replace or change shared code.** Without their approval of that specific change, do not override, copy or reimplement a task, workflow or Go package of wails-shared in this repository, and do not edit wails-shared itself. If the shared version does not fit, stop and say what is missing and whether you would solve it there or only here.
- Run everything through `task`; `task --list` shows the commands. Do not use `wails3 build`, `wails3 package` or `wails3 task`.
- `Taskfile.yml` has only what this app needs for itself. Do not copy shared tasks into it.
- Never run `task release`, `task release:mac` or `task release:win`. They publish the app.
- Do not change the version of wails-shared unless asked.

## Architecture

### Layers

- `main.go` / `app.go`: wiring, native menus, windows, notifications, and forwarding of OS sleep/lock/focus events to the backend.
- `pkg/ui`: the interface. It asks the backend through `ipc.KubeBridgeContract`, and `ui.Host` holds what it needs from the app around it (log windows, notifications).
- `pkg/ipc`: `KubeBridge`, the backend of the interface. It owns DTOs, caching, events and error mapping.
- `pkg/kube`: Kubernetes operations and connection management, with no knowledge of the IPC layer.
- `pkg/agent`: the MCP server for AI agents, on `ipc.KubeBridgeContract` and the methods of `ui.App` in `pkg/ui/agent.go`.
- `pkg/settings` (persisted `settings.json`) and `pkg/logger` (slog plus the ring buffer behind the in-app log viewer).

### Adding or changing a backend call

1. Declare the method and its DTOs in `pkg/ipc/contracts.go` (`KubeBridgeContract`) and implement it on `KubeBridge`. Don't take a `context.Context` parameter; use `b.getContext()`. Return `AppError`s so the UI can tell failures such as RBAC denials apart (`resourceError` maps Kubernetes API errors).
2. Add it to `fakeBridge` in `pkg/ui/fake_test.go`.
3. Call it from the interface through `async`, never on the UI thread.

Events are constants in `contracts.go`. `KubeBridge` emits them to `ui.App.Emit`, which sends log lines to the pane of their stream and everything else to every window's `event` function. Payloads are the Go values themselves, so a type assertion that doesn't match fails silently: keep both sides on the same type.

### Startup and data freshness

`GetInitialState` returns only the active context, namespace and pods, for a fast first paint. It then triggers a one-time background warm-up (`Bootstrapper` in `pkg/ipc/bootstrap.go`) that loads contexts, namespaces and the other workloads, and starts informers only after those lists finish.

Informers watch only pods and namespaces. Without the right to watch all pods, they watch those of the namespace on screen. They emit `k8s:resource:changed` and a debounced `k8s:cluster:refresh` with the payload `"watch"`, for which `mainWindow.clusterChanged` re-reads at most every 30 seconds what the watch does not deliver itself; the other workload views re-list on that refresh after `workloadRefresh`. That delay is deliberately longer than the backend's `workloadCacheTTL`, so change the two together.

Results written to `WorkloadCache` must not outlive a context switch or mutation: capture `Generation()` before querying and store through `IfCurrent`. Workload mutations (scale, restart, delete, suspend) go through `mutateWorkload`, which invalidates the cache. Every cluster mutation takes the context name the UI is showing as its first argument and gets its client from `clientsetForMutation`, which refuses if another context is active. Shells and file copies do the same through `execClientFor`.

Switching context stops exec sessions but intentionally leaves log streams running, because pop-out log windows must keep streaming. The namespace value `"all"` means all namespaces and is translated to `metav1.NamespaceAll` before calling Kubernetes.

### Authentication gate

Exec credential plugins (AWS SSO/EKS, for example) can open browser tabs, so `AuthGate` (`pkg/kube/auth_gate.go`) and `GuardedExecAuthenticator` (`exec_auth.go`) allow one attempt at a time and block retries while the machine is asleep or the app is unfocused after an unfinished attempt. The gate also pauses and resumes the informers. Always get clients from `ClientManager`, since building one from the kubeconfig yourself bypasses the gate. Use `GetStreamingClientset()` for long-lived operations (logs, exec, file copy); the normal clientset has a request timeout.

### Interface (`pkg/ui`)

- FluidUI's reference is its source: `go doc github.com/wailsapp/wails/v3/pkg/fluidui`. It is experimental, so expect changes when upgrading Wails.
- Each window is a `win` with its own state. Everything in it belongs to the UI thread: other goroutines use `w.post`, and backend calls go through `async`.
- Nothing redraws by itself. A `region` is a part of the window with a function that builds it; after changing state, call `redraw` with the IDs of the regions that show it. A redraw replaces the region's elements, so state that must survive it belongs in a struct, not in an element.
- Open dialogs and popovers with `win.open` and `win.openPopover`, which take care of focus, nesting and redraws of the control that opened them.
- `mainWindow` holds cluster, namespace and pod state; each view loads its own list. Preferences go through `prefs` into `settings.json`, under the keys of the earlier web version, so old settings keep working.
- The log drawer and the pop-out log windows share `logPane` (streams, search, filters, toolbar) and `logText` (drawing and selection), so change those rather than one of the two.
- `logRouter` keeps log events that arrive while a stream is still starting, so the first lines aren't lost. Get log lines through it.
- Long lists and logs draw only the visible rows.
- Use `text` and `clipped` for text: the interface font would draw the x in `api-2x9k` as ×.

### MCP server for agents (`pkg/agent`)

- It listens on `127.0.0.1` only, with a token, and is off until the user turns it on in the settings. The token never goes to a log or the screen.
- Tools read and navigate. Don't add one that changes a cluster, runs something in a container, or returns the values of Secrets, the contents of dialogs or the output of shells, without asking the user first.
- Agents run `kermitt mcp` (`stdio.go`). It has the same list of tools, passes calls on to the server in the app, and opens the app on the first call. It runs beside the app, so it must not write settings, and nothing may write to its stdout.
- `mainWindow.start` starts the server after the first load, so that an agent that opened the app finds something to see.
- An agent can't switch clusters by itself: `App.UseContext` asks the user.
- `App` methods for agents run on other goroutines and reach a window through `ask`, which waits for its UI thread.
- A log pane with a time (`logPane.at`) is read once with `GetLogWindow` and follows nothing.

## Tests

- **After every change you make to the code or its dependencies, run `task test:benchmark`** once the tests pass, and report the result. It takes over a minute; run nothing else meanwhile, as that skews the times. A `~` means no measurable difference. If something is more than 5% slower or allocates more, run it again. If it still is, fix it, or tell the user what got slower and why before you call the work done.
- Changes to code that runs for every log line, for every pod or on every key press need a benchmark (`Benchmark…` in a `_test.go` file). `task test:benchmark` finds new ones by itself.
- `pkg/ipc` and `pkg/kube` call `testkube.IsolateKubeconfig()` in `TestMain`, because their tests build real clients and call mutating methods. Do the same in any new package whose tests create a `ClientManager`.
- Go tests that touch window state or settings must redirect the config directory (see `isolateConfigDir` in `window_test.go`) or use `settings.NewStoreAt`.
- `pkg/ui` tests run windows without a screen. `openMain` opens one on a `fakeBridge`, and `until` runs its UI thread until a condition holds. To see and drive the real windows, run `WAILS_FLUIDUI_MCP=127.0.0.1:8765 task dev`: the app then serves tools for screenshots and input at `/mcp`.
