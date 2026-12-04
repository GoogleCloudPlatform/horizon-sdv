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
# Builds, uploads and checks the Gerrit plugins served by gerrit-plugin-mirror.
# The plugins and their sha1 are listed in gerrit.plugins.mirrored of
# gitops/apps/gerrit/values.yaml. The JARs live in the private bucket
# gs://<project>-gerrit-plugins, which the root Argo CD application creates.
#
#   build   Build each plugin from pinned Apache 2.0 sources in a container and
#           compare its sha1 with values.yaml.
#   upload  Upload the built JARs (or --file) to the bucket. An object that
#           already exists is never overwritten.
#   check   Check that every listed object is in the bucket with its sha1.

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/../../.." && pwd)"
VALUES_FILE="${REPO_ROOT}/gitops/apps/gerrit/values.yaml"

# Build environment. Pinned so that a rebuild gives the sha1 in values.yaml.
BUILD_IMAGE="eclipse-temurin:21-jdk@sha256:8ad118b146aa92da815b576441acd6b42b38236797ad0b6edc8c200b85bb0734"
BAZELISK_URL="https://github.com/bazelbuild/bazelisk/releases/download/v1.25.0/bazelisk-linux-amd64"
BAZELISK_SHA256="fd8fdff418a1758887520fa42da7e6ae39aefc788cf5e7f7bb8db6934d279fc4"

# Sources of each plugin: Gerrit tree, plugin, and the modules it builds against.
# zookeeper-refdb has no Apache 2.0 branch newer than stable-3.12.
ZOOKEEPER_REFDB_GERRIT_COMMIT="c1761b65b6665460487eee7378c21bd3d325d68a"
ZOOKEEPER_REFDB_COMMIT="04b3cb44776593a54a504da59e6e5c63592a2b81"
ZOOKEEPER_REFDB_GLOBAL_REFDB_COMMIT="dfca5ff2654b5fbcba7e670a91f6580049442765"

GREEN='\033[0;32m'
YELLOW='\033[1;33m'
RED='\033[0;31m'
NC='\033[0m'

log_info() { echo -e "${GREEN}[INFO] $1${NC}"; }
log_warn() { echo -e "${YELLOW}[WARN] $1${NC}"; }
log_err() { echo -e "${RED}[ERROR] $1${NC}" >&2; }

usage() {
  cat <<EOF

Usage: $(basename "$0") <command> [options]

Commands:
  build    Build the mirrored plugins and compare their sha1 with values.yaml
  upload   Upload the built plugins to gs://<project>-gerrit-plugins
  check    Check that every mirrored plugin is in the bucket with its sha1
  list     Show the mirrored plugins listed in values.yaml

Options:
  -p, --project ID     GCP project (default: the gcloud configured project)
  -b, --bucket NAME    Bucket (default: <project>-gerrit-plugins)
  -o, --out DIR        Build directory, outside the repository
                       (default: ~/.cache/horizon-sdv/gerrit-plugins)
  -n, --name PLUGIN    Only this plugin (default: all mirrored plugins)
  -f, --file PATH      upload: upload this JAR instead of the build output;
                       requires --name
  -h, --help           Help message

Examples:
  $(basename "$0") build
  $(basename "$0") upload --project my-project
  $(basename "$0") check --project my-project

EOF
  exit "${1:-0}"
}

# Prints "<name> <object> <sha1>" for each entry of gerrit.plugins.mirrored.
mirrored_plugins() {
  awk '
    /^    mirrored:/ { in_list = 1; next }
    in_list && NF && $1 !~ /^#/ && match($0, /[^ ]/) && RSTART <= 5 { in_list = 0 }
    in_list && $1 == "-" && $2 == "name:" { name = $3 }
    in_list && $1 == "object:" { object = $2 }
    in_list && $1 == "sha1:" { print name, object, $2 }
  ' "${VALUES_FILE}"
}

selected_plugins() {
  local found=0
  while read -r name object sha1; do
    if [[ -z "${PLUGIN}" || "${PLUGIN}" == "${name}" ]]; then
      echo "${name} ${object} ${sha1}"
      found=1
    fi
  done < <(mirrored_plugins)
  if [[ "${found}" -eq 0 ]]; then
    log_err "No mirrored plugin ${PLUGIN:-at all} in ${VALUES_FILE}"
    exit 1
  fi
}

sha1_of() {
  sha1sum "$1" | cut -d ' ' -f 1
}

require() {
  local tool
  for tool in "$@"; do
    if ! command -v "${tool}" >/dev/null 2>&1; then
      log_err "${tool} is required"
      exit 1
    fi
  done
}

