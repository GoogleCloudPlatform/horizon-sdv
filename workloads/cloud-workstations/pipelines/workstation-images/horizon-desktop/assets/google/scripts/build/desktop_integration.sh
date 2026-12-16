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
# It allows child layers to register applications for autostart and for
# pinning to the XFCE bottom panel via standard .desktop metadata
# (X-Workstation-Favorite, X-Workstation-Favorite-Priority).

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

# Prints favorite .desktop basenames, one per line, ordered by
# X-Workstation-Favorite-Priority (numeric, default 50) then filename.
# Entries with NoDisplay=true or Hidden=true are skipped.
desktop_list_favorites() {
  local apps_dir="${DESKTOP_APPS_DIR:-/usr/share/applications}"
  local desktop_file prio
  for desktop_file in "${apps_dir}"/*.desktop; do
    [[ -f "${desktop_file}" ]] || continue
    grep -qE "^X-Workstation-Favorite=true" "${desktop_file}" || continue
    if grep -qiE "^(NoDisplay|Hidden)=true" "${desktop_file}"; then
      continue
    fi
    prio="$(sed -n 's/^X-Workstation-Favorite-Priority=//p' "${desktop_file}" | head -n1)"
    [[ "${prio}" =~ ^[0-9]+$ ]] || prio=50
    printf '%s\t%s\n' "${prio}" "$(basename "${desktop_file}")"
  done | LC_ALL=C sort -t$'\t' -k1,1n -k2,2 | cut -f2
}

# Renders the XFCE bottom panel with one launcher per favorite app.
# Leaves the existing panel config untouched when no favorites exist.
desktop_pin_xfce_favorites() {
  local panel_xml="${XFCE_PANEL_XML:-/etc/xdg/xfce4/xfconf/xfce-perchannel-xml/xfce4-panel.xml}"
  local favorites=()
  local line
  while IFS= read -r line; do
    [[ -n "${line}" ]] && favorites+=("${line}")
  done < <(desktop_list_favorites)

  if [[ ${#favorites[@]} -eq 0 ]]; then
    echo "  -> No favorite applications found; leaving XFCE panel unchanged"
    return 0
  fi

  local tmp_xml
  tmp_xml="$(mktemp)"
  {
    cat <<'EOF'
<?xml version="1.0" encoding="UTF-8"?>
<!--
Copyright (c) 2026 Accenture, All Rights Reserved.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

        http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
-->
<channel name="xfce4-panel" version="1.0">
  <property name="configver" type="int" value="2"/>
  <property name="panels" type="array">
    <value type="int" value="1"/>
    <property name="panel-1" type="empty">
      <property name="position" type="string" value="p=8;x=0;y=0"/>
      <property name="length" type="double" value="100"/>
      <property name="position-locked" type="bool" value="true"/>
      <property name="size" type="uint" value="28"/>
      <property name="icon-size" type="uint" value="20"/>
      <property name="dark-mode" type="bool" value="true"/>
      <property name="plugin-ids" type="array">
        <value type="int" value="1"/>
EOF
    local i id
    for i in "${!favorites[@]}"; do
      echo "        <value type=\"int\" value=\"$((11 + i))\"/>"
    done
    cat <<'EOF'
        <value type="int" value="5"/>
        <value type="int" value="6"/>
        <value type="int" value="7"/>
        <value type="int" value="8"/>
        <value type="int" value="9"/>
        <value type="int" value="10"/>
      </property>
    </property>
  </property>
  <property name="plugins" type="empty">
    <property name="plugin-1" type="string" value="applicationsmenu">
      <property name="button-icon" type="string" value="start-here"/>
      <property name="show-button-title" type="bool" value="false"/>
    </property>
EOF
    for i in "${!favorites[@]}"; do
      id=$((11 + i))
      echo "    <property name=\"plugin-${id}\" type=\"string\" value=\"launcher\">"
      echo "      <property name=\"items\" type=\"array\">"
      echo "        <value type=\"string\" value=\"${favorites[${i}]}\"/>"
      echo "      </property>"
      echo "    </property>"
    done
    cat <<'EOF'
    <property name="plugin-5" type="string" value="tasklist">
      <property name="grouping" type="uint" value="1"/>
      <property name="flat-buttons" type="bool" value="true"/>
    </property>
    <property name="plugin-6" type="string" value="separator">
      <property name="expand" type="bool" value="true"/>
      <property name="style" type="uint" value="0"/>
    </property>
    <property name="plugin-7" type="string" value="systray">
      <property name="square-icons" type="bool" value="true"/>
    </property>
    <property name="plugin-8" type="string" value="pulseaudio"/>
    <property name="plugin-9" type="string" value="clock">
      <property name="digital-format" type="string" value="%a %d %b  %H:%M"/>
    </property>
    <property name="plugin-10" type="string" value="actions"/>
  </property>
</channel>
EOF
  } > "${tmp_xml}"

  mkdir -p "$(dirname "${panel_xml}")"
  install -m 0644 "${tmp_xml}" "${panel_xml}"
  rm -f "${tmp_xml}"
  echo "  -> Pinned ${#favorites[@]} favorite(s) to XFCE panel: ${favorites[*]}"
}

# Pins favorites to the desktop panel (XFCE bottom panel).
desktop_apply_pinning() {
  echo "Pinning favorite applications to XFCE panel..."
  desktop_pin_xfce_favorites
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
  echo "Scanning for additional applications to autostart..."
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
      # Register discovered dev tools, but do not autostart them by default
      local autostart="false"
      if grep -qE "Categories=.*(IDE|Development)" "${desktop_file}"; then
        echo "  -> Autodiscovered IDE/Dev tool (registered): $(basename "${desktop_file}")"
      fi

      desktop_register_app "${desktop_file}" "${priority}" "${autostart}" true
      priority=$((priority + 1))
    fi
  done

  # 2. Autostart Integration
  # Every desktop's session manager (gnome-session, xfce4-session,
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

  # 3. XFCE panel pinning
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
