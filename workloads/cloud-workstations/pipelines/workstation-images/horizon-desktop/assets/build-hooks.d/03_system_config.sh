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

set -euo pipefail

readonly RELEASE_UPGRADER_CHECK="/usr/lib/ubuntu-release-upgrader/check-new-release-gtk"

configure_system() {
  echo "Configuring system settings..."

  /sbin/ldconfig -Xv
  local schema_compiler=""
  if command -v glib-compile-schemas >/dev/null 2>&1; then
    schema_compiler="glib-compile-schemas"
  else
    local candidate
    for candidate in /usr/lib/*/glib-2.0/glib-compile-schemas; do
      if [[ -x "${candidate}" ]]; then
        schema_compiler="${candidate}"
        break
      fi
    done
  fi
  if [[ -n "${schema_compiler}" && -d /usr/share/glib-2.0/schemas ]]; then
    "${schema_compiler}" /usr/share/glib-2.0/schemas
  fi

  # Only the GNOME desktop pulls in the release upgrader.
  if [[ -f "${RELEASE_UPGRADER_CHECK}" ]]; then
    chmod -x "${RELEASE_UPGRADER_CHECK}"
  fi
}

main() {
  configure_system
}

main "$@"
