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

# On GPU configurations Cloud Workstations mounts the NVIDIA driver under
# /var/lib/nvidia, outside the loader and PATH. Expose it for NVENC (Selkies),
# Vulkan and EGL (emulator, Cuttlefish) and the NVIDIA tools.
#
# Startup hooks run twice (start_systemd.sh before init, then
# workstation-startup.service), so everything here is idempotent. Never start or
# restart a service here: workstation-startup.service is ordered before user
# sessions, and the blocking Docker restart the old GPU hook did deadlocked boot.

set -euo pipefail

# shellcheck source=/dev/null
source /google/scripts/common.sh

readonly NVIDIA_ROOT="/var/lib/nvidia"
readonly NVIDIA_BIN_DIR="${NVIDIA_ROOT}/bin"
readonly NVIDIA_LIB_DIR="${NVIDIA_ROOT}/lib64"
# Listed after the distro library directories so Mesa and GLVND keep serving
# the Xtigervnc display, which is not an NVIDIA X screen.
readonly LDCONF_FILE="/etc/ld.so.conf.d/zz-horizon-nvidia.conf"
readonly VULKAN_ICD_FILE="/etc/vulkan/icd.d/nvidia_icd.json"
# Sorted after Mesa's 50_mesa.json for the same reason: X11 EGL clients must
# reach Mesa first, while EGL device enumeration still finds the NVIDIA GPU.
readonly EGL_VENDOR_FILE="/usr/share/glvnd/egl_vendor.d/60_horizon_nvidia.json"

link_binaries() {
  [[ -d "${NVIDIA_BIN_DIR}" ]] || return 0
  local bin
  for bin in "${NVIDIA_BIN_DIR}"/*; do
    [[ -f "${bin}" && -x "${bin}" ]] || continue
    ln -sfn "${bin}" "/usr/local/bin/$(basename "${bin}")"
  done
  log "Linked NVIDIA binaries from ${NVIDIA_BIN_DIR} into /usr/local/bin."
}

register_libraries() {
  [[ -d "${NVIDIA_LIB_DIR}" ]] || return 0
  echo "${NVIDIA_LIB_DIR}" > "${LDCONF_FILE}"
  /sbin/ldconfig || log "warning: ldconfig failed; NVIDIA libraries may not resolve."
  log "Registered ${NVIDIA_LIB_DIR} with the dynamic loader."
}

write_vulkan_icd() {
  [[ -e "${NVIDIA_LIB_DIR}/libGLX_nvidia.so.0" ]] || return 0
  install -d "$(dirname "${VULKAN_ICD_FILE}")"
  cat > "${VULKAN_ICD_FILE}" <<'EOF'
{
  "file_format_version": "1.0.0",
  "ICD": {
    "library_path": "libGLX_nvidia.so.0",
    "api_version": "1.3.0"
  }
}
EOF
  log "Wrote Vulkan ICD ${VULKAN_ICD_FILE}."
}

write_egl_vendor() {
  [[ -e "${NVIDIA_LIB_DIR}/libEGL_nvidia.so.0" ]] || return 0
  install -d "$(dirname "${EGL_VENDOR_FILE}")"
  cat > "${EGL_VENDOR_FILE}" <<'EOF'
{
  "file_format_version": "1.0.0",
  "ICD": {
    "library_path": "libEGL_nvidia.so.0"
  }
}
EOF
  log "Wrote GLVND EGL vendor ${EGL_VENDOR_FILE}."
}

main() {
  if [[ ! -e /dev/nvidia0 ]]; then
    log "No NVIDIA GPU detected; skipping NVIDIA setup."
    exit 0
  fi

  link_binaries
  register_libraries
  write_vulkan_icd
  write_egl_vendor
}

main "$@"
