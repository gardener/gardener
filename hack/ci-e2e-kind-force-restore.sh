#!/usr/bin/env bash
#
# SPDX-FileCopyrightText: Contributors to the Gardener project
#
# SPDX-License-Identifier: Apache-2.0

set -o nounset
set -o pipefail
set -o errexit

source "$(dirname "${0}")/ci-common.sh"

clamp_mss_to_pmtu

# Enable periodic ShootState backups on local2 for same-Seed recovery.
export GARDENLET_PROFILE_SUFFIX=force-restore

# test setup
make kind-up
make kind2-up

# This file contains secret data. Keep it private, outside the exported artifacts, and remove it on exit.
FORCE_RESTORE_TEST_STATE="$(mktemp "${TMPDIR:-/tmp}/gardener-force-restore.XXXXXX")"
export FORCE_RESTORE_TEST_STATE

function kind2_down_with_retry() {
  local attempt
  for attempt in 1 2 3 4 5; do
    if make kind2-down; then
      return 0
    fi

    if [[ "$attempt" -lt 5 ]]; then
      echo "kind2-down failed (attempt $attempt/5); retrying in 10 seconds" >&2
      sleep 10
    fi
  done

  echo "kind2-down failed after 5 attempts" >&2
  return 1
}

# export all container logs and events after test execution
trap "
  set +e
  ( rm -f '$FORCE_RESTORE_TEST_STATE' )
  ( export_artifacts_host_services; export_artifacts_infra; export_artifacts_load_balancers )
  ( export KUBECONFIG=$KUBECONFIG_RUNTIME_CLUSTER; export_artifacts 'gardener-local'; export_resource_yamls_for garden )
  ( export KUBECONFIG=$KUBECONFIG_VIRTUAL_GARDEN_CLUSTER; export cluster_name='virtual-garden'; export_resource_yamls_for seeds shoots bastions.operations.gardener.cloud etcds leases; export_events_for_shoots )
  ( export KUBECONFIG=$KUBECONFIG_SEED2_CLUSTER; export_artifacts 'gardener-local2' )
  ( make seed2-down )
  ( make gardener-down )
  ( kind2_down_with_retry )
  ( make kind-down )
" EXIT

make operator-up garden-up
make seed2-up

make test-e2e-local-pre-force-restore

# The pre-restore phase has saved comparison data and stopped Shoot reconciliations.
# Recreate only the Seed's Kind cluster; its host-mounted backup bucket survives.
kind2_down_with_retry
make kind2-up
make seed2-up

# Wait for gardener-operator to clean up the bootstrap reference reapplied by seed2-up.
for attempt in {1..60}; do
  if kubeconfig_secret_ref=$(KUBECONFIG="$KUBECONFIG_VIRTUAL_GARDEN_CLUSTER" kubectl -n garden get gardenlet local2 \
    -o go-template='{{if .spec.kubeconfigSecretRef}}{{.spec.kubeconfigSecretRef.name}}{{end}}' 2>/dev/null) && [[ -z "$kubeconfig_secret_ref" ]]; then
    break
  fi
  if [[ "$attempt" -eq 60 ]]; then
    echo "Timed out waiting for gardener-operator to clear Gardenlet/local2 kubeconfigSecretRef" >&2
    exit 1
  fi
  sleep 5
done

# The recreated Seed has a new endpoint and CA. Use a fresh kubeconfig Secret and request redeployment together.
KUBECONFIG="$KUBECONFIG_VIRTUAL_GARDEN_CLUSTER" kubectl -n garden create secret generic seed-local2-force-redeploy \
  --from-file=kubeconfig=dev-setup/gardenlet/components/kubeconfigs/seed-local2/kubeconfig-gardener-operator \
  --dry-run=client -o yaml | KUBECONFIG="$KUBECONFIG_VIRTUAL_GARDEN_CLUSTER" kubectl apply -f -
KUBECONFIG="$KUBECONFIG_VIRTUAL_GARDEN_CLUSTER" kubectl -n garden patch gardenlet local2 --type=merge \
  -p '{"metadata":{"annotations":{"gardener.cloud/operation":"force-redeploy"}},"spec":{"kubeconfigSecretRef":{"name":"seed-local2-force-redeploy"}}}'

make test-e2e-local-post-force-restore
