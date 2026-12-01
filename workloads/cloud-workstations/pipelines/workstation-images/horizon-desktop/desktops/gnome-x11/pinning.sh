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

# Pins favorites on the GNOME dock through a gschema override. Sourced by
# desktop_integration.sh, which recompiles the schemas afterwards.

GNOME_FAVORITES_OVERRIDE="/usr/share/glib-2.0/schemas/99-workstation-favorites.gschema.override"

# Usage: desktop_pin_favorites <desktop file name>...
desktop_pin_favorites() {
  local favorites_list=""
  local app
  for app in "$@"; do
    favorites_list+="${favorites_list:+, }'${app}'"
  done

  # The Ubuntu session reads the :ubuntu desktop override first.
  cat > "${GNOME_FAVORITES_OVERRIDE}" <<EOF
[org.gnome.shell]
favorite-apps=[${favorites_list}]

[org.gnome.shell:ubuntu]
favorite-apps=[${favorites_list}]
EOF
  chmod 644 "${GNOME_FAVORITES_OVERRIDE}"
}
