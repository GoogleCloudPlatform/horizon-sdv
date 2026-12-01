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

  local app
  for app in "$@"; do
    echo "launcher_item_app = ${apps_dir}/${app}" >> "${TINT2_SYSTEM_RC}"
  done
}
