#!/bin/bash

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

# TAA-2415 experiment only (deleted before the PR).
#
# Stages build contexts from the local work tree and submits the desktop
# matrix to Cloud Build with cloudbuild-image.yaml. Without --yes it only
# prints the target and the gcloud commands (dry run); contexts are still
# staged under /tmp so the dry run checks them, and removed on exit.
#
# Usage:
#   submit-matrix.sh [options]
#
# Options:
#   --stages LIST           comma list of smoke,preflight,desktop,children,all
#                           (default: all = smoke,preflight,desktop,children)
#   --desktops LIST         comma list of openbox-tint2,xfce,kde,gnome-x11
#                           (default: all four)
#   --children LIST         comma list of android-studio,asfp (default: both)
#   --horizon-domain DOMAIN required for the desktop stage (or HORIZON_DOMAIN env)
#   --project ID            default: qwiklabs-asl-01-70821ac7741b
#   --region REGION         default: us-central1
#   --repo NAME             Artifact Registry repository (default: horizon-sdv)
#   --tag TAG               default: short HEAD SHA, plus -dirty if the tree is dirty
#   --base-tag TAG          tag of already pushed preflight/desktop images used as
#                           BASE_IMAGE when that stage is not part of this run
#                           (default: --tag)
#   --machine-type TYPE     default: E2_HIGHCPU_32
#   --disk-size GB          default: 500
#   --timeout DURATION      default: 4h
#   --install-antigravity-agent true|false   default: true
#   --max-parallel N        concurrent builds per stage (default: 4)
#   --poll-interval SECONDS default: 30
#   --yes                   really submit (default: dry run)
#   -h, --help
#
# Images (never the latest tag):
#   <region>-docker.pkg.dev/<project>/<repo>/ws-candidate/cloudbuild-smoke:<tag>
#   <region>-docker.pkg.dev/<project>/<repo>/ws-candidate/horizon-preflight:<tag>
#   <region>-docker.pkg.dev/<project>/<repo>/ws-candidate/horizon-desktop-<desktop>:<tag>
#   <region>-docker.pkg.dev/<project>/<repo>/cloud-ws-images/horizon-android-studio:<desktop>-<tag>
#   <region>-docker.pkg.dev/<project>/<repo>/cloud-ws-images/horizon-asfp:<desktop>-<tag>
#
# Examples:
#   submit-matrix.sh --horizon-domain example.com
#   submit-matrix.sh --stages smoke --yes
#   submit-matrix.sh --stages desktop,children --desktops kde,openbox-tint2 \
#     --horizon-domain example.com --yes

set -euo pipefail

readonly ALL_DESKTOPS=(openbox-tint2 xfce kde gnome-x11)
readonly ALL_CHILDREN=(android-studio asfp)
readonly TERMINAL_STATES=(SUCCESS FAILURE INTERNAL_ERROR TIMEOUT CANCELLED EXPIRED)

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(git -C "${HERE}" rev-parse --show-toplevel)"
IMAGES_DIR="${REPO_ROOT}/workloads/cloud-workstations/pipelines/workstation-images"
VALUES_FILE="${REPO_ROOT}/gitops/modules/cloud-workstations-module/argo-workflows/values.yaml"
CLOUDBUILD_CONFIG="${HERE}/cloudbuild-image.yaml"

PROJECT="qwiklabs-asl-01-70821ac7741b"
REGION="us-central1"
AR_REPO="horizon-sdv"
STAGES="all"
DESKTOPS_CSV="$(IFS=,; echo "${ALL_DESKTOPS[*]}")"
CHILDREN_CSV="$(IFS=,; echo "${ALL_CHILDREN[*]}")"
HORIZON_DOMAIN="${HORIZON_DOMAIN:-}"
TAG=""
BASE_TAG=""
MACHINE_TYPE="E2_HIGHCPU_32"
DISK_SIZE_GB="500"
TIMEOUT="4h"
INSTALL_ANTIGRAVITY_AGENT="true"
MAX_PARALLEL="4"
POLL_INTERVAL="30"
SUBMIT="false"

WORK_DIR=""
declare -A BUILD_DIR=()
declare -A BUILD_IMAGE=()
declare -A BUILD_ID=()
declare -A BUILD_STATUS=()
declare -A BUILD_DIGEST=()
BUILD_ORDER=()

