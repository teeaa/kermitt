#!/usr/bin/env bash
set -euo pipefail

# Manages a set of lightweight Kubernetes namespaces and log-producing pods
# for testing Kermitt locally (multi-namespace logs, JSON/plain logs,
# multi-container pods, pop-out log windows, and pod restart/recreate alerts).

NAMESPACES=("kermitt-dev" "kermitt-staging" "kermitt-ops")
LABEL_SELECTOR="app.kubernetes.io/part-of=kermitt-test"
IMAGE="busybox:1.36"

KUBE_CONTEXT=""
WITH_FLAKY=false
ACTION=""

usage() {
  cat <<EOF
Usage: $(basename "$0") <up|down|status|restart> [options]

Commands:
  up        Create test namespaces and deploy log-producing workloads
  down      Delete all test namespaces and workloads created by this script
  status    Show current status of test namespaces and pods
  restart   Rollout-restart api-server in kermitt-dev (useful for testing recreate alerts)

Options:
  -c, --context <name>  Target a specific kubectl context
      --with-flaky      Also deploy a pod in kermitt-staging that exits every 45s
                        to test pod restart/CrashLoopBackOff alerts and focus
  -h, --help            Show this help message

Examples:
  $(basename "$0") up
  $(basename "$0") up --with-flaky --context docker-desktop
  $(basename "$0") restart
  $(basename "$0") down
EOF
}

