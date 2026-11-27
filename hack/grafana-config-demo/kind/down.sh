#!/usr/bin/env bash
# down.sh — delete the demo's kind cluster and everything in it.
set -euo pipefail
kind delete cluster --name grafana-demo
