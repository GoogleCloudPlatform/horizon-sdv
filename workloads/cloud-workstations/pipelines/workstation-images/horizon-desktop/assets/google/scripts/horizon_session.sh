#!/bin/bash

# Copyright 2025-2026 Google LLC
# Modifications Copyright (c) 2026 Accenture, All Rights Reserved.
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     https://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

# Desktop session entrypoint (horizon-session.service, runs as the workstation
# user). Dispatches on DESKTOP from /etc/horizon-desktop.env to the profile in
# /usr/local/lib/horizon-desktop/<desktop>/session.sh, which defines
# desktop_session_start().

set -euo pipefail

# shellcheck source=/dev/null
source /google/scripts/common.sh
# shellcheck source=/dev/null
source /google/scripts/desktop_utils.sh
# shellcheck source=/dev/null
source /google/scripts/keyring_setup.sh

readonly HORIZON_DESKTOP_ENV="/etc/horizon-desktop.env"
readonly HORIZON_DESKTOP_LIB="/usr/local/lib/horizon-desktop"
# Read by log_event in common.sh.
# shellcheck disable=SC2034
SERVICE="horizon-session"

# systemd passes the file via EnvironmentFile=; sourcing keeps manual runs working.
load_desktop_env() {
  if [[ -z "${DESKTOP:-}" && -r "${HORIZON_DESKTOP_ENV}" ]]; then
    set -a
    # shellcheck source=/dev/null
    source "${HORIZON_DESKTOP_ENV}"
    set +a
  fi
  if [[ -z "${DESKTOP:-}" ]]; then
    log "error: DESKTOP is not set (expected in ${HORIZON_DESKTOP_ENV})."
    exit 1
  fi
}

setup_environment() {
  # No PAM login runs for this unit, so pick up the system locale here.
  # gnome-terminal refuses to start without a UTF-8 locale.
  if [[ -r /etc/default/locale ]]; then
    set -a
    # shellcheck source=/dev/null
    source /etc/default/locale
    set +a
  fi
  export LANG="${LANG:-C.UTF-8}"

  export DISPLAY="${DISPLAY:-:1}"
  export XDG_RUNTIME_DIR="${XDG_RUNTIME_DIR:-/run/user/${WORKSTATION_UID}}"
  export XDG_SESSION_TYPE=x11
  unset WAYLAND_DISPLAY

  # Conditionally force software rendering if no GPU is detected
  if [[ "${WORKSTATION_GPU_ENABLED}" == "false" ]]; then
    log "No GPU detected. Forcing software rendering (LLVMpipe)."
    export LIBGL_ALWAYS_SOFTWARE=1
    export GALLIUM_DRIVER=llvmpipe
    export MESA_LOADER_DRIVER_OVERRIDE=swrast
  fi
}

# The X server blanks the screen after 10 minutes by default; nobody can wake
# it up from the browser stream, so screen saver and DPMS stay off.
disable_blanking() {
  xset s off s noblank -dpms 2>/dev/null || log "warning: could not disable X screen blanking"
}

# Second stage, inside the session bus: unlock the keyring first so autostart
# applications never see a locked Secret Service, then hand over to the desktop.
start_in_session_bus() {
  local profile="${1}"

  setup_keyring || log "error: keyring initialization failed before desktop startup"

  # shellcheck source=/dev/null
  source "${profile}"
  log_event SERVICE_READY "Starting ${DESKTOP} desktop" INFO DESKTOP="${DESKTOP}"
  desktop_session_start
}

main() {
  load_desktop_env

  local profile="${HORIZON_DESKTOP_LIB}/${DESKTOP}/session.sh"
  if [[ ! -r "${profile}" ]]; then
    log "error: no session profile for DESKTOP=${DESKTOP} at ${profile}."
    exit 1
  fi

  if [[ "${1:-}" == "--in-session-bus" ]]; then
    start_in_session_bus "${profile}"
    log "error: desktop_session_start returned for ${DESKTOP}."
    exit 1
  fi

  log_event SERVICE_STARTING "Starting ${DESKTOP} desktop session" INFO DESKTOP="${DESKTOP}"
  setup_environment
  wait_for_display 60
  disable_blanking

  # The unit runs without PAM, so there is no logind user bus; every session
  # start gets its own bus, which Plasma and GNOME on X11 need.
  exec dbus-run-session -- "${BASH_SOURCE[0]}" --in-session-bus
}

main "$@"
