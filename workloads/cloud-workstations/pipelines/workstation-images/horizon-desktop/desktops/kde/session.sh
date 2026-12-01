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

# kde desktop: Plasma 5.27 on X11 with kwin_x11 (compositing off), Dolphin and
# KWallet disabled in favour of gnome-keyring. Sourced by horizon_session.sh
# inside the session bus.

# shellcheck disable=SC2034
DESKTOP_BINARIES=(startplasma-x11 plasmashell kwin_x11 ksmserver dolphin)

desktop_session_start() {
  export XDG_CURRENT_DESKTOP="KDE"
  export XDG_SESSION_DESKTOP="KDE"
  export DESKTOP_SESSION="plasma"
  export KDE_FULL_SESSION="true"
  export KDE_SESSION_VERSION="5"
  exec startplasma-x11
}
