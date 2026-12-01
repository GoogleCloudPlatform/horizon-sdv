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

# Pins favorites as tint2 launcher items. Sourced by desktop_integration.sh.

TINT2_SYSTEM_RC="/etc/xdg/tint2/tint2rc"
TINT2_APPS_DIR="/etc/xdg/tint2/applications"

# Usage: desktop_pin_favorites <desktop file name>...
desktop_pin_favorites() {
  local apps_dir="/usr/share/applications"

  if [[ ! -f "${TINT2_SYSTEM_RC}" ]]; then
    echo "Error: ${TINT2_SYSTEM_RC} not found." >&2
    return 1
  fi

  # Child layers re-run integration, so rebuild the list instead of appending.
  # The launcher section is last in tint2rc, so the items belong to it.
  sed -i '/^launcher_item_app[[:space:]]*=/d' "${TINT2_SYSTEM_RC}"
  rm -rf "${TINT2_APPS_DIR}"

  local app src target
  for app in "$@"; do
    src="${apps_dir}/${app}"
    target="${src}"
    # Ubuntu 24.04 tint2 (17.0.1, _FORTIFY_SOURCE=3) aborts with a buffer
    # overflow on Exec= lines containing %f or %F (e.g. Android Studio). Write a
    # stripped copy for tint2 without altering the system XDG .desktop entry.
    if [[ -f "${src}" ]] && grep -qE '^Exec=.*%[fF]([[:space:]]|$)' "${src}"; then
      install -d -m 755 "${TINT2_APPS_DIR}"
      target="${TINT2_APPS_DIR}/${app}"
      sed -E '/^Exec=/ { s/[[:space:]]+%[fF]([[:space:]]|$)/\1/g; s/[[:space:]]+$//; }' "${src}" > "${target}"
      chmod 644 "${target}"
    fi
    echo "launcher_item_app = ${target}" >> "${TINT2_SYSTEM_RC}"
  done
}
