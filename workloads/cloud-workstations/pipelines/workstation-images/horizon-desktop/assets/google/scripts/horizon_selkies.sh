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

# Streams the X display to the browser. nginx (horizon-preflight) proxies
# BACKEND_PROXY_PATH to SELKIES_HOST:SELKIES_PORT; Selkies must serve the same
# subfolder. Authentication is done by the Cloud Workstations proxy, so Selkies'
# own basic auth stays off.

set -euo pipefail

# shellcheck source=/dev/null
source /google/scripts/common.sh
# shellcheck source=/dev/null
source /google/scripts/desktop_utils.sh

main() {
  local subfolder="${BACKEND_PROXY_PATH:-/selkies/}"
  subfolder="${subfolder%/}"

  wait_for_display 60

  # NVENC needs libnvidia-encode from the driver mount, which 005_setup-nvidia.sh
  # registers with the loader. Without it Selkies would crash-loop on h264enc.
  local encoder="jpeg"
  if [[ -e /dev/nvidia0 ]]; then
    # Not a pipe: grep -q exits early and ldconfig would get SIGPIPE under pipefail.
    if grep -q 'libnvidia-encode\.so\.1' < <(/sbin/ldconfig -p); then
      encoder="h264enc"
    else
      log "warning: NVIDIA GPU present but libnvidia-encode.so.1 is not loadable; using jpeg."
    fi
  fi

  log "Starting Selkies on ${SELKIES_HOST:-127.0.0.1}:${SELKIES_PORT:-8081}${subfolder} (display ${DISPLAY}, encoder ${encoder})..."
  exec selkies \
    --addr="${SELKIES_HOST:-127.0.0.1}" \
    --port="${SELKIES_PORT:-8081}" \
    --subfolder="${subfolder}" \
    --enable-basic-auth=false \
    --enable-dual-mode=false \
    --audio-enabled=false \
    --file-transfers=none \
    --printing-enabled=false \
    --enable-sharing=false \
    --encoder="${encoder}"
}

main "$@"
