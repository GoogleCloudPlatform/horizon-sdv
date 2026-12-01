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

# openbox-tint2 desktop: Openbox, tint2 panel, jgmenu, PCManFM and dunst.
# Sourced by horizon_session.sh inside the session bus.

# shellcheck disable=SC2034
DESKTOP_BINARIES=(openbox-session openbox tint2 jgmenu_run pcmanfm dunst xsetroot)

desktop_session_start() {
  export XDG_CURRENT_DESKTOP="OPENBOX"
  export XDG_SESSION_DESKTOP="openbox"
  export DESKTOP_SESSION="openbox"
  # openbox-session, not bare openbox: it runs /etc/xdg/openbox/autostart and
  # the XDG autostart entries (WORKSTATION_DEFAULT_APP).
  exec openbox-session
}
