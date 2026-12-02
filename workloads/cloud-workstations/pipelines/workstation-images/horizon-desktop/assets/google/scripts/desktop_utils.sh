#!/bin/bash

# Copyright 2026 Google LLC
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

# desktop_utils.sh: Runtime utilities for desktop environment stability.

readonly DESKTOP_POLL_INTERVAL=1

# display_ready: Returns 0 when the X server on ${DISPLAY} accepts clients.
display_ready() {
  if command -v xdpyinfo >/dev/null 2>&1; then
    xdpyinfo >/dev/null 2>&1
  else
    xset q >/dev/null 2>&1
  fi
}

# wait_for_display: Polls the X server on ${DISPLAY:-:1} until it accepts
# clients.
#
# The Xtigervnc server can still be starting (first boot) or restarting when
# the desktop session autostarts applications. Java/AWT and Electron apps
# launched before the display accepts connections fail with "Can't connect to
# X11 window server" or "no screen devices".
#
# Uses bash integer arithmetic only (no external calculator utility).
#
# Arguments:
#   $1: Timeout in seconds (default: 60)
wait_for_display() {
  local timeout="${1:-60}"
  local elapsed=0

  export DISPLAY="${DISPLAY:-:1}"

  until display_ready; do
    if (( elapsed >= timeout )); then
      # If we time out, we proceed anyway as a best-effort fallback.
      echo "warning: X display ${DISPLAY} not ready after ${timeout}s; continuing." >&2
      break
    fi
    sleep "${DESKTOP_POLL_INTERVAL}"
    elapsed=$((elapsed + DESKTOP_POLL_INTERVAL))
  done
}