usage() {
  sed -n '/^# Usage:/,/^set -euo pipefail/p' "${BASH_SOURCE[0]}" | sed '$d' | sed 's/^# \{0,1\}//'
}

die() {
  echo "ERROR: $*" >&2
  exit 1
}

cleanup() {
  if [[ -n "${WORK_DIR}" && -d "${WORK_DIR}" ]]; then
    rm -rf "${WORK_DIR}"
  fi
}

in_list() {
  local needle="${1}"
  shift
  local item
  for item in "$@"; do
    [[ "${item}" == "${needle}" ]] && return 0
  done
  return 1
}

stage_selected() {
  in_list "${1}" "${SELECTED_STAGES[@]}"
}

parse_args() {
  while [[ $# -gt 0 ]]; do
    case "${1}" in
      --stages) STAGES="${2:?--stages needs a value}"; shift 2 ;;
      --desktops) DESKTOPS_CSV="${2:?--desktops needs a value}"; shift 2 ;;
      --children) CHILDREN_CSV="${2:?--children needs a value}"; shift 2 ;;
      --horizon-domain) HORIZON_DOMAIN="${2:?--horizon-domain needs a value}"; shift 2 ;;
      --project) PROJECT="${2:?--project needs a value}"; shift 2 ;;
      --region) REGION="${2:?--region needs a value}"; shift 2 ;;
      --repo) AR_REPO="${2:?--repo needs a value}"; shift 2 ;;
      --tag) TAG="${2:?--tag needs a value}"; shift 2 ;;
      --base-tag) BASE_TAG="${2:?--base-tag needs a value}"; shift 2 ;;
      --machine-type) MACHINE_TYPE="${2:?--machine-type needs a value}"; shift 2 ;;
      --disk-size) DISK_SIZE_GB="${2:?--disk-size needs a value}"; shift 2 ;;
      --timeout) TIMEOUT="${2:?--timeout needs a value}"; shift 2 ;;
      --install-antigravity-agent) INSTALL_ANTIGRAVITY_AGENT="${2:?--install-antigravity-agent needs a value}"; shift 2 ;;
      --max-parallel) MAX_PARALLEL="${2:?--max-parallel needs a value}"; shift 2 ;;
      --poll-interval) POLL_INTERVAL="${2:?--poll-interval needs a value}"; shift 2 ;;
      --yes) SUBMIT="true"; shift ;;
      -h|--help) usage; exit 0 ;;
      *) die "unknown option: ${1} (see --help)" ;;
    esac
  done
}

validate_args() {
  local item

  IFS=, read -r -a SELECTED_STAGES <<< "${STAGES}"
  if in_list all "${SELECTED_STAGES[@]}"; then
    SELECTED_STAGES=(smoke preflight desktop children)
  fi
  for item in "${SELECTED_STAGES[@]}"; do
    in_list "${item}" smoke preflight desktop children || die "unknown stage: ${item}"
  done

  IFS=, read -r -a DESKTOPS <<< "${DESKTOPS_CSV}"
  for item in "${DESKTOPS[@]}"; do
    in_list "${item}" "${ALL_DESKTOPS[@]}" || die "unknown desktop: ${item} (allowed: ${ALL_DESKTOPS[*]})"
  done
  IFS=, read -r -a CHILDREN <<< "${CHILDREN_CSV}"
  for item in "${CHILDREN[@]}"; do
    in_list "${item}" "${ALL_CHILDREN[@]}" || die "unknown child: ${item} (allowed: ${ALL_CHILDREN[*]})"
  done

  [[ "${INSTALL_ANTIGRAVITY_AGENT}" == "true" || "${INSTALL_ANTIGRAVITY_AGENT}" == "false" ]] \
    || die "--install-antigravity-agent must be true or false"
  [[ "${DISK_SIZE_GB}" =~ ^[0-9]+$ ]] || die "--disk-size must be a number of GB"
  [[ "${MAX_PARALLEL}" =~ ^[1-9][0-9]*$ ]] || die "--max-parallel must be a positive integer"
  [[ "${POLL_INTERVAL}" =~ ^[1-9][0-9]*$ ]] || die "--poll-interval must be a positive integer"

  if [[ -z "${TAG}" ]]; then
    TAG="$(git -C "${REPO_ROOT}" rev-parse --short HEAD)"
    if [[ -n "$(git -C "${REPO_ROOT}" status --porcelain)" ]]; then
      TAG="${TAG}-dirty"
    fi
  fi
  BASE_TAG="${BASE_TAG:-${TAG}}"
  for item in "${TAG}" "${BASE_TAG}"; do
    [[ "${item}" =~ ^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$ ]] || die "invalid image tag: ${item}"
    [[ "${item}" != "latest" ]] || die "the latest tag is reserved; pick another tag"
  done

  if stage_selected desktop && [[ -z "${HORIZON_DOMAIN}" ]]; then
    die "the desktop stage needs --horizon-domain DOMAIN (or HORIZON_DOMAIN in the environment); there is no default"
  fi

  # gcloud builds submit expects e2-highcpu-32 style names.
  MACHINE_TYPE_FLAG="$(echo "${MACHINE_TYPE}" | tr '[:upper:]_' '[:lower:]-')"

  AR_PREFIX="${REGION}-docker.pkg.dev/${PROJECT}/${AR_REPO}"
  CANDIDATE_PREFIX="${AR_PREFIX}/ws-candidate"
  CHILD_PREFIX="${AR_PREFIX}/cloud-ws-images"
}

