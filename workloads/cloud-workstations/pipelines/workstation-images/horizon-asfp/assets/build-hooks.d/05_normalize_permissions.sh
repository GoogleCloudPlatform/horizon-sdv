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

# Normalize permissions for ASfP assets that might have been copied with
# restrictive host permissions.

# Ensure dconf profiles are readable by the user
if [ -d "/etc/dconf/profile" ]; then
  echo "Normalizing /etc/dconf/profile permissions..."
  chmod 755 /etc/dconf/profile
  find /etc/dconf/profile -type f -exec chmod 644 {} + 2>/dev/null || true
fi

# /etc/systemd must be traversable by uid 1000 or systemd --user cannot read
# the user units under /etc/systemd/user and they never start.
if [ -d "/etc/systemd" ]; then
  echo "Normalizing /etc/systemd directory permissions..."
  chmod 755 /etc/systemd /etc/systemd/system /etc/systemd/user 2>/dev/null || true
  find /etc/systemd -type d -exec chmod 755 {} + 2>/dev/null || true
fi
