# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

Kermitt is a Kubernetes desktop GUI in Go: a client-go backend and a native interface drawn with FluidUI, the experimental GPU toolkit in Wails v3.2. There is no webview, HTML or JavaScript. It requires Go 1.27+, cgo on macOS and Linux, and the `wails3` CLI v3.2.0+.

## Commands

Run from the repository root unless noted.

```bash
wails3 dev                    # run in development mode, with console logs
wails3 build                  # build for the host OS into bin/
wails3 task darwin:package    # build the macOS .app bundle

go test ./...                                   # all tests
go test ./pkg/kube -run TestAuthGate -v         # matching tests in one package

wails3 task lint              # golangci-lint (.golangci.yml)
```

- CI runs the tests and the linter. The golangci-lint version is in `Taskfile.yml` and `test.yml`, so change both. CI leaves out the tests of `pkg/ui`, so run those locally. Releases don't run the tests again, so tag only commits that passed.
- `scripts/kermitt-test-pods.sh up|down|status|restart` manages log-producing test workloads in a real cluster. Pass `--context <name>`, otherwise it acts on the current kubectl context. `up --with-prod` adds a context `kermitt-prod` that Kermitt marks as production. When testing against a cluster, only touch pods whose names start with `kermitt-test-`.
- The CI job name in `.github/workflows/test.yml` is a required check in the `main` branch ruleset, so renaming it means updating the ruleset. Don't add `paths` filters there.

## Architecture

### Layers

- `main.go` / `app.go`: wiring, native menus, windows, notifications, and forwarding of OS sleep/lock/focus events to the backend.
- `pkg/ui`: the interface. It asks the backend through `ipc.KubeBridgeContract`, and `ui.Host` holds what it needs from the app around it (log windows, notifications).
- `pkg/ipc`: `KubeBridge`, the backend of the interface. It owns DTOs, caching, events and error mapping.
- `pkg/kube`: Kubernetes operations and connection management, with no knowledge of the IPC layer.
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

## Tests

- `pkg/ipc` and `pkg/kube` call `testkube.IsolateKubeconfig()` in `TestMain`, because their tests build real clients and call mutating methods. Do the same in any new package whose tests create a `ClientManager`.
- Go tests that touch window state or settings must redirect the config directory (see `isolateConfigDir` in `window_test.go`) or use `settings.NewStoreAt`.
- `pkg/ui` tests run windows without a screen. `openMain` opens one on a `fakeBridge`, and `until` runs its UI thread until a condition holds. To see and drive the real windows, run `WAILS_FLUIDUI_MCP=127.0.0.1:8765 wails3 dev`: the app then serves tools for screenshots and input at `/mcp`.
