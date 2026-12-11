#!/usr/bin/env bash

# Copyright (c) 2026 Accenture, All Rights Reserved.
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#         http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.
#
# Description:
# Walk an existing cluster's gerritoperator custom resources up to v1beta18
# before Argo CD applies the pins in gitops/values.yaml. A cluster with no
# Gerrit CRDs, and a cluster already stored at v1beta18, returns immediately.
# Called from tools/scripts/deployment/deploy.sh on apply.

set -euo pipefail

GERRIT_OPERATOR_NS="gerrit-operator"
TARGET_VERSION="v1beta18"
STORAGE_ANNOTATION="horizon-sdv/storage-version"
OPERATOR_REPO="https://github.com/GerritCodeReview/k8s-gerrit.git"
# Keep in step with versions.yaml tools.kubectl.version.
KUBECTL_VERSION="v1.37.3"
HELM_VERSION="v3.19.2"
PRIMARY_CRD="customresourcedefinition.apiextensions.k8s.io/gerritclusters.gerritoperator.google.com"

GREEN='\033[0;32m'
YELLOW='\033[1;33m'
RED='\033[0;31m'
NC='\033[0m'

log_info() { echo -e "${GREEN}[INFO] $1${NC}"; }
log_warn() { echo -e "${YELLOW}[WARN] $1${NC}"; }
log_err() { echo -e "${RED}[ERROR] $1${NC}"; }

DONE=false
CLEANING=false
WORKDIR=""
PAUSED_FILE=""
SAVED_KUBECONFIG="${KUBECONFIG:-}"

cleanup() {
  local status=$?
  if [[ "$CLEANING" == true ]]; then
    return
  fi
  CLEANING=true
  if [[ "$DONE" == true ]]; then
    resume_paused || status=1
  elif [[ -n "$PAUSED_FILE" && -s "$PAUSED_FILE" ]]; then
    log_warn "Gerrit auto-sync is still paused so Argo CD does not apply the 3.14.2 image before this walk finishes."
    log_warn "Re-run the same apply. It continues from the current stored version."
    log_warn "Paused applications:"
    sed 's/^/  /' "$PAUSED_FILE"
  fi
  if [[ -n "$SAVED_KUBECONFIG" ]]; then
    export KUBECONFIG="$SAVED_KUBECONFIG"
  else
    unset KUBECONFIG
  fi
  if [[ -n "$WORKDIR" && -d "$WORKDIR" ]]; then
    rm -rf "$WORKDIR"
  fi
  exit "$status"
}

version_number() {
  local version="$1"
  version="${version#v1beta}"
  if [[ "$version" =~ ^[0-9]+$ ]]; then
    echo "$version"
  else
    echo "0"
  fi
}

is_gerrit_app() {
  case "$1" in
    gerrit-operator|gerrit|*-gerrit) return 0 ;;
    *) return 1 ;;
  esac
}

tool_arch() {
  case "$(uname -m)" in
    x86_64|amd64) echo amd64 ;;
    aarch64|arm64) echo arm64 ;;
    *)
      log_err "Unsupported machine architecture $(uname -m)."
      return 1
      ;;
  esac
}

kubectl_sha256() {
  case "$1" in
    amd64) echo "9a1b55af2795b25dd288dbef62387db9b5530087ab918d28c6ad067f2e3cb07c" ;;
    arm64) echo "da160b41491cc5c5e575d78bb665810fb900f70fad666d834094b24ec56d304f" ;;
    *) return 1 ;;
  esac
}

helm_sha256() {
  case "$1" in
    amd64) echo "2114c9dea2844dce6d0ee2d792a9aae846be8cf53d5b19dc2988b5a0e8fec26e" ;;
    arm64) echo "566e9f3a5a83a81e4b03503ae37e368edd52d699619e8a9bb1fdf21561ae0e88" ;;
    *) return 1 ;;
  esac
}

ensure_kubectl() {
  if command -v kubectl >/dev/null 2>&1; then
    return 0
  fi
  local arch bin cache
  arch="$(tool_arch)"
  cache="${XDG_CACHE_HOME:-$HOME/.cache}/horizon-sdv/bin"
  mkdir -p "$cache"
  bin="$cache/kubectl"
  if [[ ! -x "$bin" ]]; then
    log_info "Downloading kubectl ${KUBECTL_VERSION}..."
    curl -fsSL -o "$bin" "https://dl.k8s.io/release/${KUBECTL_VERSION}/bin/linux/${arch}/kubectl"
    echo "$(kubectl_sha256 "$arch")  $bin" | sha256sum -c -
    chmod 755 "$bin"
  fi
  export PATH="$cache:$PATH"
}