# Reads buildDefaults.<key> from the Argo values file.
read_build_default() {
  local key="${1}"
  local value=""
  if python3 -c 'import yaml' >/dev/null 2>&1; then
    value="$(python3 - "${VALUES_FILE}" "${key}" <<'PY'
import sys
import yaml

with open(sys.argv[1], encoding="utf-8") as fh:
    data = yaml.safe_load(fh) or {}
value = (data.get("buildDefaults") or {}).get(sys.argv[2], "")
print("" if value is None else value)
PY
)"
  else
    value="$(awk -v key="${key}" '
      /^buildDefaults:[[:space:]]*$/ { in_block = 1; next }
      in_block && /^[^[:space:]#]/ { in_block = 0 }
      in_block && $1 == key ":" {
        sub(/^[^:]*:[[:space:]]*/, "")
        sub(/[[:space:]]+#.*$/, "")
        gsub(/^["\047]|["\047]$/, "")
        print
        exit
      }' "${VALUES_FILE}")"
  fi
  [[ -n "${value}" ]] || die "buildDefaults.${key} not found in ${VALUES_FILE}"
  printf '%s' "${value}"
}

load_build_defaults() {
  ANTIGRAVITY_2_VERSION="$(read_build_default antigravity2Version)"
  ANTIGRAVITY_2_TARBALL_URL="$(read_build_default antigravity2TarballUrl)"
  ANTIGRAVITY_2_TARBALL_SHA256="$(read_build_default antigravity2TarballSha256)"
}

declared_args() {
  awk 'toupper($1) == "ARG" { sub(/=.*/, "", $2); print $2 }' "${1}" | sort -u
}

# Copies an image dir into <stage>/context, following symlinks like the Argo
# stage-image-context step, and optionally adds common-utils.
stage_context() {
  local dest="${1}"
  local src="${2}"
  local with_utils="${3:-false}"
  local excludes=(--exclude=node_modules --exclude=.git --exclude=dist)

  [[ -f "${src}/Dockerfile" ]] || die "no Dockerfile in ${src}"
  mkdir -p "${dest}/context"
  tar -C "${src}" "${excludes[@]}" -chf - . | tar -C "${dest}/context" -xf -
  if [[ "${with_utils}" == "true" ]]; then
    mkdir -p "${dest}/context/common-utils"
    tar -C "${IMAGES_DIR}/common-utils" "${excludes[@]}" -chf - . \
      | tar -C "${dest}/context/common-utils" -xf -
    [[ ! -L "${dest}/context/common-utils/antigravity/README.md" ]] \
      || die "common-utils/antigravity/README.md is still a symlink in ${dest}"
  fi
  if find "${dest}/context" -name node_modules -print -quit | grep -q .; then
    die "node_modules leaked into ${dest}/context"
  fi
  # Match the modes of a git checkout (as Argo and Jenkins build from); a
  # restrictive local umask would otherwise leak 0770/0660 into the image.
  chmod -R u+rwX,go+rX,go-w "${dest}/context"
  # An explicit .gcloudignore stops gcloud from generating one from a
  # .gitignore (horizon-gnome's ignores common-utils/).
  printf '%s\n' '.gcloudignore' '**/node_modules/' '**/.git/' > "${dest}/.gcloudignore"
}

# Writes build-args.txt with only the ARGs the Dockerfile declares, so an
# arg renamed by the desktop layer shows up here instead of being ignored by
# docker with a warning.
write_build_args() {
  local dest="${1}"
  shift
  local -a required=()
  local -a pairs=()
  while [[ $# -gt 0 && "${1}" != "--" ]]; do
    required+=("${1}")
    shift
  done
  [[ "${1:-}" == "--" ]] && shift
  pairs=("$@")

  local declared
  declared="$(declared_args "${dest}/context/Dockerfile")"
  local name pair
  for name in "${required[@]}"; do
    grep -qx "${name}" <<< "${declared}" \
      || die "$(basename "${dest}"): Dockerfile does not declare required ARG ${name}"
  done
  : > "${dest}/build-args.txt"
  for pair in "${pairs[@]}"; do
    name="${pair%%=*}"
    if grep -qx "${name}" <<< "${declared}"; then
      printf '%s\n' "${pair}" >> "${dest}/build-args.txt"
    else
      echo "  note: $(basename "${dest}") Dockerfile does not declare ${name}; not passed"
    fi
  done
}

prepare_build() {
  local label="${1}"
  local image="${2}"
  BUILD_DIR["${label}"]="${WORK_DIR}/${label}"
  BUILD_IMAGE["${label}"]="${image}"
  BUILD_STATUS["${label}"]="PENDING"
  BUILD_ORDER+=("${label}")
}

prepare_smoke() {
  local label="smoke"
  local dest="${WORK_DIR}/${label}"
  mkdir -p "${dest}/context"
  cat > "${dest}/context/Dockerfile" <<'EOF'
FROM alpine:3.20
COPY smoke.txt /smoke.txt
EOF
  echo "taa-2415 cloud build smoke ${TAG}" > "${dest}/context/smoke.txt"
  : > "${dest}/build-args.txt"
  printf '%s\n' '.gcloudignore' > "${dest}/.gcloudignore"
  prepare_build "${label}" "${CANDIDATE_PREFIX}/cloudbuild-smoke:${TAG}"
}

prepare_preflight() {
  local label="preflight"
  local dest="${WORK_DIR}/${label}"
  stage_context "${dest}" "${IMAGES_DIR}/horizon-preflight"
  [[ -f "${dest}/context/docs/privacy_notice.md" ]] || die "preflight context lacks docs/privacy_notice.md"
  write_build_args "${dest}" -- PREFLIGHT_WEB_REPO= PREFLIGHT_WEB_DIR=
  prepare_build "${label}" "${CANDIDATE_PREFIX}/horizon-preflight:${TAG}"
}

preflight_ref() {
  local tag="${BASE_TAG}"
  stage_selected preflight && tag="${TAG}"
  echo "${CANDIDATE_PREFIX}/horizon-preflight:${tag}"
}

desktop_ref() {
  local desktop="${1}"
  local tag="${BASE_TAG}"
  stage_selected desktop && tag="${TAG}"
  echo "${CANDIDATE_PREFIX}/horizon-desktop-${desktop}:${tag}"
}

prepare_desktop() {
  local desktop="${1}"
  local label="desktop-${desktop}"
  local dest="${WORK_DIR}/${label}"
  [[ -d "${IMAGES_DIR}/horizon-desktop" ]] || die "${IMAGES_DIR}/horizon-desktop does not exist yet"
  stage_context "${dest}" "${IMAGES_DIR}/horizon-desktop" true
  write_build_args "${dest}" DESKTOP BASE_IMAGE -- \
    "DESKTOP=${desktop}" \
    "BASE_IMAGE=$(preflight_ref)" \
    "HORIZON_DOMAIN=${HORIZON_DOMAIN}" \
    "GOOGLE_CLOUD_PROJECT=${PROJECT}" \
    "GCP_REGION=${REGION}" \
    "CWS_BASE_IMAGE_TAG=latest" \
    "INSTALL_ANTIGRAVITY_AGENT=${INSTALL_ANTIGRAVITY_AGENT}" \
    "ANTIGRAVITY_2_VERSION=${ANTIGRAVITY_2_VERSION}" \
    "ANTIGRAVITY_2_TARBALL_URL=${ANTIGRAVITY_2_TARBALL_URL}" \
    "ANTIGRAVITY_2_TARBALL_SHA256=${ANTIGRAVITY_2_TARBALL_SHA256}"
  prepare_build "${label}" "${CANDIDATE_PREFIX}/horizon-desktop-${desktop}:${TAG}"
}

prepare_child() {
  local child="${1}"
  local desktop="${2}"
  local label="${child}-${desktop}"
  local dest="${WORK_DIR}/${label}"
  stage_context "${dest}" "${IMAGES_DIR}/horizon-${child}"
  # Same args the Argo cws-image-build template passes; undeclared ones are
  # dropped by write_build_args (android-studio only declares BASE_IMAGE).
  write_build_args "${dest}" BASE_IMAGE -- \
    "BASE_IMAGE=$(desktop_ref "${desktop}")" \
    "HORIZON_DOMAIN=${HORIZON_DOMAIN}" \
    "GOOGLE_CLOUD_PROJECT=${PROJECT}" \
    "GCP_REGION=${REGION}"
  prepare_build "${label}" "${CHILD_PREFIX}/horizon-${child}:${desktop}-${TAG}"
}

print_target() {
  local account="unknown"
  if command -v gcloud >/dev/null 2>&1; then
    account="$(gcloud config get-value account 2>/dev/null || true)"
  fi
  echo "=== TAA-2415 matrix target ==="
  echo "Mode:            $([[ "${SUBMIT}" == "true" ]] && echo SUBMIT || echo "DRY RUN (add --yes to submit)")"
  echo "gcloud account:  ${account:-unknown}"
  echo "Project:         ${PROJECT}"
  echo "Region:          ${REGION}"
  echo "Registry:        ${AR_PREFIX}"
  echo "  candidates:    ${CANDIDATE_PREFIX}/"
  echo "  children:      ${CHILD_PREFIX}/"
  echo "Machine type:    ${MACHINE_TYPE} (gcloud: ${MACHINE_TYPE_FLAG})"
  echo "Disk size:       ${DISK_SIZE_GB} GB"
  echo "Timeout:         ${TIMEOUT}"
  echo "Stages:          ${SELECTED_STAGES[*]}"
  echo "Desktops:        ${DESKTOPS[*]}"
  echo "Children:        ${CHILDREN[*]}"
  echo "Tag:             ${TAG} (base tag for unbuilt layers: ${BASE_TAG})"
  echo "Horizon domain:  ${HORIZON_DOMAIN:-<not set>}"
  echo "Antigravity:     install=${INSTALL_ANTIGRAVITY_AGENT} version=${ANTIGRAVITY_2_VERSION:-n/a}"
  echo "Images:"
  local label
  for label in "${BUILD_ORDER[@]}"; do
    printf '  %-28s %s\n' "${label}" "${BUILD_IMAGE[${label}]}"
  done
  echo
}

submit_cmd() {
  local label="${1}"
  SUBMIT_CMD=(gcloud builds submit "${BUILD_DIR[${label}]}"
    --project="${PROJECT}"
    --region="${REGION}"
    --config="${CLOUDBUILD_CONFIG}"
    --substitutions="_IMAGE_URI=${BUILD_IMAGE[${label}]},_LABEL=${label}"
    --machine-type="${MACHINE_TYPE_FLAG}"
    --disk-size="${DISK_SIZE_GB}GB"
    --timeout="${TIMEOUT}"
    --async
    '--format=value(id)')
}

describe_field() {
  gcloud builds describe "${1}" --project="${PROJECT}" --region="${REGION}" --format="value(${2})"
}

# Submits the given builds with at most MAX_PARALLEL running, waits for all,
# and returns non-zero if any of them did not succeed.
run_builds() {
  local -a pending=("$@")
  local -a running=()
  local label status failed=0

  if [[ "${SUBMIT}" != "true" ]]; then
    for label in "${pending[@]}"; do
      submit_cmd "${label}"
      echo "[dry-run] ${label}: build-args.txt:"
      sed 's/^/    /' "${BUILD_DIR[${label}]}/build-args.txt"
      echo "[dry-run] $(printf '%q ' "${SUBMIT_CMD[@]}")"
      BUILD_STATUS["${label}"]="DRY_RUN"
    done
    return 0
  fi

  while [[ ${#pending[@]} -gt 0 || ${#running[@]} -gt 0 ]]; do
    while [[ ${#pending[@]} -gt 0 && ${#running[@]} -lt ${MAX_PARALLEL} ]]; do
      label="${pending[0]}"
      pending=("${pending[@]:1}")
      submit_cmd "${label}"
      echo "Submitting ${label} -> ${BUILD_IMAGE[${label}]}"
      BUILD_ID["${label}"]="$("${SUBMIT_CMD[@]}" | tail -n 1)"
      [[ -n "${BUILD_ID[${label}]}" ]] || die "no build id returned for ${label}"
      BUILD_STATUS["${label}"]="QUEUED"
      echo "  build ${BUILD_ID[${label}]}: $(describe_field "${BUILD_ID[${label}]}" logUrl)"
      running+=("${label}")
    done

    sleep "${POLL_INTERVAL}"
    local -a still=()
    for label in "${running[@]}"; do
      status="$(describe_field "${BUILD_ID[${label}]}" status || echo UNKNOWN)"
      if [[ "${status}" != "${BUILD_STATUS[${label}]}" ]]; then
        echo "$(date -u +%H:%M:%S) ${label}: ${status}"
      fi
      BUILD_STATUS["${label}"]="${status}"
      if in_list "${status}" "${TERMINAL_STATES[@]}"; then
        if [[ "${status}" == "SUCCESS" ]]; then
          BUILD_DIGEST["${label}"]="$(describe_field "${BUILD_ID[${label}]}" 'results.images[0].digest' || true)"
        else
          failed=1
        fi
      else
        still+=("${label}")
      fi
    done
    running=("${still[@]+"${still[@]}"}")
  done
  return "${failed}"
}

print_summary() {
  local label
  echo
  echo "=== Summary (tag ${TAG}) ==="
  for label in "${BUILD_ORDER[@]}"; do
    printf '%-28s %-14s %s%s\n' "${label}" "${BUILD_STATUS[${label}]}" \
      "${BUILD_IMAGE[${label}]}" "${BUILD_DIGEST[${label}]:+ @${BUILD_DIGEST[${label}]}}"
  done
}

main() {
  parse_args "$@"
  validate_args
  command -v gcloud >/dev/null 2>&1 || [[ "${SUBMIT}" != "true" ]] || die "gcloud is required to submit"
  [[ -f "${CLOUDBUILD_CONFIG}" ]] || die "missing ${CLOUDBUILD_CONFIG}"

  if stage_selected desktop; then
    load_build_defaults
  fi

  WORK_DIR="$(mktemp -d /tmp/taa-2415-matrix.XXXXXX)"
  trap cleanup EXIT

  local desktop child
  stage_selected smoke && prepare_smoke
  stage_selected preflight && prepare_preflight
  if stage_selected desktop; then
    for desktop in "${DESKTOPS[@]}"; do prepare_desktop "${desktop}"; done
  fi
  if stage_selected children; then
    for desktop in "${DESKTOPS[@]}"; do
      for child in "${CHILDREN[@]}"; do prepare_child "${child}" "${desktop}"; done
    done
  fi

  print_target

  local rc=0
  if stage_selected smoke; then
    run_builds smoke || { print_summary; die "smoke build failed; check Cloud Build permissions and org policy"; }
  fi
  if stage_selected preflight; then
    run_builds preflight || { print_summary; die "preflight build failed"; }
  fi

  local -a ok_desktops=("${DESKTOPS[@]}")
  if stage_selected desktop; then
    local -a labels=()
    for desktop in "${DESKTOPS[@]}"; do labels+=("desktop-${desktop}"); done
    run_builds "${labels[@]}" || rc=1
    ok_desktops=()
    for desktop in "${DESKTOPS[@]}"; do
      case "${BUILD_STATUS[desktop-${desktop}]}" in
        SUCCESS|DRY_RUN) ok_desktops+=("${desktop}") ;;
        *) echo "Dropping children of ${desktop}: desktop build ${BUILD_STATUS[desktop-${desktop}]}" ;;
      esac
    done
  fi

  if stage_selected children && [[ ${#ok_desktops[@]} -gt 0 ]]; then
    local -a labels=()
    for desktop in "${ok_desktops[@]}"; do
      for child in "${CHILDREN[@]}"; do labels+=("${child}-${desktop}"); done
    done
    run_builds "${labels[@]}" || rc=1
  fi

  print_summary
  return "${rc}"
}

main "$@"
