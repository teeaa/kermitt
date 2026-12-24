#!/usr/bin/env bash
set -euo pipefail

# Manages a set of lightweight Kubernetes namespaces and log-producing pods
# for testing Kermitt locally (multi-namespace logs, JSON/plain logs,
# multi-container pods, pop-out log windows, and pod restart/recreate alerts).

NAMESPACES=("kermitt-dev" "kermitt-staging" "kermitt-ops")
PROD_NAMESPACES=("kermitt-prod-shop" "kermitt-prod-payments")
PROD_CONTEXT="kermitt-prod" # without "test", or Kermitt would not see it as production
LABEL_SELECTOR="app.kubernetes.io/part-of=kermitt-test"
IMAGE="busybox:1.36"

KUBE_CONTEXT=""
WITH_FLAKY=false
WITH_PROD=false
ACTION=""

usage() {
  cat <<EOF
Usage: $(basename "$0") <up|down|status|restart> [options]

Commands:
  up        Create test namespaces and deploy log-producing workloads
  down      Delete all test namespaces and workloads created by this script
  status    Show current status of test namespaces and pods
  restart   Rollout-restart kermitt-test-api-server in kermitt-dev (useful for testing recreate alerts)

Options:
  -c, --context <name>  Target a specific kubectl context
      --with-flaky      Also deploy a pod in kermitt-staging that exits every 45s
                        to test pod restart/CrashLoopBackOff alerts and focus
      --with-prod       Also deploy two "production" namespaces, and add the kubectl
                        context $PROD_CONTEXT for the same cluster, to see how
                        Kermitt marks production. 'down' removes them again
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
    --with-prod)
      WITH_PROD=true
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
  name: kermitt-test-api-server
  namespace: kermitt-dev
  labels:
    app: kermitt-test-api-server
    app.kubernetes.io/part-of: kermitt-test
spec:
  replicas: 2
  selector:
    matchLabels:
      app: kermitt-test-api-server
  template:
    metadata:
      labels:
        app: kermitt-test-api-server
        app.kubernetes.io/part-of: kermitt-test
    spec:
      containers:
        - name: kermitt-test-api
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
                  echo "{\"timestamp\":\"\${ts}\",\"level\":\"ERROR\",\"service\":\"kermitt-test-api-server\",\"pod\":\"\${HOSTNAME}\",\"req_id\":\${i},\"status\":500,\"msg\":\"upstream timeout while querying inventory\"}" >&2
                elif [ "\$mod" -eq 3 ]; then
                  echo "{\"timestamp\":\"\${ts}\",\"level\":\"WARN\",\"service\":\"kermitt-test-api-server\",\"pod\":\"\${HOSTNAME}\",\"req_id\":\${i},\"status\":429,\"msg\":\"rate limit threshold approaching\"}"
                else
                  echo "{\"timestamp\":\"\${ts}\",\"level\":\"INFO\",\"service\":\"kermitt-test-api-server\",\"pod\":\"\${HOSTNAME}\",\"req_id\":\${i},\"status\":200,\"latency_ms\":\$((10 + (i * 13) % 90)),\"msg\":\"handled GET /api/v1/workloads\"}"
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
  name: kermitt-test-multi-container-app
  namespace: kermitt-dev
  labels:
    app: kermitt-test-multi-container-app
    app.kubernetes.io/part-of: kermitt-test
spec:
  containers:
    - name: kermitt-test-app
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
    - name: kermitt-test-sidecar-proxy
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
  name: kermitt-test-worker-stream
  namespace: kermitt-staging
  labels:
    app: kermitt-test-worker-stream
    app.kubernetes.io/part-of: kermitt-test
spec:
  replicas: 1
  selector:
    matchLabels:
      app: kermitt-test-worker-stream
  template:
    metadata:
      labels:
        app: kermitt-test-worker-stream
        app.kubernetes.io/part-of: kermitt-test
    spec:
      containers:
        - name: kermitt-test-worker
          image: ${IMAGE}
          command:
            - sh
            - -c
            - |
              i=1
              while true; do
                case \$((i % 5)) in
                  0) echo "ERROR [kermitt-test-worker-stream] failed to process batch #\${i}: transient lock contention" >&2 ;;
                  2) echo "WARN  [kermitt-test-worker-stream] queue depth elevated (depth=\$((i % 40)))" ;;
                  4) echo "DEBUG [kermitt-test-worker-stream] checkpoint saved for offset=\${i}" ;;
                  *) echo "INFO  [kermitt-test-worker-stream] completed task #\${i} from staging-queue" ;;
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
  name: kermitt-test-metrics-collector
  namespace: kermitt-ops
  labels:
    app: kermitt-test-metrics-collector
    app.kubernetes.io/part-of: kermitt-test
