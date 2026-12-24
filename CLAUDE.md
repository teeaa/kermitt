# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

Kermitt is a Kubernetes desktop GUI: a Go backend (client-go) and a React/TypeScript frontend in a Wails v3 webview. It requires Go 1.27+ and the `wails3` CLI v3.1.0+; CI uses Node 24.

## Commands

Run from the repository root unless noted.

```bash
wails3 dev                    # run in development mode, with console logs
wails3 build                  # build for the host OS into bin/
wails3 task darwin:package    # build the macOS .app bundle

go test ./...                                   # all backend tests
go test ./pkg/kube -run TestAuthGate -v         # matching tests in one package

wails3 generate bindings -clean=true -ts -i     # regenerate frontend/bindings
```

```bash
wails3 task lint              # backend and frontend linters
wails3 task lint:be           # golangci-lint only (.golangci.yml)
wails3 task lint:fe           # oxlint only (frontend/.oxlintrc.json)
```

In `frontend/`:

```bash
npm test                                        # all frontend tests (vitest)
npx vitest run src/utils/logParser.test.ts      # one file (add -t "name" for one test)
npm run build                                   # type check (tsc) and production build
```

- CI runs `go test ./...`, `npm run build`, `npm test` and both linters. The golangci-lint version is in `Taskfile.yml` and `test.yml`, so change both.
- `main.go` embeds `frontend/dist`, which is gitignored. In a fresh checkout the root package won't compile until that directory contains a file: run a frontend build, or `mkdir -p frontend/dist && touch frontend/dist/index.html`.
- `scripts/kermitt-test-pods.sh up|down|status|restart` manages log-producing test workloads in a real cluster. Pass `--context <name>`, otherwise it acts on the current kubectl context.
- The CI job names in `.github/workflows/test.yml` are required checks in the `main` branch ruleset, so renaming one means updating the ruleset. Don't add `paths` filters there.

## Architecture

### Layers

- `main.go` / `app.go`: wiring, native menus, windows, notifications, and forwarding of OS sleep/lock/focus events to the backend.
- `pkg/ipc`: `KubeBridge`, the Wails service the frontend calls. It owns DTOs, caching, events and error mapping.
- `pkg/kube`: Kubernetes operations and connection management, with no knowledge of the IPC layer.
- `pkg/settings` (persisted `settings.json`) and `pkg/logger` (slog plus the ring buffer behind the in-app log viewer).
- `frontend/src/services/kubeApi.ts`: the frontend's wrapper around backend calls and `k8s:*` events. Components and hooks go through it for cluster operations; a few import `App` methods (windows, notifications, version) directly from the bindings.

### Adding or changing a backend call

1. Declare the method and its DTOs in `pkg/ipc/contracts.go` (`KubeBridgeContract`) and implement it on `KubeBridge`. Don't take a `context.Context` parameter; use `b.getContext()`. Return `AppError`s so the UI can tell failures such as RBAC denials apart (`resourceError` maps Kubernetes API errors).
2. Regenerate the bindings. `frontend/bindings/` is generated but committed; never edit it by hand. Every exported method on a registered service is exposed to the frontend unless marked `//wails:ignore`.
3. For a new DTO, add it to the `ipc` namespace in `frontend/wailsjs/go/models.ts`. Despite its name, `frontend/wailsjs/` is a hand-maintained shim that gives the v3 bindings and runtime a Wails v2-style API, and most frontend code imports it rather than the bindings.
4. Wrap the call in `kubeApi.ts`.

Event names are constants in `contracts.go` and string literals in the frontend, so keep them in sync.

### Startup and data freshness

`GetInitialState` returns only the active context, namespace and pods, for a fast first paint. It then triggers a one-time background warm-up (`Bootstrapper` in `pkg/ipc/bootstrap.go`) that loads contexts, namespaces and the other workloads, and starts informers only after those lists finish.

Informers watch only pods and namespaces. Without the right to watch all pods, they watch those of the namespace on screen. They emit `k8s:resource:changed` and a debounced `k8s:cluster:refresh` with the payload `"watch"`, for which `useClusterRefresh` re-reads at most every 30 seconds what the watch does not deliver itself; other workload views re-list on that refresh through `useWorkloadRefresh`. Its delay is deliberately longer than the backend's `workloadCacheTTL`, so change the two together.

Results written to `WorkloadCache` must not outlive a context switch or mutation: capture `Generation()` before querying and store through `IfCurrent`. Workload mutations (scale, restart, delete, suspend) go through `mutateWorkload`, which invalidates the cache. Every cluster mutation takes the context name the UI is showing as its first argument and gets its client from `clientsetForMutation`, which refuses if another context is active. Shells and file copies do the same through `execClientFor`.

Switching context stops exec sessions but intentionally leaves log streams running, because pop-out log windows must keep streaming. The namespace value `"all"` means all namespaces and is translated to `metav1.NamespaceAll` before calling Kubernetes.

### Authentication gate

Exec credential plugins (AWS SSO/EKS, for example) can open browser tabs, so `AuthGate` (`pkg/kube/auth_gate.go`) and `GuardedExecAuthenticator` (`exec_auth.go`) allow one attempt at a time and block retries while the machine is asleep or the app is unfocused after an unfinished attempt. The gate also pauses and resumes the informers. Always get clients from `ClientManager`, since building one from the kubeconfig yourself bypasses the gate. Use `GetStreamingClientset()` for long-lived operations (logs, exec, file copy); the normal clientset has a request timeout.

### Frontend

- Cluster, namespace and pod state lives in `App.tsx` and is passed down as props; the workload views load their own lists. There is no state library.
- Preferences are plain `localStorage` writes. `utils/persistentStorage.ts` patches `localStorage` to mirror keys starting with `kermitt:` or `kermitt_` into the backend's `settings.json`, and restores them before React mounts. A key without one of those prefixes won't be persisted there.
- Pop-out log windows load the same bundle with `?window=log&...` (built by `logWindowURL` in `app.go`); `App.tsx` renders `DedicatedLogWindow` for them. It shares search, filters and line drawing with `LogDrawer` through `useLogView`, `LogOutput` and `LogControls`, so change those rather than one of the two. Each window has its own JavaScript state.
- Long lists (pods, log lines) draw only the visible rows through `useVirtualRows`; keep `data-row-index` on every row.
- `kubeApi.ts` buffers log events that arrive while a stream is still starting, so the first lines aren't lost. Subscribe through it rather than listening to `k8s:log:*` directly.

## Tests

- `pkg/ipc` and `pkg/kube` call `testkube.IsolateKubeconfig()` in `TestMain`, because their tests build real clients and call mutating methods. Do the same in any new package whose tests create a `ClientManager`.
- Go tests that touch window state or settings must redirect the config directory (see `isolateConfigDir` in `window_test.go`) or use `settings.NewStoreAt`.
- Vitest pins `TZ` to `America/New_York`.