if [[ $# -eq 0 ]]; then
  usage
  exit 1
fi

while [[ $# -gt 0 ]]; do
  case "$1" in
    up|down|status|restart)
      if [[ -n "$ACTION" ]]; then
        echo "Error: multiple commands specified ('$ACTION' and '$1')." >&2
        exit 1
      fi
      ACTION="$1"
      shift
      ;;
    -c|--context)
      if [[ $# -lt 2 ]]; then
        echo "Error: $1 requires a context name." >&2
        exit 1
      fi
      KUBE_CONTEXT="$2"
      shift 2
      ;;
    --with-flaky)
      WITH_FLAKY=true
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "Error: unknown argument '$1'." >&2
      usage
      exit 1
      ;;
  esac
done

if [[ -z "$ACTION" ]]; then
  echo "Error: missing command (up|down|status|restart)." >&2
  usage
  exit 1
fi

if ! command -v kubectl >/dev/null 2>&1; then
  echo "Error: kubectl is not installed or not in PATH." >&2
  exit 1
fi

KUBECTL=(kubectl)
if [[ -n "$KUBE_CONTEXT" ]]; then
  KUBECTL+=(--context "$KUBE_CONTEXT")
fi

active_context() {
  if [[ -n "$KUBE_CONTEXT" ]]; then
    echo "$KUBE_CONTEXT"
  else
    kubectl config current-context 2>/dev/null || echo "<unknown>"
  fi
}

bring_up() {
  echo "Deploying Kermitt test workloads to context '$(active_context)'..."

  "${KUBECTL[@]}" apply -f - <<EOF
---
apiVersion: v1
kind: Namespace
metadata:
  name: kermitt-dev
  labels:
    app.kubernetes.io/part-of: kermitt-test
---
apiVersion: v1
kind: Namespace
metadata:
  name: kermitt-staging
  labels:
    app.kubernetes.io/part-of: kermitt-test
---
apiVersion: v1
kind: Namespace
metadata:
  name: kermitt-ops
  labels:
    app.kubernetes.io/part-of: kermitt-test
---
# 1. Structured JSON logger (2 replicas) for testing JSON formatting, search,
#    combined logs, and pop-out windows across namespace/context switches.
apiVersion: apps/v1
kind: Deployment
metadata:
  name: api-server
  namespace: kermitt-dev
  labels:
    app: api-server
    app.kubernetes.io/part-of: kermitt-test
spec:
  replicas: 2
  selector:
    matchLabels:
      app: api-server
  template:
    metadata:
      labels:
        app: api-server
        app.kubernetes.io/part-of: kermitt-test
    spec:
      containers:
        - name: api
          image: ${IMAGE}
          command:
            - sh
            - -c
            - |
              i=1
              while true; do
                ts=\$(date -u +"%Y-%m-%dT%H:%M:%SZ")
                mod=\$((i % 7))
                if [ "\$mod" -eq 0 ]; then
                  echo "{\"timestamp\":\"\${ts}\",\"level\":\"ERROR\",\"service\":\"api-server\",\"pod\":\"\${HOSTNAME}\",\"req_id\":\${i},\"status\":500,\"msg\":\"upstream timeout while querying inventory\"}" >&2
                elif [ "\$mod" -eq 3 ]; then
                  echo "{\"timestamp\":\"\${ts}\",\"level\":\"WARN\",\"service\":\"api-server\",\"pod\":\"\${HOSTNAME}\",\"req_id\":\${i},\"status\":429,\"msg\":\"rate limit threshold approaching\"}"
                else
                  echo "{\"timestamp\":\"\${ts}\",\"level\":\"INFO\",\"service\":\"api-server\",\"pod\":\"\${HOSTNAME}\",\"req_id\":\${i},\"status\":200,\"latency_ms\":\$((10 + (i * 13) % 90)),\"msg\":\"handled GET /api/v1/workloads\"}"
                fi
                i=\$((i + 1))
                sleep 2
              done
          resources:
            requests:
              cpu: 10m
              memory: 16Mi
            limits:
              cpu: 50m
              memory: 32Mi
---
# 2. Multi-container pod for testing container switching in the log viewer.
apiVersion: v1
kind: Pod
metadata:
  name: multi-container-app
  namespace: kermitt-dev
  labels:
    app: multi-container-app
    app.kubernetes.io/part-of: kermitt-test
spec:
  containers:
    - name: app
      image: ${IMAGE}
      command:
        - sh
        - -c
        - |
          i=1
          while true; do
            echo "[app] processed job #\${i} in kermitt-dev"
            i=\$((i + 1))
            sleep 2
          done
      resources:
        requests:
          cpu: 10m
          memory: 16Mi
        limits:
          cpu: 50m
          memory: 32Mi
    - name: sidecar-proxy
      image: ${IMAGE}
      command:
        - sh
        - -c
        - |
          i=1
          while true; do
            echo "[sidecar-proxy] forwarded request #\${i} -> 127.0.0.1:8080 (200 OK)"
            i=\$((i + 1))
            sleep 3
          done
      resources:
        requests:
          cpu: 10m
          memory: 16Mi
        limits:
          cpu: 50m
          memory: 32Mi
---
# 3. High-frequency plain-text worker stream in kermitt-staging.
apiVersion: apps/v1
kind: Deployment
metadata:
  name: worker-stream
  namespace: kermitt-staging
  labels:
    app: worker-stream
    app.kubernetes.io/part-of: kermitt-test
spec:
  replicas: 1
  selector:
    matchLabels:
      app: worker-stream
  template:
    metadata:
      labels:
        app: worker-stream
        app.kubernetes.io/part-of: kermitt-test
    spec:
      containers:
        - name: worker
          image: ${IMAGE}
          command:
            - sh
            - -c
            - |
              i=1
              while true; do
                case \$((i % 5)) in
                  0) echo "ERROR [worker-stream] failed to process batch #\${i}: transient lock contention" >&2 ;;
                  2) echo "WARN  [worker-stream] queue depth elevated (depth=\$((i % 40)))" ;;
                  4) echo "DEBUG [worker-stream] checkpoint saved for offset=\${i}" ;;
                  *) echo "INFO  [worker-stream] completed task #\${i} from staging-queue" ;;
                esac
                i=\$((i + 1))
                sleep 1
              done
          resources:
            requests:
              cpu: 10m
              memory: 16Mi
            limits:
              cpu: 50m
              memory: 32Mi
