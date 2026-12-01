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

# TAA-2415 experiment only (deleted before the PR).
#
# Read-only app and service smoke check on a running workstation. Prints one
# PASS/FAIL/INFO/SKIP line per check and a summary; exits 1 if any check
# failed. It never launches GUI applications: versions come from dpkg or
# product-info.json, and CLI --version calls run without DISPLAY under a
# timeout. SKIP means the component is not part of this image (for example
# ASfP on the Android Studio image).
#
# Usage:
#   check-apps.sh [--user NAME]
#
#   --user  desktop user (default: user)
#
# Run remotely without copying (stdin is piped to bash):
#   gcloud workstations ssh WS --project=P --region=R --cluster=C --config=CFG \
#     --command='bash -s' < check-apps.sh

set -uo pipefail

TARGET_USER=user
while [[ $# -gt 0 ]]; do
  case "${1}" in
    --user) TARGET_USER="${2:?}"; shift 2 ;;
    -h|--help) sed -n '/^# Usage:/,/^set -uo/p' "${BASH_SOURCE[0]}" | sed '$d; s/^# \{0,1\}//'; exit 0 ;;
    *) echo "unknown option: ${1}" >&2; exit 1 ;;
  esac
done

readonly AS_HOME=/opt/google/android-studio
readonly ASFP_HOME=/opt/android-studio-for-platform-canary
readonly SDK_HOME=/opt/google/Android/Sdk
readonly X_DISPLAY=:1

PASS=0
FAIL=0
INFO=0
SKIP=0

result() {
  local level="${1}" name="${2}" detail="${3:-}"
  printf '%-4s  %-34s %s\n' "${level}" "${name}" "${detail}"
  case "${level}" in
    PASS) PASS=$((PASS + 1)) ;;
    FAIL) FAIL=$((FAIL + 1)) ;;
    INFO) INFO=$((INFO + 1)) ;;
    SKIP) SKIP=$((SKIP + 1)) ;;
  esac
}

pkg_version() {
  dpkg-query -W -f='${Version}' "${1}" 2>/dev/null
}

# Runs a CLI version query without a display so nothing can open a window.
cli_version() {
  env -u DISPLAY -u WAYLAND_DISPLAY timeout 20 "$@" 2>&1 </dev/null | head -n 1
}

as_user() {
  if [[ "$(id -un)" == "${TARGET_USER}" ]]; then
    "$@"
  else
    runuser -u "${TARGET_USER}" -- "$@"
  fi
}

check_pkg() {
  local name="${1}" pkg="${2}" ver
  ver="$(pkg_version "${pkg}")"
  if [[ -n "${ver}" ]]; then
    result PASS "${name}" "${pkg} ${ver}"
  else
    result FAIL "${name}" "${pkg} not installed"
  fi
}

check_exec() {
  local name="${1}" path="${2}"
  if [[ -x "${path}" ]]; then
    result PASS "${name}" "${path}"
  else
    result FAIL "${name}" "${path} missing or not executable"
  fi
}

check_desktop_file() {
  local name="${1}" file="/usr/share/applications/${2}"
  if [[ ! -f "${file}" ]]; then
    result FAIL "${name}" "${file} missing"
    return
  fi
  local exec_line
  exec_line="$(grep -m1 '^Exec=' "${file}" | cut -d= -f2-)"
  local autostart="no"
  [[ -e "/etc/xdg/autostart/${2}" ]] && autostart="yes"
  result PASS "${name}" "Exec=${exec_line}; autostart=${autostart}"
}

product_version() {
  sed -n 's/.*"version"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "${1}/product-info.json" 2>/dev/null | head -n 1
}

check_launcher_contract() {
  local name="${1}" path="${2}"
  if grep -q 'wait_for_monitor\|WAYLAND_DISPLAY\|org.gnome.Mutter' "${path}" 2>/dev/null; then
    result FAIL "${name}" "${path} still uses the Mutter/Wayland wait"
  elif grep -q 'wait_for_display' "${path}" 2>/dev/null; then
    result PASS "${name}" "${path} waits with wait_for_display"
  else
    result INFO "${name}" "${path} has no display wait"
  fi
}

