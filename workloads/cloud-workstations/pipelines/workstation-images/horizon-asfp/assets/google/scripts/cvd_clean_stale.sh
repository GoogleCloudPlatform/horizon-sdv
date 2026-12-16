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

set -euo pipefail

# Cuttlefish cannot delete its own /tmp leftovers on this container: overlayfs
# reports different st_dev for files and their parent directory, so its
# recursive delete stops early. The next launch then fails in assemble_cvd
# with "Directory not empty". Run this after stop_cvd, before launch_cvd.

readonly STALE_GLOBS=(/tmp/vsock_* /tmp/cf_avd_* /tmp/cf_env_*)

if pgrep -x run_cvd >/dev/null || pgrep -x crosvm >/dev/null; then
  echo "A Cuttlefish device is still running. Run stop_cvd first." >&2
  exit 1
fi

for group in $(cvd fleet 2>/dev/null | grep -oE '"group_name" : "[^"]+"' | cut -d'"' -f4); do
  cvd remove --group_name="${group}" >/dev/null 2>&1 || true
done

rm -rf "${STALE_GLOBS[@]}"
echo "Cleared stale Cuttlefish state."
