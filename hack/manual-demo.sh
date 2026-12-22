#!/usr/bin/env bash
# Runs the demo by hand in a throwaway Kind cluster.
# It prints observations only; it does not produce a KubeVerdict verdict.
#
# Usage: hack/manual-demo.sh up | baseline | a | b | down
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
KIND="$ROOT/bin/kind"
CLUSTER="kube-verdict-2-manual"
NODE_IMAGE="kindest/node:v1.36.4@sha256:099e049362a1526b2db71494e1947aae99bd16290d7c895f2b7ea312e3cbfaed"
DEMO_IMAGE="kube-verdict-2/demo:dev"
STATE="$ROOT/runs/manual"
KUBECFG="$STATE/kubeconfig"
MANIFESTS="$ROOT/demo/manifests"

# Never fall back to the user's own kubeconfig.
unset KUBECONFIG
k() {
  [[ -s "$KUBECFG" ]] || { echo "no test cluster; run: $0 up" >&2; exit 2; }
  kubectl --kubeconfig "$KUBECFG" --context "kind-$CLUSTER" "$@"
}

up() {
  if "$KIND" get clusters 2>/dev/null | grep -qx "$CLUSTER"; then
    echo "cluster $CLUSTER already exists; run: $0 down" >&2
    exit 2
  fi
  mkdir -p "$STATE"
  "$KIND" create cluster --name "$CLUSTER" --image "$NODE_IMAGE" --kubeconfig "$KUBECFG" --wait 120s
  # 'kind load docker-image' is unreliable with Docker's containerd image
  # store (kind issue 3795), so load a single-platform archive instead.
  docker save --platform linux/amd64 -o "$STATE/demo.tar" "$DEMO_IMAGE"
  "$KIND" load image-archive "$STATE/demo.tar" --name "$CLUSTER"
  rm -f "$STATE/demo.tar"
}

pod() { k -n "$1" get pods -l app.kubernetes.io/name=demo -o "jsonpath={.items[*]$2}" 2>/dev/null || true; }

try_case() {
  local name="$1" ns="kube-verdict-2-$1" patch=() ready="" code="" nonce reply=""
  [[ "$name" == baseline ]] || patch=(--patch-file "$MANIFESTS/patch-$name.yaml")

  k delete namespace "$ns" --ignore-not-found --timeout=60s
  k create namespace "$ns"
  k label namespace "$ns" pod-security.kubernetes.io/enforce=restricted
  k -n "$ns" apply -f "$MANIFESTS/service.yaml"
  if [[ ${#patch[@]} -eq 0 ]]; then
    k -n "$ns" apply -f "$MANIFESTS/baseline.yaml"
  else
    k patch --local -f "$MANIFESTS/baseline.yaml" --type strategic "${patch[@]}" -o yaml | k -n "$ns" apply -f -
  fi

  for _ in $(seq 60); do
    ready="$(pod "$ns" '.status.containerStatuses[0].ready')"
    code="$(pod "$ns" '.status.containerStatuses[0].lastState.terminated.exitCode')"
    [[ "$ready" == true || -n "$code" ]] && break
    sleep 1
  done

  echo
  echo "=== $name ==="
  echo "readOnlyRootFilesystem (live pod): $(pod "$ns" '.spec.containers[0].securityContext.readOnlyRootFilesystem')"
  echo "ready:                             ${ready:-unknown}"
  echo "container exit code:               ${code:-none}"
  if [[ "$ready" == true ]]; then
    nonce="n-$(date +%s%N)"
    for _ in $(seq 5); do
      reply="$(k get --raw "/api/v1/namespaces/$ns/services/demo:http/proxy/smoke?nonce=$nonce" 2>&1)" && break
      sleep 1
    done
    if [[ "$reply" == "{\"nonce\":\"$nonce\"}" ]]; then echo "smoke test:                        ok"; else echo "smoke test:                        FAILED: $reply"; fi
  else
    echo "smoke test:                        not run, app is not ready"
  fi
  echo "app log:"
  { k -n "$ns" logs deployment/demo --previous --tail=5 2>/dev/null || k -n "$ns" logs deployment/demo --tail=5; } | sed 's/^/  /'
}

down() {
  "$KIND" delete cluster --name "$CLUSTER" --kubeconfig "$KUBECFG"
  rm -rf "$STATE"
}

case "${1:-}" in
  up) up ;;
  baseline | a | b) try_case "$1" ;;
  down) down ;;
  *) echo "usage: $0 up | baseline | a | b | down" >&2; exit 2 ;;
esac