resolve_bucket() {
  if ! gcloud auth print-access-token >/dev/null 2>&1; then
    log_err "gcloud has no valid login. Run: gcloud auth login"
    exit 1
  fi
  if [[ -z "${BUCKET}" ]]; then
    if [[ -z "${PROJECT}" ]]; then
      PROJECT="$(gcloud config get-value project 2>/dev/null || true)"
    fi
    if [[ -z "${PROJECT}" ]]; then
      log_err "No project. Pass --project or run: gcloud config set project <id>"
      exit 1
    fi
    BUCKET="${PROJECT}-gerrit-plugins"
  fi
  if ! gcloud storage buckets describe "gs://${BUCKET}" --format='value(name)' >/dev/null 2>&1; then
    log_err "Bucket gs://${BUCKET} not found or not readable. Argo CD creates it from the root application; wait for the sync, then run again."
    exit 1
  fi
}

# Writes the in-container build steps of zookeeper-refdb.
write_zookeeper_refdb_build() {
  cat >"$1" <<EOF
#!/bin/bash
set -euo pipefail
cd /work/src
if [ ! -d gerrit ]; then
  git clone -q --filter=blob:none --no-checkout https://gerrit.googlesource.com/gerrit
fi
git -C gerrit checkout -q ${ZOOKEEPER_REFDB_GERRIT_COMMIT}
git -C gerrit submodule update -q --init --recursive --filter=blob:none
cd gerrit/plugins
[ -d zookeeper-refdb ] || git clone -q --filter=blob:none --no-checkout https://gerrit.googlesource.com/plugins/zookeeper-refdb
git -C zookeeper-refdb checkout -q ${ZOOKEEPER_REFDB_COMMIT}
[ -d global-refdb ] || git clone -q --filter=blob:none --no-checkout https://gerrit.googlesource.com/modules/global-refdb
git -C global-refdb checkout -q ${ZOOKEEPER_REFDB_GLOBAL_REFDB_COMMIT}
ln -sf zookeeper-refdb/external_plugin_deps.bzl .
cd ..
bazelisk build plugins/zookeeper-refdb
rm -f /work/zookeeper-refdb.jar
python3 /work/repack.py bazel-bin/plugins/zookeeper-refdb/zookeeper-refdb.jar /work/zookeeper-refdb.jar
unzip -p /work/zookeeper-refdb.jar META-INF/MANIFEST.MF | grep -E "Implementation-Version|Gerrit-ApiVersion"
EOF
  chmod +x "$1"
}

# Writes the JAR repack step. Gerrit's gerrit_plugin rule touches every entry
# with the build time and zips in directory order, so the same sources give a
# different sha1 on every build. The repack keeps the content and sets a fixed
# time, mode and order.
write_repack() {
  cat >"$1" <<'EOF'
import sys
import zipfile

src, dst = sys.argv[1], sys.argv[2]
first = ["META-INF/", "META-INF/MANIFEST.MF"]
with zipfile.ZipFile(src) as zin:
    names = zin.namelist()
    order = [n for n in first if n in names] + sorted(n for n in names if n not in first)
    with zipfile.ZipFile(dst, "w") as zout:
        for name in order:
            entry = zipfile.ZipInfo(name, date_time=(1980, 1, 1, 0, 0, 0))
            entry.create_system = 3
            if name.endswith("/"):
                entry.external_attr = (0o40755 << 16) | 0x10
                entry.compress_type = zipfile.ZIP_STORED
                zout.writestr(entry, b"")
            else:
                entry.external_attr = 0o644 << 16
                entry.compress_type = zipfile.ZIP_DEFLATED
                zout.writestr(entry, zin.read(name), compresslevel=9)
EOF
}

build_plugin() {
  local name="$1" object="$2" expected="$3" steps
  steps="${OUT_DIR}/build-${name}.sh"
  case "${name}" in
    zookeeper-refdb) write_zookeeper_refdb_build "${steps}" ;;
    *)
      log_err "No build recipe for ${name}. Add one to $(basename "$0"), or upload a JAR with --file."
      exit 1
      ;;
  esac
  write_repack "${OUT_DIR}/repack.py"
  mkdir -p "${OUT_DIR}/src" "${OUT_DIR}/home"
  log_info "Building ${name} in ${BUILD_IMAGE%@*} (a first build takes several minutes)"
  # Tools are installed as root, then the build runs as the calling user so that
  # the build directory stays owned by that user.
  docker run --rm -v "${OUT_DIR}:/work" \
    -e HOST_UID="$(id -u)" -e HOST_GID="$(id -g)" \
    -e BAZELISK_URL="${BAZELISK_URL}" -e BAZELISK_SHA256="${BAZELISK_SHA256}" \
    -e STEPS="/work/$(basename "${steps}")" \
    "${BUILD_IMAGE}" bash -c '
      set -euo pipefail
      apt-get update -qq
      DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends \
        git python3 python-is-python3 zip unzip curl ca-certificates build-essential >/dev/null
      curl -fsSL -o /usr/local/bin/bazelisk "${BAZELISK_URL}"
      echo "${BAZELISK_SHA256}  /usr/local/bin/bazelisk" | sha256sum -c --quiet
      chmod +x /usr/local/bin/bazelisk
      user="$(getent passwd "${HOST_UID}" | cut -d: -f1 || true)"
      if [ -z "${user}" ]; then
        groupadd -o -g "${HOST_GID}" builder
        useradd -o -u "${HOST_UID}" -g "${HOST_GID}" -M -d /work/home builder
        user=builder
      fi
      su "${user}" -c "HOME=/work/home USER=${user} ${STEPS}"
    '
  local actual
  actual="$(sha1_of "${OUT_DIR}/${name}.jar")"
  if [[ "${actual}" != "${expected}" ]]; then
    log_err "${name}: built sha1 ${actual}, values.yaml expects ${expected} for ${object}"
    exit 1
  fi
  log_info "${name}: ${OUT_DIR}/${name}.jar, sha1 ${actual}, matches values.yaml"
}