ensure_helm() {
  if command -v helm >/dev/null 2>&1 && helm version --short 2>/dev/null | grep -q '^v3\.'; then
    return 0
  fi
  local arch bin cache tarball
  arch="$(tool_arch)"
  cache="${XDG_CACHE_HOME:-$HOME/.cache}/horizon-sdv/bin"
  mkdir -p "$cache"
  bin="$cache/helm"
  if [[ ! -x "$bin" ]]; then
    log_info "Downloading helm ${HELM_VERSION}..."
    tarball="$WORKDIR/helm.tgz"
    curl -fsSL -o "$tarball" "https://get.helm.sh/helm-${HELM_VERSION}-linux-${arch}.tar.gz"
    echo "$(helm_sha256 "$arch")  $tarball" | sha256sum -c -
    tar -xzf "$tarball" -C "$WORKDIR" "linux-${arch}/helm"
    mv "$WORKDIR/linux-${arch}/helm" "$bin"
    chmod 755 "$bin"
  fi
  export PATH="$cache:$PATH"
}

ensure_auth_plugin() {
  if command -v gke-gcloud-auth-plugin >/dev/null 2>&1; then
    return 0
  fi
  log_info "Installing gke-gcloud-auth-plugin..."
  if ! gcloud components install gke-gcloud-auth-plugin --quiet; then
    log_err "Connect Gateway needs gke-gcloud-auth-plugin. Install it, then re-run apply."
    return 1
  fi
}

load_target() {
  PROJECT_ID="${SDV_GCP_PROJECT_ID:-}"
  REGION="${SDV_GCP_REGION:-}"
  CLUSTER="${SDV_CLUSTER_NAME:-sdv-cluster}"
  if [[ -n "$PROJECT_ID" && -n "$REGION" ]]; then
    return 0
  fi
  local root tfvars
  root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
  tfvars="$root/terraform/env/terraform.tfvars"
  if [[ ! -f "$tfvars" ]]; then
    log_err "Set SDV_GCP_PROJECT_ID and SDV_GCP_REGION, or run this from deploy.sh."
    return 1
  fi
  PROJECT_ID="${PROJECT_ID:-$(awk -F'"' '/sdv_gcp_project_id/ {print $2; exit}' "$tfvars")}"
  REGION="${REGION:-$(awk -F'"' '/sdv_gcp_region/ {print $2; exit}' "$tfvars")}"
  if [[ -z "$PROJECT_ID" || -z "$REGION" ]]; then
    log_err "Could not read the project id and region from $tfvars."
    return 1
  fi
}

# Reports whether gcloud indicates that container.googleapis.com or
# gkehub.googleapis.com is not enabled. Callers skip the operator migration
# in that case, as they do when the cluster does not exist.
gcloud_api_disabled() {
  echo "$1" | grep -qiE 'SERVICE_DISABLED|not enabled|has not been used in project|or it is disabled'
}

cluster_exists() {
  local err status
  set +e
  err="$(gcloud container clusters describe "$CLUSTER" \
    --location="$REGION" \
    --project="$PROJECT_ID" \
    --quiet \
    --format='value(name)' 2>&1)"
  status=$?
  set -e
  if [[ "$status" -eq 0 ]]; then
    return 0
  fi
  if echo "$err" | grep -qiE 'not found|NOT_FOUND|404' || gcloud_api_disabled "$err"; then
    return 1
  fi
  log_err "Could not describe GKE cluster ${CLUSTER}: ${err}"
  exit 1
}

