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

set -euo pipefail

# This hook triggers the centralized workstation configuration.

# Prints the file manager .desktop file of the given desktop.
file_manager_desktop_file() {
  local apps_dir="${1}"
  local -a candidates=()
  case "${2}" in
    openbox-tint2) candidates=(pcmanfm.desktop) ;;
    # Older Thunar releases ship the entry as Thunar.desktop.
    xfce) candidates=(thunar.desktop Thunar.desktop) ;;
    kde) candidates=(org.kde.dolphin.desktop) ;;
    gnome-x11) candidates=(org.gnome.Nautilus.desktop) ;;
  esac

  local candidate
  for candidate in "${candidates[@]}"; do
    if [[ -f "${apps_dir}/${candidate}" ]]; then
      echo "${candidate}"
      return 0
    fi
  done
}

main() {
  local apps_dir="/usr/share/applications"

  echo "Registering base applications..."

  # Explicitly register core apps with high priority
  # shellcheck source=/dev/null
  source /google/scripts/build/desktop_integration.sh

  if [[ -f "${apps_dir}/google-chrome.desktop" ]]; then
    desktop_register_app "${apps_dir}/google-chrome.desktop" 10 false true
  fi

  local desktop file_manager
  desktop=$(desktop_current)
  file_manager=$(file_manager_desktop_file "${apps_dir}" "${desktop}")
  if [[ -n "${file_manager}" ]]; then
    desktop_register_app "${apps_dir}/${file_manager}" 20 false true
  else
    echo "Warning: no file manager entry found for DESKTOP=${desktop}." >&2
  fi

  if [[ -f "${apps_dir}/org.gnome.Terminal.desktop" ]]; then
    desktop_register_app "${apps_dir}/org.gnome.Terminal.desktop" 30 false true
  fi
}

main "$@"
