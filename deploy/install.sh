#!/usr/bin/env bash
set -Eeuo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
CLUSTER_NAME=${CLUSTER_NAME:-stream}
KIND_NODE_IMAGE=${KIND_NODE_IMAGE:-kindest/node:v1.36.4@sha256:099e049362a1526b2db71494e1947aae99bd16290d7c895f2b7ea312e3cbfaed}
PROMETHEUS_STACK_VERSION=${PROMETHEUS_STACK_VERSION:-94.5.0}
METRICS_SERVER_VERSION=${METRICS_SERVER_VERSION:-3.14.0}
NGINX_VERSION=${NGINX_VERSION:-2.9.1}
REDIS_CHART_VERSION=${REDIS_CHART_VERSION:-28.3.19}

command -v kind >/dev/null || { echo "kind is required" >&2; exit 1; }
command -v kubectl >/dev/null || { echo "kubectl is required" >&2; exit 1; }
command -v helm >/dev/null || { echo "helm is required" >&2; exit 1; }

if ! kind get clusters | grep -qx "$CLUSTER_NAME"; then
  kind create cluster --name "$CLUSTER_NAME" --config "$ROOT/deploy/kind-config.yaml" --image "$KIND_NODE_IMAGE"
fi
kubectl config use-context "kind-$CLUSTER_NAME" >/dev/null

# The image is intentionally loaded only when present; parent can load stream-api:local later.
if docker image inspect stream-api:local >/dev/null 2>&1; then
  kind load docker-image stream-api:local --name "$CLUSTER_NAME"
fi
kubectl apply --server-side -f "$ROOT/k8s/00-namespace.yaml"
if ! kubectl -n stream get secret redis-auth >/dev/null 2>&1; then
  REDIS_PASSWORD=$(openssl rand -hex 16)
  kubectl -n stream create secret generic redis-auth --from-literal=redis-password="$REDIS_PASSWORD"
  unset REDIS_PASSWORD
fi

helm repo add bitnami https://charts.bitnami.com/bitnami --force-update
helm repo add prometheus-community https://prometheus-community.github.io/helm-charts --force-update
helm repo add metrics-server https://kubernetes-sigs.github.io/metrics-server --force-update
helm repo update

# Bitnami's current Redis chart is configured with the legacy image repository because
# the former bitnami/redis tags are no longer maintained in that registry.
helm upgrade --install redis bitnami/redis --namespace stream --create-namespace \
  --version "$REDIS_CHART_VERSION" \
  --set architecture=standalone \
  --set auth.existingSecret=redis-auth \
  --set auth.existingSecretPasswordKey=redis-password \
  --set image.repository=bitnamilegacy/redis \
  --set image.tag=8.2.1-debian-12-r0 \
  --set master.resources.requests.cpu=10m \
  --set master.resources.requests.memory=64Mi \
  --set master.resources.limits.cpu=200m \
  --set master.resources.limits.memory=256Mi \
  --wait --timeout 8m

helm upgrade --install metrics-server metrics-server/metrics-server --namespace kube-system \
  --version "$METRICS_SERVER_VERSION" \
  --set-string 'args[0]=--kubelet-insecure-tls' \
  --set-string 'args[1]=--kubelet-preferred-address-types=InternalIP\,Hostname' \
  --wait --timeout 8m

helm upgrade --install kube-prometheus-stack prometheus-community/kube-prometheus-stack \
  --namespace monitoring --create-namespace \
  --version "$PROMETHEUS_STACK_VERSION" \
  --set grafana.enabled=true \
  --set grafana.sidecar.dashboards.enabled=true \
  --set grafana.sidecar.dashboards.searchNamespace=ALL \
  --set grafana.sidecar.datasources.enabled=true \
  --set grafana.sidecar.datasources.uid=prometheus \
  --set prometheus.prometheusSpec.serviceMonitorSelectorNilUsesHelmValues=false \
  --set prometheus.prometheusSpec.ruleSelectorNilUsesHelmValues=false \
  --set prometheus.prometheusSpec.serviceMonitorNamespaceSelector={} \
  --set prometheus.prometheusSpec.ruleNamespaceSelector={} \
  --set prometheus.prometheusSpec.scrapeInterval=15s \
  --set prometheus.prometheusSpec.enableAdminAPI=false \
  --set prometheus.prometheusSpec.retention=3d \
  --set prometheus.prometheusSpec.resources.requests.cpu=50m \
  --set prometheus.prometheusSpec.resources.requests.memory=256Mi \
  --set prometheus.prometheusSpec.resources.limits.cpu=300m \
  --set prometheus.prometheusSpec.resources.limits.memory=512Mi \
  --set grafana.resources.requests.cpu=10m \
  --set grafana.resources.requests.memory=64Mi \
  --wait --timeout 12m

# Official NGINX Ingress Controller (F5), rather than unsupported ingress-nginx.
helm repo add nginx-stable https://helm.nginx.com/stable --force-update
helm repo update
helm upgrade --install nginx-ingress nginx-stable/nginx-ingress --namespace ingress-nginx --create-namespace \
  --version "$NGINX_VERSION" \
  --set controller.service.type=NodePort \
  --set controller.service.httpPort.nodePort=30080 \
  --set controller.service.httpsPort.nodePort=30443 \
  --set controller.resources.requests.cpu=25m \
  --set controller.resources.requests.memory=64Mi \
  --set controller.initContainerResources.requests.cpu=10m \
  --set controller.initContainerResources.requests.memory=32Mi \
  --set controller.enableSnippets=false \
  --wait --timeout 8m

kubectl apply --server-side -f "$ROOT/k8s/20-stream-api.yaml"
kubectl apply --server-side -f "$ROOT/k8s/30-monitoring.yaml"
kubectl apply --server-side -f "$ROOT/k8s/40-ingress.yaml"
kubectl apply -k "$ROOT/dashboards"
kubectl -n stream rollout status deployment/stream-api --timeout=180s

cat <<MSG
Installed Kind cluster $CLUSTER_NAME. All example forwards bind to loopback.
Prometheus: kubectl port-forward -n monitoring svc/kube-prometheus-stack-prometheus 9090:9090
Grafana: kubectl port-forward -n monitoring svc/kube-prometheus-stack-grafana 3000:80
Ingress: http://127.0.0.1:8080 (Host: stream.localhost; paths /metrics and /analyze)
API direct: kubectl port-forward -n stream svc/stream-api 18080:8080
pprof (port-forward only): kubectl port-forward -n stream svc/stream-api 6060:6060
MSG