cmd_build() {
  require docker sha1sum
  mkdir -p "${OUT_DIR}"
  OUT_DIR="$(cd "${OUT_DIR}" && pwd)"
  while read -r name object sha1; do
    build_plugin "${name}" "${object}" "${sha1}"
  done < <(selected_plugins)
}

# Prints the sha1 of a bucket object, or nothing when it does not exist.
remote_sha1() {
  local tmp
  tmp="$(mktemp)"
  if gcloud storage cp --quiet "gs://${BUCKET}/$1" "${tmp}" >/dev/null 2>&1; then
    sha1_of "${tmp}"
  fi
  rm -f "${tmp}"
}

cmd_upload() {
  require gcloud sha1sum
  if [[ -n "${FILE}" && -z "${PLUGIN}" ]]; then
    log_err "--file requires --name"
    exit 1
  fi
  resolve_bucket
  local failed=0 name object expected jar actual existing
  while read -r name object expected; do
    jar="${FILE:-${OUT_DIR}/${name}.jar}"
    if [[ ! -f "${jar}" ]]; then
      log_err "${name}: ${jar} not found. Run the build command first, or pass --file."
      failed=1
      continue
    fi
    actual="$(sha1_of "${jar}")"
    if [[ "${actual}" != "${expected}" ]]; then
      log_err "${name}: ${jar} has sha1 ${actual}, values.yaml expects ${expected}. Not uploaded."
      failed=1
      continue
    fi
    existing="$(remote_sha1 "${object}")"
    if [[ "${existing}" == "${expected}" ]]; then
      log_info "${name}: gs://${BUCKET}/${object} is already there"
      continue
    fi
    if [[ -n "${existing}" ]]; then
      log_err "${name}: gs://${BUCKET}/${object} exists with sha1 ${existing} and is not overwritten. If no Gerrit has started with it, delete it with: gcloud storage rm gs://${BUCKET}/${object}"
      failed=1
      continue
    fi
    gcloud storage cp --quiet --no-clobber "${jar}" "gs://${BUCKET}/${object}"
    log_info "${name}: uploaded gs://${BUCKET}/${object}"
  done < <(selected_plugins)
  return "${failed}"
}

cmd_check() {
  require gcloud sha1sum
  resolve_bucket
  local failed=0 name object expected existing
  while read -r name object expected; do
    existing="$(remote_sha1 "${object}")"
    if [[ -z "${existing}" ]]; then
      log_err "${name}: gs://${BUCKET}/${object} is missing"
      failed=1
    elif [[ "${existing}" != "${expected}" ]]; then
      log_err "${name}: gs://${BUCKET}/${object} has sha1 ${existing}, values.yaml expects ${expected}"
      failed=1
    else
      log_info "${name}: gs://${BUCKET}/${object} OK (sha1 ${expected})"
    fi
  done < <(selected_plugins)
  if [[ "${failed}" -ne 0 ]]; then
    log_warn "gerrit-plugin-mirror does not start until every object is present with its sha1."
  fi
  return "${failed}"
}

COMMAND="${1:-}"
[[ -n "${COMMAND}" ]] || usage 1
shift

PROJECT=""
BUCKET=""
OUT_DIR="${XDG_CACHE_HOME:-${HOME}/.cache}/horizon-sdv/gerrit-plugins"
PLUGIN=""
FILE=""
while [[ $# -gt 0 ]]; do
  case "$1" in
    -p | --project) PROJECT="$2"; shift 2 ;;
    -b | --bucket) BUCKET="$2"; shift 2 ;;
    -o | --out) OUT_DIR="$2"; shift 2 ;;
    -n | --name) PLUGIN="$2"; shift 2 ;;
    -f | --file) FILE="$2"; shift 2 ;;
    -h | --help) usage 0 ;;
    *) log_err "Unknown option $1"; usage 1 ;;
  esac
done

case "${COMMAND}" in
  build) cmd_build ;;
  upload) cmd_upload ;;
  check) cmd_check ;;
  list) mirrored_plugins ;;
  -h | --help) usage 0 ;;
  *) log_err "Unknown command ${COMMAND}"; usage 1 ;;
esac