connect_cluster() {
  ensure_auth_plugin
  export USE_GKE_GCLOUD_AUTH_PLUGIN=True
  if ! gcloud auth print-access-token >/dev/null 2>&1; then
    log_info "Connect Gateway needs a user login."
    gcloud auth login --no-launch-browser
  fi
  export KUBECONFIG="$WORKDIR/kubeconfig"
  local attempt err status
  for attempt in "$REGION" "" "global"; do
    local -a args=(container fleet memberships get-credentials "$CLUSTER" --project="$PROJECT_ID" --quiet)
    if [[ -n "$attempt" ]]; then
      args+=(--location="$attempt")
    fi
    set +e
    err="$(gcloud "${args[@]}" 2>&1)"
    status=$?
    set -e
    if [[ "$status" -eq 0 ]]; then
      return 0
    fi
    if gcloud_api_disabled "$err"; then
      log_info "Cluster ${CLUSTER} has no fleet membership yet. Skipping Gerrit operator migration."
      DONE=true
      exit 0
    fi
    if echo "$err" | grep -qiE 'auth|UNAUTHENTICATED|PERMISSION_DENIED|permission|forbidden'; then
      log_err "Connect Gateway login failed: ${err}"
      return 1
    fi
  done
  if echo "$err" | grep -qiE 'not found|NOT_FOUND|404|does not exist'; then
    log_info "Cluster ${CLUSTER} has no fleet membership yet. Skipping Gerrit operator migration."
    DONE=true
    exit 0
  fi
  log_err "Could not fetch Connect Gateway credentials for ${CLUSTER}: ${err}"
  return 1
}

list_crds() {
  local names name
  if ! names="$(kubectl get crd -o name)"; then
    log_err "Could not list custom resource definitions."
    return 1
  fi
  CRDS=()
  while IFS= read -r name; do
    [[ "$name" == *gerritoperator.google.com ]] || continue
    CRDS+=("$name")
  done <<<"$names"
}

storage_version() {
  kubectl get "$1" -o jsonpath='{range .spec.versions[?(@.storage==true)]}{.name}{end}'
}

stored_versions() {
  kubectl get "$1" -o jsonpath='{range .status.storedVersions[*]}{@}{"\n"}{end}'
}

spec_versions() {
  kubectl get "$1" -o jsonpath='{range .spec.versions[*]}{.name}{"\n"}{end}'
}

gerrit_pods_on_311() {
  local rows
  rows="$(kubectl get pods -A --field-selector=metadata.name=gerrit-0 \
    -o jsonpath='{range .items[*]}{.metadata.namespace}{" "}{.spec.containers[?(@.name=="gerrit")].image}{"\n"}{end}')" || return 1
  printf '%s\n' "$rows" | awk '/3\.11\.1/ {print $1}'
}

needs_index_mark() {
  local pods
  if ! pods="$(gerrit_pods_on_311)"; then
    log_err "Could not list gerrit-0 pods."
    exit 1
  fi
  [[ -n "$pods" ]]
}

already_current() {
  local crd stored
  [[ "${#CRDS[@]}" -gt 0 ]] || return 1
  for crd in "${CRDS[@]}"; do
    stored="$(stored_versions "$crd" | sed '/^$/d' || true)"
    if [[ -z "$stored" ]]; then
      return 1
    fi
    if echo "$stored" | grep -qv "^${TARGET_VERSION}$"; then
      return 1
    fi
  done
  return 0
}

pause_gerrit_apps() {
  : >"$PAUSED_FILE"
  local ns name auto apps
  if ! apps="$(kubectl get applications.argoproj.io -A -o jsonpath='{range .items[*]}{.metadata.namespace}{" "}{.metadata.name}{"\n"}{end}')"; then
    log_err "Could not list Argo CD applications. Auto-sync has to be paused before the operator changes."
    return 1
  fi
  while read -r ns name; do
    [[ -n "$ns" && -n "$name" ]] || continue
    if ! is_gerrit_app "$name"; then
      continue
    fi
    # gitops sets automated: {}. jsonpath prints that map when auto-sync is on
    # and prints nothing when the field is absent.
    auto="$(kubectl -n "$ns" get application "$name" -o jsonpath='{.spec.syncPolicy.automated}' 2>/dev/null || true)"
    if [[ -z "$auto" ]]; then
      continue
    fi
    log_info "Pausing auto-sync on ${ns}/${name}."
    kubectl -n "$ns" patch application "$name" --type=json \
      -p '[{"op":"remove","path":"/spec/syncPolicy/automated"}]' >/dev/null || return 1
    printf '%s %s\n' "$ns" "$name" >>"$PAUSED_FILE"
  done <<<"$apps"
}