echo "== check-apps on $(hostname) as $(id -un), $(date -u +%Y-%m-%dT%H:%M:%SZ) =="

# Desktop base
check_exec "chrome wrapper" /usr/local/bin/google-chrome-stable
check_exec "chrome real binary" /usr/bin/google-chrome-stable.real
check_pkg "chrome package" google-chrome-stable
check_desktop_file "chrome .desktop" google-chrome.desktop
check_pkg "gnome-terminal" gnome-terminal

if grep -q '^wait_for_display()' /google/scripts/desktop_utils.sh 2>/dev/null; then
  result PASS "desktop_utils wait_for_display" "/google/scripts/desktop_utils.sh"
else
  result FAIL "desktop_utils wait_for_display" "wait_for_display not defined in /google/scripts/desktop_utils.sh"
fi

if [[ -x /usr/local/bin/antigravity ]]; then
  check_exec "antigravity" /usr/local/bin/antigravity
  check_exec "antigravity binary" /opt/antigravity/antigravity
  if [[ -e /opt/antigravity/chrome-sandbox ]]; then
    sandbox_perm="$(stat -c '%U:%G %a' /opt/antigravity/chrome-sandbox 2>/dev/null || true)"
    if [[ "${sandbox_perm}" == "root:root 4755" ]]; then
      result PASS "antigravity sandbox" "${sandbox_perm}"
    else
      result FAIL "antigravity sandbox" "${sandbox_perm:-unknown} (expected root:root 4755)"
    fi
  fi
  check_desktop_file "antigravity .desktop" antigravity.desktop
else
  result INFO "antigravity" "not installed (INSTALL_ANTIGRAVITY_AGENT=false?)"
fi

if command -v gemini >/dev/null 2>&1; then
  result PASS "gemini cli" "$(command -v gemini) $(cli_version gemini --version)"
else
  result FAIL "gemini cli" "gemini not on PATH"
fi
check_exec "gemini-mcp-agent" /usr/local/bin/gemini-mcp-agent

if command -v java >/dev/null 2>&1; then
  result INFO "java (PATH)" "$(cli_version java -version)"
else
  result INFO "java (PATH)" "no java on PATH (IDEs use their bundled JBR)"
fi

# Android Studio image
if [[ -d "${AS_HOME}" ]]; then
  check_exec "android studio" "${AS_HOME}/bin/studio.sh"
  result INFO "android studio version" "$(product_version "${AS_HOME}")"
  check_exec "android studio launcher" /usr/local/bin/android-studio-launcher
  check_launcher_contract "android studio display wait" /usr/local/bin/android-studio-launcher
  check_desktop_file "android studio .desktop" jetbrains-studio.desktop
  if [[ -x "${AS_HOME}/jbr/bin/java" ]]; then
    result PASS "android studio jbr" "$(cli_version "${AS_HOME}/jbr/bin/java" -version)"
  else
    result FAIL "android studio jbr" "${AS_HOME}/jbr/bin/java missing"
  fi
else
  result SKIP "android studio" "${AS_HOME} not present"
fi

adb_bin="$(command -v adb || true)"
[[ -z "${adb_bin}" && -x "${SDK_HOME}/platform-tools/adb" ]] && adb_bin="${SDK_HOME}/platform-tools/adb"
if [[ -n "${adb_bin}" ]]; then
  result PASS "adb" "${adb_bin} $(cli_version "${adb_bin}" version)"
else
  result SKIP "adb" "not present"
fi
emulator_bin="$(command -v emulator || true)"
[[ -z "${emulator_bin}" && -x "${SDK_HOME}/emulator/emulator" ]] && emulator_bin="${SDK_HOME}/emulator/emulator"
if [[ -n "${emulator_bin}" ]]; then
  result PASS "emulator" "${emulator_bin} $(cli_version "${emulator_bin}" -version)"
