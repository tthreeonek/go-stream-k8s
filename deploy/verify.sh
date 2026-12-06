#!/usr/bin/env bash
set -Eeuo pipefail
NS=${NS:-stream}
KUBECTL=${KUBECTL:-kubectl}
$KUBECTL wait --for=condition=ready pod -l app.kubernetes.io/name=redis -n "$NS" --timeout=180s
$KUBECTL get deploy,svc,hpa,ingress -n "$NS"
$KUBECTL get servicemonitor,prometheusrule -n "$NS"
$KUBECTL top pod -n "$NS" || true
$KUBECTL get apiservice v1beta1.metrics.k8s.io -o wide