resume_paused() {
  [[ -n "$PAUSED_FILE" && -s "$PAUSED_FILE" ]] || return 0
  local ns name failed=0
  while read -r ns name; do
    [[ -n "${ns:-}" && -n "${name:-}" ]] || continue
    log_info "Restoring auto-sync on ${ns}/${name}."
    if ! kubectl -n "$ns" patch application "$name" --type=merge \
      -p '{"spec":{"syncPolicy":{"automated":{}}}}' >/dev/null; then
      log_err "Could not restore auto-sync on ${ns}/${name}."
      failed=1
    fi
  done <"$PAUSED_FILE"
  : >"$PAUSED_FILE"
  return "$failed"
}

split_manifests() {
  local rendered="$1" crds="$2" rest="$3"
  : >"$crds"
  : >"$rest"
  awk -v crds="$crds" -v rest="$rest" '
    function flush() {
      if (doc !~ /[^[:space:]]/) {
        doc = ""
        n = 0
        kind = ""
        return
      }
      file = (kind == "CustomResourceDefinition") ? crds : rest
      printf "---\n%s", doc >> file
      close(file)
      doc = ""
      n = 0
      kind = ""
    }
    /^---[[:space:]]*$/ { flush(); next }
    {
      n++
      sub(/\r$/, "")
      doc = doc $0 "\n"
      if (kind == "" && n <= 30 && $1 == "kind:") {
        kind = $2
      }
    }
    END { flush() }
  ' "$rendered"
}

ensure_source() {
  if [[ -d "$WORKDIR/k8s-gerrit/.git" ]]; then
    return 0
  fi
  log_info "Cloning the k8s-gerrit operator charts..."
  git clone --filter=blob:none --sparse "$OPERATOR_REPO" "$WORKDIR/k8s-gerrit"
  git -C "$WORKDIR/k8s-gerrit" sparse-checkout set helm-charts/gerrit-operator helm-charts/gerrit-operator-crds
}

apply_operator_chart() {
  local rev="$1" tag="$2" expect="$3"
  local rendered="$WORKDIR/rendered.yaml"
  local crds="$WORKDIR/crds.yaml"
  local rest="$WORKDIR/rest.yaml"
  local crd got
  log_info "Installing gerrit-operator ${tag} so the stored API can move to ${expect}."
  ensure_source
  git -C "$WORKDIR/k8s-gerrit" checkout --force "$rev"
  rm -rf "$WORKDIR/k8s-gerrit/helm-charts/gerrit-operator/charts"
  helm dependency build "$WORKDIR/k8s-gerrit/helm-charts/gerrit-operator" >/dev/null
  helm template gerrit-operator "$WORKDIR/k8s-gerrit/helm-charts/gerrit-operator" \
    --namespace "$GERRIT_OPERATOR_NS" \
    --include-crds \
    --set "image.tag=${tag}" \
    >"$rendered"
  split_manifests "$rendered" "$crds" "$rest"
  if [[ ! -s "$crds" ]]; then
    log_err "The operator chart at ${rev} rendered no custom resource definitions."
    return 1
  fi
  kubectl apply --server-side --force-conflicts \
    --field-manager=horizon-gerrit-operator-migration \
    --request-timeout=5m \
    -f "$crds"
  if [[ -s "$rest" ]]; then
    kubectl apply --request-timeout=5m -f "$rest"
  fi
  list_crds
  for crd in "${CRDS[@]}"; do
    kubectl wait --for=condition=Established "$crd" --timeout=3m >/dev/null
  done
  got="$(storage_version "$PRIMARY_CRD")"
  if [[ "$got" != "$expect" ]]; then
    log_err "Operator ${tag} stores ${got}. Expected ${expect}."
    return 1
  fi
}

wait_operator() {
  log_info "Waiting for the gerrit-operator rollout. Keystore generation can restart the pod several times."
  kubectl -n "$GERRIT_OPERATOR_NS" rollout status deploy/gerrit-operator --timeout=30m
  local i
  for ((i = 1; i <= 30; i++)); do
    if kubectl -n "$GERRIT_OPERATOR_NS" get svc gerrit-operator >/dev/null 2>&1; then
      return 0
    fi
    sleep 10
  done
  log_err "The gerrit-operator Service did not appear."
  return 1
}

