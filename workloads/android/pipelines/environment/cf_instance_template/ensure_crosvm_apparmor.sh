#!/usr/bin/env bash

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

# Install the crosvm AppArmor profile on Debian 13 and load it into the
# running kernel. The copy under /etc/apparmor.d is loaded again on the next
# boot. The minijail sandbox stays enabled.

function ensure_crosvm_sandbox_apparmor() {
    local id="" codename=""
    if [[ -f /etc/os-release ]]; then
        # shellcheck disable=SC1091
        id=$(. /etc/os-release && echo "${ID:-}")
        # shellcheck disable=SC1091
        codename=$(. /etc/os-release && echo "${VERSION_CODENAME:-}")
    fi
    if [[ "${id}" != "debian" || "${codename}" != "trixie" ]]; then
        return 0
    fi

    local profile_src="${CUTTLEFISH_CROSVM_APPARMOR_DIR}/cuttlefish-crosvm.apparmor"
    if [[ ! -f "${profile_src}" ]]; then
        echo -e "${ORANGE}WARNING: ${profile_src} missing; crosvm sandbox profile not installed.${NC}" >&2
        return 0
    fi

    if ! command -v apparmor_parser >/dev/null 2>&1; then
        if ! sudo env DEBIAN_FRONTEND=noninteractive apt-get install -y apparmor; then
            echo -e "${ORANGE}WARNING: could not install apparmor; crosvm sandbox profile not installed.${NC}" >&2
            return 0
        fi
    fi

    echo -e "${GREEN}Installing crosvm AppArmor profile so the minijail sandbox can open the virtiofs share.${NC}"
    sudo mkdir -p /etc/apparmor.d
    if ! sudo cp "${profile_src}" /etc/apparmor.d/cuttlefish-crosvm; then
        echo -e "${ORANGE}WARNING: could not install /etc/apparmor.d/cuttlefish-crosvm.${NC}" >&2
        return 0
    fi
    if ! sudo apparmor_parser -r -W /etc/apparmor.d/cuttlefish-crosvm; then
        echo -e "${ORANGE}WARNING: apparmor_parser rejected the crosvm profile.${NC}" >&2
    fi
    return 0
}

# Absolute path captured at source time, before later `cd` in the caller.
CUTTLEFISH_CROSVM_APPARMOR_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
