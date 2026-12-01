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

# xfce desktop: xfce4-session with xfwm4 (compositing off), xfce4-panel,
# xfdesktop and Thunar. Sourced by horizon_session.sh inside the session bus.

# shellcheck disable=SC2034
DESKTOP_BINARIES=(startxfce4 xfce4-session xfwm4 xfce4-panel xfdesktop thunar xfconf-query)

desktop_session_start() {
  export XDG_CURRENT_DESKTOP="XFCE"
  export XDG_SESSION_DESKTOP="xfce"
  export DESKTOP_SESSION="xfce"
  exec startxfce4
}
