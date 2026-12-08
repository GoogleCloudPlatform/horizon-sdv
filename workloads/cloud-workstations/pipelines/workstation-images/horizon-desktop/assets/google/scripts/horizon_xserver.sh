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

# Headless X server for the desktop session. Selkies captures this display and
# injects input into it. The VNC listener has no authentication, so it is off.
# Usage: horizon_xserver.sh [start|cleanup|wait-ready]

set -euo pipefail

# shellcheck source=/dev/null
source /google/scripts/common.sh

# Seconds horizon-xserver.service waits for the display before failing.
readonly XSERVER_READY_TIMEOUT=30

export DISPLAY="${DISPLAY:-:1}"
DISPLAY_NUMBER="${DISPLAY#:}"
DISPLAY_NUMBER="${DISPLAY_NUMBER%%.*}"
readonly DISPLAY_NUMBER

# A killed server leaves its lock file and socket behind, and the next start
# then refuses the display number ("Server is already active for display").
cleanup() {
  log "Removing stale X lock and socket for display ${DISPLAY}..."
  rm -f "/tmp/.X${DISPLAY_NUMBER}-lock" "/tmp/.X11-unix/X${DISPLAY_NUMBER}"
  install -d -m 1777 /tmp/.X11-unix
}

# Blocks until the display accepts clients so units ordered after
# horizon-xserver.service only start against a usable X server.
wait_ready() {
  local waited=0
  until xdpyinfo >/dev/null 2>&1; do
    if (( waited >= XSERVER_READY_TIMEOUT * 2 )); then
      log "error: X server on ${DISPLAY} not ready after ${XSERVER_READY_TIMEOUT}s."
      return 1
    fi
    sleep 0.5
    waited=$((waited + 1))
  done
  log "X server on ${DISPLAY} is accepting clients."
}

start() {
  log "Starting Xtigervnc on ${DISPLAY}..."
  exec Xtigervnc ":${DISPLAY_NUMBER}" \
    -geometry 1920x1080 \
    -depth 24 \
    -rfbport -1 \
    -localhost yes \
    -SecurityTypes None
}

main() {
  case "${1:-start}" in
    start) start ;;
    cleanup) cleanup ;;
    wait-ready) wait_ready ;;
    *)
      log "error: unknown action: ${1}"
      exit 2
      ;;
  esac
}

main "$@"
