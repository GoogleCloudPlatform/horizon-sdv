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

# This utility script centralizes the orchestration of desktop integration.
# It allows child layers to register applications for autostart and pinning
# via standard .desktop metadata. The desktop-agnostic part (metadata, XDG
# autostart) lives here; pinning is delegated to the profile of the desktop the
# image was built for: /google/scripts/build/desktop_pinning/<DESKTOP>.sh
# defines desktop_pin_favorites <desktop file name>...

# Not readonly: configure_workstation.sh sources this file more than once.
DESKTOP_PINNING_DIR="/google/scripts/build/desktop_pinning"
DESKTOP_ENV_FILE="/etc/horizon-desktop.env"

# Prints the desktop the image was built for (DESKTOP build arg).
desktop_current() {
  local desktop="${DESKTOP:-}"
  if [[ -z "${desktop}" && -r "${DESKTOP_ENV_FILE}" ]]; then
    desktop=$(sed -n 's/^DESKTOP=//p' "${DESKTOP_ENV_FILE}" | tail -n 1)
  fi
  echo "${desktop}"
}

# Registers an application with custom metadata keys.
# Usage: desktop_register_app <desktop_file_path> [priority] [autostart=true|false] [favorite=true|false]
desktop_register_app() {
  local desktop_file="${1}"
  local priority="${2:-50}"
  local autostart="${3:-true}"
  local favorite="${4:-true}"

  if [[ ! -f "${desktop_file}" ]]; then
    echo "Error: .desktop file not found: ${desktop_file}" >&2
    return 1
  fi

  echo "Registering: $(basename "${desktop_file}") (Priority: ${priority}, Autostart: ${autostart}, Favorite: ${favorite})"

  # Ensure [Desktop Entry] section exists (it should)
  if ! grep -q "\[Desktop Entry\]" "${desktop_file}"; then
    echo "Error: Invalid .desktop file: ${desktop_file}" >&2
    return 1
  fi

  # Remove existing keys if they exist to avoid duplicates
  sed -i "/^X-Workstation-Favorite-Priority=/d" "${desktop_file}"
  sed -i "/^X-Workstation-Favorite=/d" "${desktop_file}"
  sed -i "/^X-GNOME-Autostart-enabled=/d" "${desktop_file}"

  # Inject metadata keys
  sed -i "/\[Desktop Entry\]/a X-Workstation-Favorite-Priority=${priority}" "${desktop_file}"
  sed -i "/\[Desktop Entry\]/a X-Workstation-Favorite=${favorite}" "${desktop_file}"
  sed -i "/\[Desktop Entry\]/a X-GNOME-Autostart-enabled=${autostart}" "${desktop_file}"

  chmod 644 "${desktop_file}"
}

# Prints the favorite .desktop file names, ordered by priority then name.
desktop_list_favorites() {
  local apps_dir="/usr/share/applications"
  local favorite_apps
  favorite_apps=$(grep -l "X-Workstation-Favorite=true" "${apps_dir}"/*.desktop 2>/dev/null || true)

  local desktop_file
  for desktop_file in ${favorite_apps}; do
    local priority
    priority=$(grep "^X-Workstation-Favorite-Priority=" "${desktop_file}" | cut -d'=' -f2 || echo "50")
    echo "${priority:-50} $(basename "${desktop_file}")"
  done | sort -k1,1n -k2,2 | awk '{print $2}'
}

# Pins the favorites using the pinning function of the current desktop.
desktop_apply_pinning() {
  local desktop
  desktop=$(desktop_current)
  if [[ -z "${desktop}" ]]; then
    echo "Warning: DESKTOP is not set; skipping favorite pinning." >&2
    return 0
  fi

  local pinning_file="${DESKTOP_PINNING_DIR}/${desktop}.sh"
  if [[ ! -f "${pinning_file}" ]]; then
    echo "Error: no pinning profile for DESKTOP=${desktop} (${pinning_file})" >&2
    return 1
  fi

  local -a favorites=()
  mapfile -t favorites < <(desktop_list_favorites)
  if (( ${#favorites[@]} == 0 )); then
    echo "No favorites registered; skipping pinning."
    return 0
  fi

  echo "Pinning favorites for ${desktop}: ${favorites[*]}"
  # shellcheck source=/dev/null
  source "${pinning_file}"
  desktop_pin_favorites "${favorites[@]}"
}

# Scans all .desktop files and applies system-wide integration.
desktop_apply_integration() {
  local apps_dir="/usr/share/applications"
  local autostart_dir="/etc/xdg/autostart"
  local schema_dir="/usr/share/glib-2.0/schemas"

  echo "Applying centralized desktop integration..."

  # 0. Explicit Primary Application
  # Child layers can set this ENV to declare the primary application for the image.
  local default_app="${WORKSTATION_DEFAULT_APP:-}"
  if [[ -n "${default_app}" ]] && [[ -f "${apps_dir}/${default_app}.desktop" ]]; then
    echo "  -> Primary application specified: ${default_app}"
    desktop_register_app "${apps_dir}/${default_app}.desktop" 30 true true
  fi

  # 1. Autodiscovery of user applications
  # We look for apps in relevant categories that haven't been explicitly registered.
  echo "Scanning for additional applications to pin and autostart..."
  local priority=40
  # Find candidates (excluding those already registered)
  local candidates
  candidates=$(grep -lE "Categories=.*(Development|IDE|TerminalEmulator|TextEditor)" "${apps_dir}"/*.desktop 2>/dev/null || true)

  for desktop_file in ${candidates}; do
    # Skip hidden/non-UI entries and terminal-only tools (e.g. Terminal Preferences, python3.12, vim).
    if grep -qiE "^(NoDisplay|Hidden|Terminal)=true" "${desktop_file}"; then
      continue
    fi
    if ! grep -q "^X-Workstation-Favorite=" "${desktop_file}"; then
      # Pin discovered dev tools, but do not autostart them by default
      local autostart="false"
      if grep -qE "Categories=.*(IDE|Development)" "${desktop_file}"; then
        echo "  -> Autodiscovered IDE/Dev tool (pinned): $(basename "${desktop_file}")"
      fi

      desktop_register_app "${desktop_file}" "${priority}" "${autostart}" true
      priority=$((priority + 1))
    fi
  done

  # 2. Autostart Integration
  # Every desktop's session manager (gnome-session, plasma, xfce4-session,
  # openbox-session) runs XDG autostart entries from this directory.
  mkdir -p "${autostart_dir}"
  local autostart_apps
  autostart_apps=$(grep -l "X-GNOME-Autostart-enabled=true" "${apps_dir}"/*.desktop 2>/dev/null || true)
  for desktop_file in ${autostart_apps}; do
    local filename
    filename=$(basename "${desktop_file}")
    echo "  -> Enabling autostart: ${filename}"
    ln -sf "${desktop_file}" "${autostart_dir}/${filename}"
  done

  # 3. Favorite pinning (dock, taskbar, panel or launcher of the current desktop)
  desktop_apply_pinning

  # 4. System Maintenance
  echo "Refreshing system databases..."
  if [[ -d "${schema_dir}" ]]; then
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
    if [[ -n "${schema_compiler}" ]]; then
      "${schema_compiler}" "${schema_dir}"
    fi
  fi
  if command -v update-desktop-database >/dev/null 2>&1; then
    update-desktop-database "${apps_dir}"
  fi
}

# If executed directly, apply integration
if [[ "${BASH_SOURCE[0]}" == "${0}" ]]; then
  desktop_apply_integration
fi
