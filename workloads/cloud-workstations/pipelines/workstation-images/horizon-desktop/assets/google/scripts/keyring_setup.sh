#!/bin/bash

# Copyright 2025-2026 Google LLC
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

# keyring_setup.sh: Desktop-agnostic Secret Service setup (gnome-keyring).
# Sourced by horizon_session.sh inside the session D-Bus bus, before the
# desktop starts its XDG autostart applications.

# Seconds to wait for a stopped gnome-keyring-daemon to exit.
KEYRING_STOP_TIMEOUT=5

# Initializes the login keyring with a blank password. The desktop session is
# started without a PAM login, so nothing else ever unlocks it, and Chrome,
# Antigravity and the IDEs would race against a locked keyring and display an
# authentication prompt (or fail OAuth token storage). Prefer unlocking the
# existing keyring. If that fails, stop the daemon before recreating the store
# so it cannot retain a stale collection in memory.
setup_keyring() {
  if ! command -v gnome-keyring-daemon >/dev/null 2>&1; then
    log "gnome-keyring-daemon not installed; skipping keyring setup."
    return 0
  fi

  # The daemon must register on the bus the desktop uses, so this runs as the
  # workstation user inside that bus rather than from a root unit.
  if (( EUID == 0 )); then
    log "error: setup_keyring must run as the workstation user, not root."
    return 1
  fi
  if [[ -z "${DBUS_SESSION_BUS_ADDRESS:-}" ]]; then
    log "error: no D-Bus session bus; cannot initialize the keyring."
    return 1
  fi

  log "Initializing gnome-keyring..."
  local keyring_dir="${HOME}/.local/share/keyrings"
  mkdir -p "${keyring_dir}"

  # Querying the Locked property is non-interactive. Do not use secret-tool as
  # a probe: attempting to store a secret in a locked collection opens the
  # authentication dialog that this setup is intended to prevent.
  keyring_unlocked() {
    busctl --user get-property org.freedesktop.secrets \
      /org/freedesktop/secrets/collection/login \
      org.freedesktop.Secret.Collection Locked 2>/dev/null | grep -q 'false'
  }

  unlock_keyring() {
    printf '\n' | gnome-keyring-daemon --unlock >/dev/null
  }

  stop_keyring_daemon() {
    local waited=0
    # The kernel truncates the process name to 15 characters.
    pkill -u "${EUID}" -x gnome-keyring-d 2>/dev/null || true
    while pgrep -u "${EUID}" -x gnome-keyring-d >/dev/null 2>&1; do
      if (( waited >= KEYRING_STOP_TIMEOUT )); then
        log "warning: gnome-keyring-daemon still running after ${KEYRING_STOP_TIMEOUT}s."
        break
      fi
      sleep 1
      waited=$((waited + 1))
    done
  }

  start_keyring_daemon() {
    gnome-keyring-daemon --start --components=secrets >/dev/null
  }

  reset_keyring_store() {
    log "Resetting keyring store under ${keyring_dir} (unlock failed or store unusable)..."
    stop_keyring_daemon
    rm -rf "${keyring_dir}"
    mkdir -p "${keyring_dir}"
    start_keyring_daemon || log "warning: gnome-keyring-daemon --start exited $?"
  }

  local unlock_rc=0
  unlock_keyring || unlock_rc=$?
  if (( unlock_rc != 0 )); then
    log "warning: gnome-keyring-daemon --unlock exited ${unlock_rc}"
  fi

  if keyring_unlocked; then
    log "GNOME keyring is unlocked."
    return 0
  fi

  log "error: keyring unlock verification failed; recreating blank-password login keyring."
  reset_keyring_store

  unlock_rc=0
  unlock_keyring || unlock_rc=$?
  if (( unlock_rc != 0 )); then
    log "error: gnome-keyring-daemon --unlock after reset exited ${unlock_rc}"
  fi

  if keyring_unlocked; then
    log "GNOME keyring recreated and unlocked."
  else
    log "error: GNOME keyring remains unusable after reset; Electron apps may fail OAuth token storage."
    return 1
  fi
}
