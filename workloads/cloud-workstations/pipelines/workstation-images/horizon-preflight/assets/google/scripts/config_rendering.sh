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

# This script renders the per-boot nginx routing and Preflight dashboard
# configuration from their templates.

set -euo pipefail

# Source common utilities
# shellcheck source=/dev/null
source /google/scripts/common.sh

# Renders configuration templates using envsubst.
render_templates() {
  local template_files=(
    "/etc/nginx/sites-available/default"
    "/var/www/html/config.js"
  )

  # The desktop is streamed over HTTP by Selkies; SSH is listed for information
  # only because it has no browser client.
  local supported_protocols="HTTP,SSH"
  export SUPPORTED_PROTOCOLS="${supported_protocols}"

  export DEFAULT_CLIENT_PROTOCOL="${DEFAULT_PROTOCOL:-HTTP}"

  # Technical metadata for the preflight page
  export HOSTNAME="$(hostname)"
  export UPLINK="${DEFAULT_CLIENT_PROTOCOL}"
  export TIMEOUT_MS="${DEFAULT_TIMEOUT_MS:-200000}"

  # Dynamic Nginx routing based on startup page presence
  if [[ -f "/var/www/html/startup.html" ]]; then
    export ROOT_REDIRECT="/startup.html"
    export PROXY_INTERCEPT_ON_OFF="on"
    export ERROR_PAGE_DIRECTIVE="error_page 502 503 504 = @startup_redirect;"
  else
    export ROOT_REDIRECT="${BACKEND_PROXY_PATH}"
    export PROXY_INTERCEPT_ON_OFF="off"
    export ERROR_PAGE_DIRECTIVE=""
  fi

  # Only HTTP has a browser client, so any other default (e.g. a legacy RDP) falls back to it.
  if [[ "${DEFAULT_CLIENT_PROTOCOL}" != "HTTP" ]]; then
    log "Warning: Requested DEFAULT_CLIENT_PROTOCOL (${DEFAULT_CLIENT_PROTOCOL}) has no browser client. Falling back to HTTP."
    export DEFAULT_CLIENT_PROTOCOL="HTTP"
    export UPLINK="HTTP"
  fi

  # Render standard config templates
  local file_path

  read -r -d '' allowed_vars << 'EOV' || true
$DEFAULT_CLIENT_PROTOCOL
$SUPPORTED_PROTOCOLS
$BACKEND_PROXY_PATH
$SELKIES_HOST
$SELKIES_PORT
$HOSTNAME
$UPLINK
$TIMEOUT_MS
$ROOT_REDIRECT
$PROXY_INTERCEPT_ON_OFF
$ERROR_PAGE_DIRECTIVE
$WORKSTATION_USER
$SSH_HOST
$SSH_PORT
EOV
  # Convert multi-line to single line for envsubst
  allowed_vars=$(echo "$allowed_vars" | tr '\n' ' ')

  for file_path in "${template_files[@]}"; do
    local template_path="${file_path}.template"
    if [[ -f "${template_path}" ]]; then
      log "Rendering template for ${file_path}"
      envsubst "$allowed_vars" < "${template_path}" > "${file_path}"
    else
      log "Warning: Template ${template_path} not found, skipping."
    fi
  done
}

# Ensures that all web assets are world-readable for Nginx (www-data).
fix_web_permissions() {
  log "Fixing permissions for /var/www/html..."
  # Ensure all files are readable and directories are searchable
  find /var/www/html -type d -exec chmod 755 {} +
  find /var/www/html -type f -exec chmod 644 {} +
}

# Ensures that all scripts are readable and executable.
fix_script_permissions() {
  log "Fixing permissions for scripts..."
  # X keeps subdirectories traversable and extensionless executables runnable,
  # which desktop session scripts started as the workstation user rely on.
  if [[ -d "/google/scripts" ]]; then
    chmod -R u=rwX,go=rX /google/scripts
    # Re-enable execution for .sh files
    chmod 755 /google/scripts/*.sh || true
  fi

  # Ensure /etc/workstation-startup.d are executable
  if [[ -d "/etc/workstation-startup.d" ]]; then
    chmod -R u=rwX,go=rX /etc/workstation-startup.d
    chmod 755 /etc/workstation-startup.d/*.sh || true
  fi
}

main() {
  # Avoid re-running if already rendered
  if [[ -f /run/config-rendered ]]; then
    log "Configuration already rendered, skipping."
    exit 0
  fi

  log_event SERVICE_STARTING "Rendering runtime configurations" SERVICE=config-rendering
  render_templates
  fix_web_permissions
  fix_script_permissions

  log_event SERVICE_READY "Configurations rendered" SERVICE=config-rendering
  touch /run/config-rendered
}

main "$@"