---
# 4. Ops heartbeat & health logger in kermitt-ops.
apiVersion: apps/v1
kind: Deployment
metadata:
  name: metrics-collector
  namespace: kermitt-ops
  labels:
    app: metrics-collector
    app.kubernetes.io/part-of: kermitt-test
spec:
  replicas: 1
  selector:
    matchLabels:
      app: metrics-collector
  template:
    metadata:
      labels:
        app: metrics-collector
        app.kubernetes.io/part-of: kermitt-test
    spec:
      containers:
        - name: collector
          image: ${IMAGE}
          command:
            - sh
            - -c
            - |
              i=1
              while true; do
                echo "INFO  [metrics-collector] scrape #\${i} complete: 3 namespaces, cpu_load=0.\$((10 + (i * 7) % 85))"
                if [ \$((i % 6)) -eq 0 ]; then
                  echo "WARN  [metrics-collector] scrape #\${i} latency spike detected (420ms)" >&2
                fi
                i=\$((i + 1))
                sleep 3
              done
          resources:
            requests:
              cpu: 10m
              memory: 16Mi
            limits:
              cpu: 50m
              memory: 32Mi
EOF

  if [[ "$WITH_FLAKY" == "true" ]]; then
    echo "Deploying optional flaky-worker pod in kermitt-staging..."
    "${KUBECTL[@]}" apply -f - <<EOF
---
# Optional flaky pod that exits non-zero every 45s to test pod restart alerts.
apiVersion: v1
kind: Pod
metadata:
  name: flaky-worker
  namespace: kermitt-staging
  labels:
    app: flaky-worker
    app.kubernetes.io/part-of: kermitt-test
spec:
  restartPolicy: Always
  containers:
    - name: flaky
      image: ${IMAGE}
      command:
        - sh
        - -c
        - |
          echo "INFO  [flaky-worker] starting up; will crash in 45s to trigger a restart event"
          i=1
          while [ "\$i" -le 9 ]; do
            echo "INFO  [flaky-worker] heartbeat \${i}/9"
            i=\$((i + 1))
            sleep 5
          done
          echo "ERROR [flaky-worker] simulated fatal crash (exit 1)" >&2
          exit 1
      resources:
        requests:
          cpu: 10m
          memory: 16Mi
        limits:
          cpu: 50m
          memory: 32Mi
EOF
  fi

  echo ""
  echo "Waiting for deployments to become ready..."
  "${KUBECTL[@]}" -n kermitt-dev rollout status deployment/api-server --timeout=90s || true
  "${KUBECTL[@]}" -n kermitt-staging rollout status deployment/worker-stream --timeout=90s || true
  "${KUBECTL[@]}" -n kermitt-ops rollout status deployment/metrics-collector --timeout=90s || true

  echo ""
  show_status
}

bring_down() {
  echo "Tearing down Kermitt test namespaces in context '$(active_context)'..."
  "${KUBECTL[@]}" delete namespace "${NAMESPACES[@]}" --ignore-not-found --wait=false
  echo "Deletion initiated for namespaces: ${NAMESPACES[*]}"
  echo "Run '$(basename "$0") status' to check termination progress."
}

show_status() {
  echo "Context: $(active_context)"
  echo ""
  echo "=== Namespaces ==="
  "${KUBECTL[@]}" get namespaces -l "$LABEL_SELECTOR" 2>/dev/null || true
  echo ""
  echo "=== Pods ==="
  "${KUBECTL[@]}" get pods -A -l "$LABEL_SELECTOR" -o wide 2>/dev/null || true
}

restart_workload() {
  echo "Triggering rollout restart of deployment/api-server in kermitt-dev (context '$(active_context)')..."
  "${KUBECTL[@]}" -n kermitt-dev rollout restart deployment/api-server
  "${KUBECTL[@]}" -n kermitt-dev rollout status deployment/api-server --timeout=90s
}

case "$ACTION" in
  up)      bring_up ;;
  down)    bring_down ;;
  status)  show_status ;;
  restart) restart_workload ;;
esac
