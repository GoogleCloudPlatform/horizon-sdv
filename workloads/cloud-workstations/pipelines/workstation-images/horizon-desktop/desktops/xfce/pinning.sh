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

# Pins favorites as launchers on the default XFCE panel. Sourced by
# desktop_integration.sh.

# Shipping the system panel channel also stops xfce4-panel from asking the
# user to pick a layout on first start.
XFCE_PANEL_CHANNEL="/etc/xdg/xfce4/xfconf/xfce-perchannel-xml/xfce4-panel.xml"

# Usage: desktop_pin_favorites <desktop file name>...
desktop_pin_favorites() {
  local apps_dir="/usr/share/applications"
  local -a plugin_ids=()
  local -a plugin_xml=()
  local next_id=1

  # $1 plugin type, remaining args are inner XML lines.
  add_plugin() {
    local type="${1}"
    shift
    plugin_ids+=("${next_id}")
    plugin_xml+=("    <property name=\"plugin-${next_id}\" type=\"string\" value=\"${type}\">")
    local line
    for line in "$@"; do
      plugin_xml+=("      ${line}")
    done
    plugin_xml+=("    </property>")
    next_id=$((next_id + 1))
  }

  add_plugin applicationsmenu \
    '<property name="show-button-title" type="bool" value="false"/>'
  add_plugin separator \
    '<property name="style" type="uint" value="0"/>'

  local app
  for app in "$@"; do
    add_plugin launcher \
      '<property name="items" type="array">' \
      "  <value type=\"string\" value=\"${apps_dir}/${app}\"/>" \
      '</property>'
  done

  add_plugin separator \
    '<property name="style" type="uint" value="0"/>'
  add_plugin tasklist
  add_plugin separator \
    '<property name="expand" type="bool" value="true"/>' \
    '<property name="style" type="uint" value="0"/>'
  add_plugin systray
  add_plugin clock

  mkdir -p "$(dirname "${XFCE_PANEL_CHANNEL}")"
  {
    echo '<?xml version="1.0" encoding="UTF-8"?>'
    echo '<channel name="xfce4-panel" version="1.0">'
    echo '  <property name="configver" type="int" value="2"/>'
    echo '  <property name="panels" type="array">'
    echo '    <value type="int" value="1"/>'
    echo '    <property name="panel-1" type="empty">'
    echo '      <property name="position" type="string" value="p=6;x=0;y=0"/>'
    echo '      <property name="length" type="uint" value="100"/>'
    echo '      <property name="position-locked" type="bool" value="true"/>'
    echo '      <property name="size" type="uint" value="36"/>'
    echo '      <property name="icon-size" type="uint" value="24"/>'
    echo '      <property name="plugin-ids" type="array">'
    local id
    for id in "${plugin_ids[@]}"; do
      echo "        <value type=\"int\" value=\"${id}\"/>"
    done
    echo '      </property>'
    echo '    </property>'
    echo '  </property>'
    echo '  <property name="plugins" type="empty">'
    printf '%s\n' "${plugin_xml[@]}"
    echo '  </property>'
    echo '</channel>'
  } > "${XFCE_PANEL_CHANNEL}"
  chmod 644 "${XFCE_PANEL_CHANNEL}"
}