else
  result SKIP "emulator" "not present"
fi

# ASfP image
if [[ -d "${ASFP_HOME}" ]]; then
  check_exec "asfp" "${ASFP_HOME}/bin/studio"
  result INFO "asfp version" "$(product_version "${ASFP_HOME}")"
  check_exec "asfp launcher" /usr/local/bin/asfp-studio
  check_launcher_contract "asfp display wait" /usr/local/bin/asfp-studio
  check_desktop_file "asfp .desktop" asfp-canary.desktop
  check_pkg "cuttlefish-base" cuttlefish-base
  check_pkg "cuttlefish-user" cuttlefish-user
else
  result SKIP "asfp" "${ASFP_HOME} not present"
fi

# Devices and groups
if [[ -e /dev/kvm ]]; then
  if as_user test -r /dev/kvm -a -w /dev/kvm; then
    result PASS "/dev/kvm for ${TARGET_USER}" "$(stat -c '%U:%G %a' /dev/kvm)"
  elif [[ -d "${AS_HOME}" || -d "${ASFP_HOME}" ]]; then
    result FAIL "/dev/kvm for ${TARGET_USER}" "not read/writable ($(stat -c '%U:%G %a' /dev/kvm); groups: $(id -nG "${TARGET_USER}"))"
  else
    result INFO "/dev/kvm for ${TARGET_USER}" "not read/writable on base desktop ($(stat -c '%U:%G %a' /dev/kvm); 011_add-kvm-groups.sh is in child IDE images)"
  fi
else
  result INFO "/dev/kvm" "absent (nested virtualization off for this config)"
fi
if [[ -e /dev/nvidia0 ]]; then
  result INFO "/dev/nvidia0" "present"
else
  result INFO "/dev/nvidia0" "absent (no GPU)"
fi
result INFO "groups of ${TARGET_USER}" "$(id -nG "${TARGET_USER}" 2>/dev/null)"

# Services
for unit in horizon-xserver horizon-session horizon-selkies nginx; do
  state="$(systemctl is-active "${unit}" 2>/dev/null || true)"
  if [[ "${state}" == "active" ]]; then
    result PASS "unit ${unit}" "active"
  else
    result FAIL "unit ${unit}" "${state:-unknown}"
  fi
done
result INFO "unit horizon-desktop.target" "$(systemctl is-active horizon-desktop.target 2>/dev/null || true)"

for path in /healthz /selkies/; do
  code="$(curl -s -o /dev/null -m 5 -w '%{http_code}' "http://127.0.0.1${path}" || true)"
  if [[ "${code}" == "200" ]]; then
    result PASS "http ${path}" "${code}"
  else
    result FAIL "http ${path}" "${code:-no response}"
  fi
done

# X display
if command -v xdpyinfo >/dev/null 2>&1; then
  if dims="$(as_user env DISPLAY="${X_DISPLAY}" timeout 10 xdpyinfo 2>/dev/null | awk '/dimensions:/ { d=$2 } END { print d }')" && [[ -n "${dims}" ]]; then
    result PASS "display ${X_DISPLAY}" "reachable, ${dims}"
  else
    result FAIL "display ${X_DISPLAY}" "xdpyinfo cannot connect"
  fi
else
  result INFO "display ${X_DISPLAY}" "xdpyinfo not installed"
fi
if command -v xrandr >/dev/null 2>&1; then
  result INFO "randr ${X_DISPLAY}" "$(as_user env DISPLAY="${X_DISPLAY}" timeout 10 xrandr --current 2>&1 | head -n 1)"
fi

echo
echo "Summary: PASS=${PASS} FAIL=${FAIL} INFO=${INFO} SKIP=${SKIP}"
[[ "${FAIL}" -eq 0 ]]