wait_gerrit_pods() {
  local ns pods
  pods="$(kubectl get pods -A --field-selector=metadata.name=gerrit-0 -o jsonpath='{range .items[*]}{.metadata.namespace}{"\n"}{end}')" || return 1
  while IFS= read -r ns; do
    [[ -n "$ns" ]] || continue
    log_info "Waiting for gerrit-0 in ${ns} to be Ready on the current image."
    if ! kubectl -n "$ns" wait --for=condition=Ready pod/gerrit-0 --timeout=20m; then
      kubectl -n "$ns" logs gerrit-0 -c gerrit-init --tail=40 || true
      return 1
    fi
  done <<<"$pods"
}

rewrite_once() {
  local new="$1" crd plural obj ns name objects
  for crd in "${CRDS[@]}"; do
    plural="${crd#*/}"
    objects="$(kubectl get "$plural" -A -o jsonpath='{range .items[*]}{.metadata.namespace}/{.metadata.name}{"\n"}{end}')" || return 1
    while read -r obj; do
      [[ -n "$obj" ]] || continue
      ns="${obj%/*}"
      name="${obj#*/}"
      # Merge-patch an annotation. kubectl replace copies resourceVersion into
      # last-applied-configuration and the next Argo CD sync then fails.
      if [[ -n "$ns" ]]; then
        kubectl -n "$ns" patch "$plural" "$name" --type=merge \
          -p "{\"metadata\":{\"annotations\":{\"${STORAGE_ANNOTATION}\":\"${new}\"}}}" >/dev/null || return 1
      else
        kubectl patch "$plural" "$name" --type=merge \
          -p "{\"metadata\":{\"annotations\":{\"${STORAGE_ANNOTATION}\":\"${new}\"}}}" >/dev/null || return 1
      fi
    done <<<"$objects"
    kubectl patch "$crd" --subresource=status --type=merge \
      -p "{\"status\":{\"storedVersions\":[\"${new}\"]}}" >/dev/null || return 1
  done
}

rewrite_storage() {
  local new="$1" attempt listed extra
  log_info "Rewriting Gerrit objects to ${new}."
  for ((attempt = 1; attempt <= 8; attempt++)); do
    if rewrite_once "$new"; then
      local crd ok=true
      for crd in "${CRDS[@]}"; do
        listed="$(stored_versions "$crd")" || { ok=false; break; }
        extra="$(printf '%s\n' "$listed" | sed '/^$/d' | grep -v "^${new}$" || true)"
        if [[ -n "$extra" ]]; then
          log_warn "${crd} still stores ${extra}."
          ok=false
          break
        fi
      done
      if [[ "$ok" == true ]]; then
        return 0
      fi
    fi
    log_warn "Rewrite to ${new} failed (attempt ${attempt}). The operator webhook may still be starting."
    sleep 20
  done
  log_err "Could not rewrite Gerrit objects to ${new}."
  return 1
}

stored_version_is_served() {
  local crd stored spec
  for crd in "${CRDS[@]}"; do
    spec="$(spec_versions "$crd")"
    while IFS= read -r stored; do
      [[ -n "$stored" ]] || continue
      if ! echo "$spec" | grep -qx "$stored"; then
        log_err "${crd} stores ${stored}, and that version is not in the current definition. This walk cannot repair it."
        return 1
      fi
    done < <(stored_versions "$crd")
  done
}

align_stored_to_storage() {
  local storage crd stored needs=false found=false
  list_crds
  if [[ "${#CRDS[@]}" -eq 0 ]]; then
    log_err "Gerrit operator definitions disappeared during the walk."
    return 1
  fi
  for crd in "${CRDS[@]}"; do
    [[ "$crd" == "$PRIMARY_CRD" ]] && found=true
  done
  if [[ "$found" != true ]]; then
    log_err "Missing ${PRIMARY_CRD}."
    return 1
  fi
  stored_version_is_served
  storage="$(storage_version "$PRIMARY_CRD")"
  for crd in "${CRDS[@]}"; do
    if [[ "$(storage_version "$crd")" != "$storage" ]]; then
      log_err "Gerrit definitions do not share one storage version."
      return 1
    fi
    while IFS= read -r stored; do
      [[ -n "$stored" ]] || continue
      if [[ "$stored" != "$storage" ]]; then
        needs=true
      fi
    done < <(stored_versions "$crd")
  done
  if [[ "$needs" == true ]]; then
    rewrite_storage "$storage"
  fi
}

