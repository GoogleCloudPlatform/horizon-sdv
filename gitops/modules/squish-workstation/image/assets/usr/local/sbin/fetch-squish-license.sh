#!/bin/bash

# Copyright (c) 2026 The Qt Company Ltd., All Rights Reserved.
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

# Writes the Squish license key from Secret Manager to ~/.squish-license of the workstation user.
# Run by squish-license.service after permit-traffic.service: during /etc/workstation-startup.d the boot firewall
# still drops all non-loopback input, so Secret Manager cannot be reached from there.

set -euo pipefail

# shellcheck disable=SC1091
source "/google/scripts/common.sh"

_HOME_DIR="/home/${WORKSTATION_USER}"
_QT_DIR="/opt/qt"
_SQUISH_GCP_LICENSE_SECRET_NAME=".squish-gcp-license-secret"
_SQUISH_LICENSE_NAME=".squish-license"
_ATTEMPTS=10
_METADATA_URL="http://metadata.google.internal/computeMetadata/v1/project/project-id"

# systemd does not inherit GOOGLE_CLOUD_PROJECT (start_systemd.sh propagates only ENABLE_*, DEFAULT_*, GCP_REGION),
# so fall back to the metadata server.
squish_project_id() {
  if [[ -n "${GOOGLE_CLOUD_PROJECT:-}" ]]; then
    printf '%s' "${GOOGLE_CLOUD_PROJECT}"
    return 0
  fi
  curl -fsS --retry 5 --retry-connrefused --connect-timeout 5 --max-time 30 \
    -H 'Metadata-Flavor: Google' "${_METADATA_URL}"
}

squish_fetch_license_key() {
  local secret project key attempt
  secret="$(cat "${_QT_DIR}/${_SQUISH_GCP_LICENSE_SECRET_NAME}")"
  project="$(squish_project_id)"
  if [[ -z "${project}" ]]; then
    log "ERROR: cannot determine the GCP project."
    return 1
  fi

  key=""
  for attempt in $(seq 1 "${_ATTEMPTS}"); do
    if key="$(gcloud secrets versions access latest --secret="${secret}" --project="${project}" --quiet)"; then
      break
    fi
    log "Reading Secret Manager secret ${secret} failed (attempt ${attempt}/${_ATTEMPTS}); retrying in 10s..."
    key=""
    sleep 10
  done
  if [[ -z "${key}" ]]; then
    log "ERROR: Squish license key from Secret Manager secret ${secret} (project ${project}) is missing or empty."
    return 1
  fi

  # The key goes to jq on stdin, never as an argument (would be visible in the process list).
  rm -f "${_HOME_DIR}/${_SQUISH_LICENSE_NAME}"
  (
    umask 077
    set -o noclobber
    printf '%s' "${key}" | jq -Rs '{format: "local", key: .}' > "${_HOME_DIR}/${_SQUISH_LICENSE_NAME}"
  )
  chown -h "${WORKSTATION_USER}:" "${_HOME_DIR}/${_SQUISH_LICENSE_NAME}"
  chmod 0600 "${_HOME_DIR}/${_SQUISH_LICENSE_NAME}"
  log "Squish license written to ${_HOME_DIR}/${_SQUISH_LICENSE_NAME}."
}

main() {
  squish_fetch_license_key
}

if [[ "${BASH_SOURCE[0]}" == "${0}" ]]; then
  main "$@"
fi
