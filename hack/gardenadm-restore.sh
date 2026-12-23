#!/usr/bin/env bash
#
# SPDX-FileCopyrightText: Contributors to the Gardener project
#
# SPDX-License-Identifier: Apache-2.0

set -o errexit
set -o nounset
set -o pipefail

# Scenario-based local developer setup for `gardenadm restore` (GEP-28, gardener/gardener#16169).
#
# Lets a developer drive the individual phases of the `gardenadm restore` disaster-recovery flow
# locally and incrementally, without running the full e2e suite. The scenarios form an ordered chain;
# requesting one runs it AND every scenario before it (so `SCENARIO=restore` runs the whole sequence
# up to and including restore). Each scenario is idempotent. 
# Mirrors hack/ci-e2e-kind-gardenadm-unmanaged-infra-restore.sh and dev-setup/gardenadm.sh's SCENARIO-dispatch shape.
#
# Usage:
#   make gardenadm-restore SCENARIO="<scenario>"   # run the chain up to and including <scenario>
#
# Tear down explicitly with `make gind-down` / `make kind-down` when finished.

# User-facing knobs (override via the environment, e.g. `SCENARIO=restore ./hack/gardenadm-restore.sh`).
SCENARIO="${SCENARIO:-restore}"
# Control plane node container (mirrors test/e2e/gardenadm/unmanagedinfra: machineContainerName(0)).
MACHINE="${MACHINE:-gind-machine-0}"

SHOOT_NAME="root"
SHOOT_NAMESPACE="garden"
DIR_BACKUP_BUCKETS_ON_HOST="./dev/local-backupbuckets"
CONFIG_DIR_ON_NODE="/gardenadm/discover-output"
GARDEN_KUBECONFIG_ON_NODE="/virtual-garden-kubeconfig"
GARDEN_KUBECONFIG_ON_HOST="dev-setup/kubeconfigs/virtual-garden/kubeconfig"
RUNTIME_KUBECONFIG_ON_HOST="dev-setup/kubeconfigs/runtime/kubeconfig"
SHOOT_KUBECONFIG_ON_HOST="dev-setup/kubeconfigs/self-hosted-shoot/kubeconfig"

CHAIN=(kind-connect shsc connect etcd-snapshot trigger-disaster prepare-restore restore)

scenario_kind-connect() {
  if KUBECONFIG="$RUNTIME_KUBECONFIG_ON_HOST" TIMEOUT=10 SLEEP_INTERVAL=5 \
      ./hack/usage/wait-for.sh garden local VirtualGardenAPIServerAvailable VirtualComponentsHealthy \
      >/dev/null 2>&1; then
    echo "> kind-connect: Garden 'local' already reconciled (Succeeded, virtual garden healthy), skipping bring-up"
    return 0
  fi

  echo "> kind-connect: bringing up the kind runtime cluster"
  make kind-up
  make gardenadm-up SCENARIO=connect-kind
}

scenario_shsc() {
  if kubectl --kubeconfig "$SHOOT_KUBECONFIG_ON_HOST" get pods --all-namespaces >/dev/null 2>&1; then
    echo "> shsc: self-hosted shoot cluster already reachable, listing pods and skipping bring-up"
    kubectl --kubeconfig "$SHOOT_KUBECONFIG_ON_HOST" get pods --all-namespaces
    return 0
  fi

  echo "> shsc: creating the self-hosted shoot cluster"
  make gind-up GARDENADM_INIT_FLAGS="--log-level=debug" SCENARIO=join
}


scenario_connect() {
  if kubectl --kubeconfig "$GARDEN_KUBECONFIG_ON_HOST" -n "$SHOOT_NAMESPACE" \
      get shootstate "$SHOOT_NAME" >/dev/null 2>&1; then
    echo "> shsc: ShootState $SHOOT_NAMESPACE/$SHOOT_NAME already exists, skipping connect"
    return 0
  fi

  echo "> shsc: (re)building the host gardenadm binary"
  make -B gardenadm

  echo "> shsc: generating the connect command on the host"
  local connect_command
  connect_command="$(KUBECONFIG="$GARDEN_KUBECONFIG_ON_HOST" ./bin/gardenadm token create \
    --print-connect-command --shoot-namespace="$SHOOT_NAMESPACE" --shoot-name="$SHOOT_NAME" \
    | tr -d '"')"

  echo "> shsc: connecting the self-hosted shoot to Gardener"
  docker exec "$MACHINE" $connect_command --log-level=debug

  echo "> shsc: waiting until the Shoot is reconciled"
  KUBECONFIG="$GARDEN_KUBECONFIG_ON_HOST" NAMESPACE="$SHOOT_NAMESPACE" \
    ./hack/usage/wait-for.sh shoot "$SHOOT_NAME" \
    GardenletReady APIServerAvailable EveryNodeReady BackupBucketsReady

  echo "> shsc: waiting for the ShootState to be created"
  local i
  for i in $(seq 1 60); do
    if kubectl --kubeconfig "$GARDEN_KUBECONFIG_ON_HOST" -n "$SHOOT_NAMESPACE" \
        get shootstate "$SHOOT_NAME" >/dev/null 2>&1; then
      echo "> shsc: ShootState $SHOOT_NAMESPACE/$SHOOT_NAME created"
      return 0
    fi
    sleep 10
  done
  echo "Error: ShootState $SHOOT_NAMESPACE/$SHOOT_NAME was not created in time." >&2
  exit 1
}