step_for_storage() {
  case "$1" in
    v1beta15)
      echo "c554aa3c427043d223a3e5078af4fdea3db296fc v0.1-811-gc554aa3c v1beta16"
      ;;
    v1beta16)
      echo "9cb5278d6bece05af9aae4f5f8717b1f096a4d6f v0.1-832-g9cb5278d v1beta17"
      ;;
    v1beta17)
      echo "fcfe8f33e280b3896e18de98daa3da6d0aa730c1 v0.1-838-gfcfe8f33 v1beta18"
      ;;
    *)
      return 1
      ;;
  esac
}

walk_storage() {
  local storage rev tag expect steps=0
  align_stored_to_storage
  storage="$(storage_version "$PRIMARY_CRD")"
  while [[ "$(version_number "$storage")" -lt "$(version_number "$TARGET_VERSION")" ]]; do
    steps=$((steps + 1))
    if [[ "$steps" -gt 5 ]]; then
      log_err "The operator walk did not reach ${TARGET_VERSION}."
      return 1
    fi
    if ! read -r rev tag expect < <(step_for_storage "$storage"); then
      log_err "No automatic operator step from storage version ${storage}."
      return 1
    fi
    ensure_helm
    apply_operator_chart "$rev" "$tag" "$expect"
    wait_operator
    wait_gerrit_pods
    align_stored_to_storage
    storage="$(storage_version "$PRIMARY_CRD")"
    if [[ "$storage" != "$expect" ]]; then
      log_err "Storage version is ${storage} after installing ${tag}. Expected ${expect}."
      return 1
    fi
  done
}

mark_indexes_not_ready() {
  local ns pods
  pods="$(gerrit_pods_on_311)" || return 1
  while IFS= read -r ns; do
    [[ -n "$ns" ]] || continue
    log_info "Marking Gerrit indexes not ready in ${ns} so gerrit-init rebuilds them offline on 3.14.2."
    kubectl -n "$ns" exec gerrit-0 -c gerrit -- df -h /var/gerrit || true
    kubectl -n "$ns" exec gerrit-0 -c gerrit -- sh -c '
      f=/var/gerrit/index/gerrit_index.config
      test -f "$f"
      for key in $(git config -f "$f" --name-only --get-regexp "^index\..*\.ready$"); do
        git config -f "$f" "$key" false
      done
      cat "$f"'
  done <<<"$pods"
}

main() {
  WORKDIR="$(mktemp -d)"
  PAUSED_FILE="$WORKDIR/paused-apps.txt"
  : >"$PAUSED_FILE"
  trap cleanup EXIT

  load_target
  if ! cluster_exists; then
    log_info "No existing GKE cluster ${CLUSTER} in ${PROJECT_ID} (${REGION}). A new cluster installs the Gerrit operator at ${TARGET_VERSION}."
    DONE=true
    exit 0
  fi

  ensure_kubectl
  connect_cluster
  list_crds
  if [[ "${#CRDS[@]}" -eq 0 ]]; then
    log_info "No Gerrit operator definitions on ${CLUSTER}. A new install uses ${TARGET_VERSION}."
    DONE=true
    exit 0
  fi

  local crd
  for crd in "${CRDS[@]}"; do
    log_info "${crd} stores $(stored_versions "$crd" | awk 'NF{printf "%s%s", sep, $0; sep=","} END{print ""}') (storage $(storage_version "$crd"))."
  done

  if already_current && ! needs_index_mark; then
    log_info "Gerrit operator API is already ${TARGET_VERSION}. Skipping migration."
    DONE=true
    exit 0
  fi

  log_info "Preparing this cluster for the Gerrit operator pins in gitops/values.yaml."
  pause_gerrit_apps || {
    resume_paused || true
    return 1
  }
  if ! already_current; then
    walk_storage
  fi
  if needs_index_mark; then
    mark_indexes_not_ready
  fi
  DONE=true
  log_info "Gerrit operator storage is ${TARGET_VERSION}. Argo CD can sync the 3.14.2 Gerrit image."
}

if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
  main "$@"
fi
