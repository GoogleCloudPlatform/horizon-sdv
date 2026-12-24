#!/bin/bash

# Copyright (c) 2026 The Qt Company Ltd., All Rights Reserved.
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

set -euo pipefail

# shellcheck disable=SC1091
source "/google/scripts/common.sh"

# Runs as root from /etc/workstation-startup.d, before systemd starts and while the boot firewall
# (traffic_control.sh block) still drops all non-loopback input: only offline steps belong here. The license key is
# fetched from Secret Manager later by squish-license.service (/usr/local/sbin/fetch-squish-license.sh).

_HOME_DIR="/home/${WORKSTATION_USER}"
_SQUISH_DIR="/opt/qt/squish"

# /home is a persistent disk: the link survives restarts, so (re)create it idempotently.
squish_make_symlink() {
    ln -sfn "${_SQUISH_DIR}" "${_HOME_DIR}/squish"
    chown -h "${WORKSTATION_USER}:" "${_HOME_DIR}/squish"
}

main() {
  echo "Setting Squish..."
  squish_make_symlink
}

if [[ "${BASH_SOURCE[0]}" == "${0}" ]]; then
  main "$@"
fi