spec:
  replicas: 1
  selector:
    matchLabels:
      app: kermitt-test-metrics-collector
  template:
    metadata:
      labels:
        app: kermitt-test-metrics-collector
        app.kubernetes.io/part-of: kermitt-test
    spec:
      containers:
        - name: kermitt-test-collector
          image: ${IMAGE}
          command:
            - sh
            - -c
            - |
              i=1
              while true; do
                echo "INFO  [kermitt-test-metrics-collector] scrape #\${i} complete: 3 namespaces, cpu_load=0.\$((10 + (i * 7) % 85))"
                if [ \$((i % 6)) -eq 0 ]; then
                  echo "WARN  [kermitt-test-metrics-collector] scrape #\${i} latency spike detected (420ms)" >&2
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
    echo "Deploying optional kermitt-test-flaky-worker pod in kermitt-staging..."
    "${KUBECTL[@]}" apply -f - <<EOF
---
# Optional flaky pod that exits non-zero every 45s to test pod restart alerts.
apiVersion: v1
kind: Pod
metadata:
  name: kermitt-test-flaky-worker
  namespace: kermitt-staging
  labels:
    app: kermitt-test-flaky-worker
    app.kubernetes.io/part-of: kermitt-test
spec:
  restartPolicy: Always
  containers:
    - name: kermitt-test-flaky
      image: ${IMAGE}
      command:
        - sh
        - -c
        - |
          echo "INFO  [kermitt-test-flaky-worker] starting up; will crash in 45s to trigger a restart event"
          i=1
          while [ "\$i" -le 9 ]; do
            echo "INFO  [kermitt-test-flaky-worker] heartbeat \${i}/9"
            i=\$((i + 1))
            sleep 5
          done
          echo "ERROR [kermitt-test-flaky-worker] simulated fatal crash (exit 1)" >&2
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

  if [[ "$WITH_PROD" == "true" ]]; then
    bring_up_prod
  fi

  echo ""
  echo "Waiting for deployments to become ready..."
  "${KUBECTL[@]}" -n kermitt-dev rollout status deployment/kermitt-test-api-server --timeout=90s || true
  "${KUBECTL[@]}" -n kermitt-staging rollout status deployment/kermitt-test-worker-stream --timeout=90s || true
  "${KUBECTL[@]}" -n kermitt-ops rollout status deployment/kermitt-test-metrics-collector --timeout=90s || true

  echo ""
  show_status
}

# cluster_and_user prints the cluster and the user of a context, separated by a tab.
cluster_and_user() {
  kubectl config view -o jsonpath="{range .contexts[?(@.name=='$1')]}{.context.cluster}{'\t'}{.context.user}{end}"
}

prod_deployment() {
  local namespace="$1" name="kermitt-test-$2" message="$3"
  cat <<EOF
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: ${name}
  namespace: ${namespace}
  labels:
    app: ${name}
    app.kubernetes.io/part-of: kermitt-test
spec:
  replicas: 1
  selector:
    matchLabels:
      app: ${name}
  template:
    metadata:
      labels:
        app: ${name}
        app.kubernetes.io/part-of: kermitt-test
    spec:
      containers:
        - name: ${name}
          image: ${IMAGE}
          command:
            - sh
            - -c
            - |
              i=1
              while true; do
                echo "INFO  [${name}] ${message} #\${i}"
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
}

bring_up_prod() {
  local cluster user namespace
  IFS=$'\t' read -r cluster user <<<"$(cluster_and_user "$(active_context)")"
  echo "Deploying the production example and adding the context '$PROD_CONTEXT'..."
  {
    for namespace in "${PROD_NAMESPACES[@]}"; do
      cat <<EOF
---
apiVersion: v1
kind: Namespace
metadata:
  name: ${namespace}
  labels:
    app.kubernetes.io/part-of: kermitt-test
EOF
    done
    prod_deployment kermitt-prod-shop storefront "served page"
    prod_deployment kermitt-prod-shop checkout "completed order"
    prod_deployment kermitt-prod-payments payments "captured payment"
    prod_deployment kermitt-prod-payments ledger "wrote entry"
  } | "${KUBECTL[@]}" apply -f -
  kubectl config set-context "$PROD_CONTEXT" --cluster="$cluster" --user="$user" --namespace="${PROD_NAMESPACES[0]}"
}

bring_down() {
  echo "Tearing down Kermitt test namespaces in context '$(active_context)'..."
  "${KUBECTL[@]}" delete namespace "${NAMESPACES[@]}" "${PROD_NAMESPACES[@]}" --ignore-not-found --wait=false
  echo "Deletion initiated for namespaces: ${NAMESPACES[*]} ${PROD_NAMESPACES[*]}"
  local prod
  prod="$(cluster_and_user "$PROD_CONTEXT")"
  if [[ -n "$prod" && "$prod" == "$(cluster_and_user "$(active_context)")" ]]; then
    kubectl config delete-context "$PROD_CONTEXT"
  fi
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
  echo "Triggering rollout restart of deployment/kermitt-test-api-server in kermitt-dev (context '$(active_context)')..."
  "${KUBECTL[@]}" -n kermitt-dev rollout restart deployment/kermitt-test-api-server
  "${KUBECTL[@]}" -n kermitt-dev rollout status deployment/kermitt-test-api-server --timeout=90s
}

case "$ACTION" in
  up)      bring_up ;;
  down)    bring_down ;;
  status)  show_status ;;
  restart) restart_workload ;;
esac
