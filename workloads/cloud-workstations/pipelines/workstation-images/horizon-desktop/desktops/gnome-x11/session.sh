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

# gnome-x11 desktop: the Ubuntu GNOME session on X11 with Mutter, the Ubuntu
# dock and Nautilus. Sourced by horizon_session.sh inside the session bus.

# shellcheck disable=SC2034
DESKTOP_BINARIES=(gnome-session gnome-shell nautilus gsettings)

desktop_session_start() {
  # What gdm and the ubuntu.desktop session file would set for "Ubuntu on Xorg".
  export XDG_SESSION_TYPE="x11"
  export XDG_CURRENT_DESKTOP="ubuntu:GNOME"
  export XDG_SESSION_DESKTOP="ubuntu"
  export DESKTOP_SESSION="ubuntu"
  export GNOME_SHELL_SESSION_MODE="ubuntu"
  export XDG_CONFIG_DIRS="/etc/xdg/xdg-ubuntu:/etc/xdg"
  export XDG_DATA_DIRS="/usr/share/ubuntu:/usr/share/gnome:/usr/local/share:/usr/share"
  exec gnome-session --session=ubuntu
}