scenario_etcd-snapshot() {
  echo "> etcd-snapshot: triggering an etcd delta snapshot in $MACHINE"
  docker exec "$MACHINE" curl -sk --fail "https://localhost:8080/snapshot/delta"
}

scenario_trigger-disaster() {
  echo "> trigger-disaster: destroying and recreating the control plane node $MACHINE"
  docker stop "$MACHINE" 2>/dev/null || true
  docker rm --volumes "$MACHINE" 2>/dev/null || true
  make gind-up SCENARIO=machines
}

scenario_prepare-restore() {
  echo "> prepare-restore: copying the virtual garden kubeconfig onto $MACHINE"
  docker cp "$GARDEN_KUBECONFIG_ON_HOST" "$MACHINE:$GARDEN_KUBECONFIG_ON_NODE"

  echo "> prepare-restore: discovering existing Gardener resources from the garden cluster"
  docker exec "$MACHINE" mkdir -p "$CONFIG_DIR_ON_NODE"
  docker exec "$MACHINE" gardenadm discover existing \
    --name "$SHOOT_NAME" \
    --namespace "$SHOOT_NAMESPACE" \
    --kubeconfig "$GARDEN_KUBECONFIG_ON_NODE" \
    -d "$CONFIG_DIR_ON_NODE"

  echo "> prepare-restore: removing the self-hosted shoot lease that must not be restored"
  docker exec "$MACHINE" rm -f "$CONFIG_DIR_ON_NODE/lease-self-hosted-shoot-$SHOOT_NAME.yaml"

  echo "> prepare-restore: copying the local etcd backup onto $MACHINE"
  # Remove any previous copy first: `docker cp <dir> <container>:/local-backupbuckets` nests the source
  # INTO an existing target directory (yielding /local-backupbuckets/local-backupbuckets), which would
  # break the restore scenario's backup-path finder on a re-run. Deleting it keeps this idempotent.
  docker exec "$MACHINE" rm -rf /local-backupbuckets
  docker cp "$DIR_BACKUP_BUCKETS_ON_HOST" "$MACHINE:/local-backupbuckets"
}

scenario_restore() {
  echo "> restore: locating the etcd-main v2 backup directory on $MACHINE"
  local backup_data_path
  backup_data_path="$(docker exec "$MACHINE" sh -c \
    "find /local-backupbuckets -type d -name v2 | grep -v garden | head -n1")"
  if [[ -z "$backup_data_path" ]]; then
    echo "Error: could not find an etcd-main v2 backup directory under /local-backupbuckets on $MACHINE." >&2
    exit 1
  fi
  echo "> restore: backup data path on node = $backup_data_path"

  echo "> restore: running 'gardenadm restore'"
  docker exec "$MACHINE" gardenadm restore \
    -d "$CONFIG_DIR_ON_NODE" \
    --prior-node-name="$MACHINE" \
    --backup-data-path="$backup_data_path" \
    --log-level=debug
}

valid_scenario=false
for scenario in "${CHAIN[@]}"; do
  if [[ "$SCENARIO" == "$scenario" ]]; then
    valid_scenario=true
    break
  fi
done
if ! $valid_scenario; then
  echo "Error: Invalid scenario '${SCENARIO}'. Valid options are: ${CHAIN[*]}." >&2
  exit 1
fi

# Run every scenario from the start of the chain up to and including the requested one. Each scenario
# is idempotent, so re-running the earlier ones when a later one is requested should be safe.
echo "> gardenadm-restore: SCENARIO=${SCENARIO} (running the chain up to and including '${SCENARIO}')"
for scenario in "${CHAIN[@]}"; do
  "scenario_${scenario}"
  if [[ "$scenario" == "$SCENARIO" ]]; then
    break
  fi
done
