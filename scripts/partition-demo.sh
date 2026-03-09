#!/usr/bin/env bash
set -euo pipefail

if [[ $# -lt 1 ]]; then
  echo "Usage: $0 partition|heal"
  exit 1
fi

case "$1" in
  partition)
    kubectl apply -f k8s/network-policies/partition-node0.yaml
    echo "Partition applied: cap-node-0 is isolated from other cap-node pods"
    ;;
  heal)
    kubectl delete -f k8s/network-policies/partition-node0.yaml --ignore-not-found
    echo "Partition healed: policy removed"
    ;;
  *)
    echo "Usage: $0 partition|heal"
    exit 1
    ;;
esac
