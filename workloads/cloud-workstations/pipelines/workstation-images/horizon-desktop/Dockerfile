# syntax=docker/dockerfile:1.4

# Copyright 2025-2026 Google LLC
#
# Modifications Copyright (c) 2026 Accenture, All Rights Reserved.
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

# Horizon desktop base image.
# Bootable X11 desktop on Xtigervnc, streamed to the browser by Selkies behind
# the preflight nginx, consuming horizon-preflight via BASE_IMAGE
# (COPY --from=preflight-provider /export/ /). DESKTOP selects one profile from
# desktops/ (packages, session, pinning and defaults).
# Upstream reference: sce-taid/cloud-workstations-custom-image-examples examples/images/gnome

ARG GCP_REGION=us-central1
ARG CWS_BASE_IMAGE_TAG=latest

ARG ALPINE_VERSION=3.19

# Published horizon-preflight image URI (Alpine /export/ provider).
ARG BASE_IMAGE

# Desktop profile: openbox-tint2, xfce, kde or gnome-x11.
ARG DESKTOP=kde

###############################################################
# Stage: asset-prep (Stage the selected profile, normalise modes)
###############################################################
FROM alpine:${ALPINE_VERSION} AS asset-prep
ARG DESKTOP
COPY assets/ /assets/
COPY desktops/ /desktops/
# Build contexts can carry 0770/0660 modes (umask 007 checkouts), and the
# desktop services read these files as the workstation user.
RUN set -eu; \
    case "${DESKTOP}" in \
      openbox-tint2|xfce|kde|gnome-x11) ;; \
      *) echo "Unsupported DESKTOP '${DESKTOP}' (openbox-tint2, xfce, kde or gnome-x11)" >&2; exit 1 ;; \
    esac; \
    profile="/desktops/${DESKTOP}"; \
    for file in packages session.sh pinning.sh; do \
      test -f "${profile}/${file}" || { echo "Missing ${profile}/${file}" >&2; exit 1; }; \
    done; \
    mkdir -p "/profile/rootfs/usr/local/lib/horizon-desktop/${DESKTOP}" /profile/rootfs/google/scripts/build/desktop_pinning; \
    if [ -d "${profile}/rootfs" ]; then cp -a "${profile}/rootfs/." /profile/rootfs/; fi; \
    if [ -d "${profile}/build-hooks.d" ]; then \
      mkdir -p /profile/rootfs/build-hooks.d && cp -a "${profile}/build-hooks.d/." /profile/rootfs/build-hooks.d/; \
    fi; \
    cp "${profile}/session.sh" "/profile/rootfs/usr/local/lib/horizon-desktop/${DESKTOP}/session.sh"; \
    cp "${profile}/pinning.sh" "/profile/rootfs/google/scripts/build/desktop_pinning/${DESKTOP}.sh"; \
    sed -e 's/#.*//' -e 's/[[:space:]]//g' -e '/^$/d' "${profile}/packages" > /profile/packages; \
    for tree in /assets /profile; do \
      find "${tree}" -type d -exec chmod 755 {} +; \
      find "${tree}" -type f -exec chmod 644 {} +; \
      find "${tree}" -type f -name '*.sh' -exec chmod 755 {} +; \
    done; \
    chmod 755 /assets/usr/local/bin/*

###############################################################
# Stage: preflight-provider (Transferred from preflight)
###############################################################
FROM ${BASE_IMAGE} AS preflight-provider

###############################################################
# Stage: Main System
###############################################################
FROM ${GCP_REGION}-docker.pkg.dev/cloud-workstations-images/predefined/base:${CWS_BASE_IMAGE_TAG}
# Re-declare global ARGs to make them available in this stage
ARG DEBIAN_FRONTEND=noninteractive
ARG GCP_REGION
ARG CWS_BASE_IMAGE_TAG
ARG DESKTOP
ARG INSTALL_GEMINI_CLI=true
ARG INSTALL_AGENT_DEVELOPMENT_KIT_PYTHON=true
ARG INSTALL_ANTIGRAVITY_AGENT=true
ARG ANTIGRAVITY_2_VERSION=2.2.1
ARG ANTIGRAVITY_2_INSTALL_MODE=tarball
ARG ANTIGRAVITY_2_TARBALL_URL=https://storage.googleapis.com/antigravity-public/antigravity-hub/2.2.1-5287492581195776/linux-x64/Antigravity.tar.gz
ARG ANTIGRAVITY_2_TARBALL_SHA256=a6ba77046f92aa1ce21d8a0c67495471af4c2be11ba624e5d935821969b20989
# Selkies is pinned to the latest stable 2.x release instead of a pre-release.
# The wheel itself is pure Python, but its pinned pixelflux dependency bundles
# GPL-2.0-or-later libx264 and libx265 (linked, not optional, whatever
# encoder is selected); recorded for the licence review and SBOM.
ARG SELKIES_VERSION=2.2.1
ARG SELKIES_WHEEL_URL=https://files.pythonhosted.org/packages/40/33/ece2923d078b414bed7c1e74e15ba83be34f77ecfc5092d58103bda3f210/selkies-2.2.1-py3-none-any.whl
ARG SELKIES_SHA256=18503b5c1491a04194f0a45fa10c547ffe5b4a24f33496ce5d56e97370a6a3cd
ARG GNOME_SHELL_EXTENSIONS="just-perfection-desktop@just-perfection:36"

ARG CURL_OPTS="-fsSL --retry 3 --connect-timeout 10 --max-time 300"
ARG DPKG_OPTS="-o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold"
ARG APT_OPTS="-y --no-install-recommends"

ARG BASE_PKGS="apt-transport-artifact-registry curl dbus-user-session dbus-x11 gettext-base gnome-keyring gnupg libsecret-tools nginx nftables openssh-server systemd unzip"
# X server plus the tools and libraries Selkies and pixelflux use at runtime
# (xrandr, cvt, xdotool, GBM, pixman, xkbcommon).
ARG DISPLAY_PKGS="libegl-mesa0 libegl1 libgbm1 libgl1-mesa-dri libglx-mesa0 libpixman-1-0 libxkbcommon0 python3-venv tigervnc-standalone-server x11-utils x11-xserver-utils xcvt xdotool"
# gnome-terminal is the terminal on every desktop (06_terminal_profile.sh).
ARG GUI_PKGS="adwaita-icon-theme at-spi2-core dconf-cli fonts-dejavu fonts-liberation fonts-noto-color-emoji fonts-ubuntu gnome-terminal xdg-utils"
ARG CHROME_PKGS="google-chrome-stable"
ARG ADK_PKGS="pipx python3-venv"
# Horizon gemini-mcp-agent runtime deps (Ubuntu Noble packages).
ARG HORIZON_PKGS="python3-requests python3-dotenv"
# Pinned Node.js for Gemini CLI (see assets/etc/apt/sources.list.d/nodesource.list).
ARG NODE_PKGS="nodejs"
ARG PURGE_PKGS="apache2* php*"
ARG HOLD_PKGS="apache2 apache2-bin apache2-data apache2-utils php*"
# Base image Docker and NVIDIA container runtime packages; nothing here runs containers.
ARG DOCKER_PKG_PATTERN="^(containerd|docker|libnvidia-container|nvidia-container-toolkit)"
# Base image apt sources for the removed Docker and NVIDIA container repositories.
ARG REMOVED_REPO_PATTERN="download\.docker\.com|nvidia\.github\.io"

# Early copy of APT configuration (keys, sources) and the profile package list.
COPY --from=asset-prep /assets/etc/apt/sources.list.d/* /etc/apt/sources.list.d/
COPY --from=asset-prep /assets/etc/apt/keyrings/* /etc/apt/keyrings/
COPY --from=asset-prep /profile/packages /tmp/desktop-packages

# Install and configure core system components (X server, desktop, Chrome, etc.)
# The base image's own 000_configure-docker.sh startup hook runs a blocking
# "service docker restart" on GPU hosts and deadlocks boot, so it goes with Docker.
RUN DESKTOP_PKGS="$(xargs < /tmp/desktop-packages)"; \
    INSTALL_PKGS="$BASE_PKGS $DISPLAY_PKGS $GUI_PKGS $CHROME_PKGS $HORIZON_PKGS $DESKTOP_PKGS"; \
    if [ "$INSTALL_AGENT_DEVELOPMENT_KIT_PYTHON" = "true" ]; then \
      INSTALL_PKGS="$INSTALL_PKGS $ADK_PKGS"; \
    fi; \
    if [ "$INSTALL_GEMINI_CLI" = "true" ]; then \
      INSTALL_PKGS="$INSTALL_PKGS $NODE_PKGS"; \
    fi; \
    for list in /etc/apt/sources.list.d/*; do \
      if [ -f "$list" ] && grep -qE "$REMOVED_REPO_PATTERN" "$list"; then rm -f "$list"; fi; \
    done; \
    rm -f /etc/workstation-startup.d/000_configure-docker.sh && \
    DOCKER_PKGS="$(dpkg-query -W -f='${db:Status-Abbrev} ${Package}\n' | awk -v re="$DOCKER_PKG_PATTERN" '$1 ~ /^.i/ && $2 ~ re {print $2}' | xargs)" && \
    if [ -n "$DOCKER_PKGS" ]; then apt-get purge -y $DOCKER_PKGS; fi && \
    apt-get update && \
    apt-get upgrade -y && \
    apt-get purge -y ${PURGE_PKGS} && \
    apt-mark hold ${HOLD_PKGS} && \
    apt-get install ${APT_OPTS} ${DPKG_OPTS} $INSTALL_PKGS && \
    dpkg-divert --add --rename --divert /usr/bin/google-chrome-stable.real /usr/bin/google-chrome-stable && \
    apt-get remove -y gnome-initial-setup && \
    apt-get remove -y --purge cloud-init && \
    rm -f /etc/xdg/autostart/update-notifier.desktop && \
    rm -rf /usr/lib/update-notifier/ && \
    apt-get autoremove -y && \
    apt-get clean && \
    rm -rf /var/lib/apt/lists/* /tmp/desktop-packages

# Selkies in its own venv so its pinned pixelflux/pcmflux never touch system Python.
RUN set -eu; \
    wheel="/tmp/$(basename "${SELKIES_WHEEL_URL}")"; \
    curl ${CURL_OPTS} -o "${wheel}" "${SELKIES_WHEEL_URL}"; \
    echo "${SELKIES_SHA256}  ${wheel}" | sha256sum -c -; \
    python3 -m venv /opt/selkies; \
    /opt/selkies/bin/pip install --no-cache-dir "${wheel}"; \
    rm -f "${wheel}"; \
    installed="$(/opt/selkies/bin/pip show selkies | sed -n 's/^Version: //p')"; \
    if [ "${installed}" != "${SELKIES_VERSION}" ]; then \
      echo "Selkies ${installed} installed, expected ${SELKIES_VERSION}" >&2; exit 1; \
    fi; \
    ln -sfn /opt/selkies/bin/selkies /usr/local/bin/selkies

# Merge remaining assets and the selected desktop profile into the container.
COPY --from=asset-prep /assets/ /
COPY --from=asset-prep /profile/rootfs/ /

# Pull in modular preflight assets and logic.
RUN rm -rf /var/www/html/*
COPY --from=preflight-provider /export/ /

# Bake build-time defaults into the environment for the hooks and entrypoint.
ARG HORIZON_DOMAIN
ARG GOOGLE_CLOUD_PROJECT
ENV DESKTOP="${DESKTOP}"
# The GPU driver mount only carries the OpenGL/EGL, display and NVENC libraries
# when these capabilities are requested.
ENV NVIDIA_DRIVER_CAPABILITIES="compute,utility,graphics,display,video"
ENV GCP_REGION="${GCP_REGION}"
ENV CWS_BASE_IMAGE_TAG="${CWS_BASE_IMAGE_TAG}"
ENV GNOME_SHELL_EXTENSIONS="${GNOME_SHELL_EXTENSIONS}"
ENV INSTALL_GEMINI_CLI="${INSTALL_GEMINI_CLI}"
ENV INSTALL_AGENT_DEVELOPMENT_KIT_PYTHON="${INSTALL_AGENT_DEVELOPMENT_KIT_PYTHON}"
ENV INSTALL_ANTIGRAVITY_AGENT="${INSTALL_ANTIGRAVITY_AGENT}"
ENV GOOGLE_CLOUD_PROJECT="${GOOGLE_CLOUD_PROJECT}"
ENV HORIZON_MCP_LIB="/usr/local/lib/horizon-mcp" \
    GEMINI_MCP_AGENT_PATH="/usr/local/bin/gemini-mcp-agent" \
    ANTIGRAVITY_MCP_AGENT_PATH="/usr/local/bin/antigravity-mcp-agent"

# systemd units do not inherit the container ENV; the desktop units read this file.
RUN printf '%s\n' \
      "DESKTOP=${DESKTOP}" \
      "DISPLAY=:1" \
      "XDG_RUNTIME_DIR=/run/user/1000" \
      "NVIDIA_DRIVER_CAPABILITIES=${NVIDIA_DRIVER_CAPABILITIES}" \
      > /etc/horizon-desktop.env && \
    chmod 644 /etc/horizon-desktop.env

# Perform centralized workstation configuration (hooks, packages, and integration).
RUN /google/scripts/build/configure_workstation.sh && \
    test -x /usr/local/bin/google-chrome-stable && \
    test -x /usr/bin/google-chrome-stable && \
    test -x /usr/bin/google-chrome-stable.real

# Horizon customizations inherited by all child IDE images.
# python3-requests / python3-dotenv are installed above via HORIZON_PKGS.
# Configure mcp-agent scripts
COPY --chmod=644 ./common-utils/mcp-agents/mcp_registry_client.py /usr/local/lib/horizon-mcp/mcp_registry_client.py
COPY --chmod=755 ./common-utils/mcp-agents/gemini_mcp_agent.py /usr/local/bin/gemini-mcp-agent
COPY --chmod=755 ./common-utils/mcp-agents/antigravity_mcp_agent.py /usr/local/bin/antigravity-mcp-agent
RUN sed -i 's/^\(HORIZON_DOMAIN = os.environ.get("HORIZON_DOMAIN", "\)##DOMAIN##\(")\)/\1'"${HORIZON_DOMAIN}"'\2/' /usr/local/lib/horizon-mcp/mcp_registry_client.py \
    && chmod 755 /usr/local/lib/horizon-mcp

# Antigravity 2.0 Agent (desktop app, not IDE) - inherited by the desktop thin-children
# (Android Studio, ASfP). Its wrapper runs on the X11 display.
COPY --chmod=755 ./common-utils/antigravity/install-antigravity-agent.sh /tmp/install-antigravity-agent.sh
COPY ./common-utils/antigravity/icon/antigravity.png /tmp/icon/antigravity.png
RUN if [ "$INSTALL_ANTIGRAVITY_AGENT" = "true" ]; then \
      ANTIGRAVITY_2_INSTALL_MODE="${ANTIGRAVITY_2_INSTALL_MODE}" \
      ANTIGRAVITY_2_VERSION="${ANTIGRAVITY_2_VERSION}" \
      ANTIGRAVITY_2_TARBALL_URL="${ANTIGRAVITY_2_TARBALL_URL}" \
      ANTIGRAVITY_2_TARBALL_SHA256="${ANTIGRAVITY_2_TARBALL_SHA256}" \
      /tmp/install-antigravity-agent.sh && \
      test -x /usr/local/bin/antigravity && \
      test -f /usr/share/applications/antigravity.desktop && \
      ! test -f /etc/xdg/autostart/antigravity.desktop; \
    fi && \
    rm -rf /tmp/install-antigravity-agent.sh /tmp/icon

# Fail the build, not the boot, when the display stack or the profile is incomplete.
RUN set -eu; \
    for bin in Xtigervnc xdpyinfo xrandr xset xdotool cvt dbus-run-session gnome-keyring-daemon gnome-terminal nginx nft selkies; do \
      command -v "${bin}" >/dev/null || { echo "Missing binary: ${bin}" >&2; exit 1; }; \
    done; \
    test -x /usr/local/bin/google-chrome-stable; \
    test -x /usr/bin/google-chrome-stable; \
    test -x /usr/bin/google-chrome-stable.real; \
    /opt/selkies/bin/python -c 'import selkies, pixelflux'; \
    test -r /etc/horizon-desktop.env; \
    session="/usr/local/lib/horizon-desktop/${DESKTOP}/session.sh"; \
    test -r "${session}"; \
    test -r "/google/scripts/build/desktop_pinning/${DESKTOP}.sh"; \
    desktop_bins="$(bash -c '. "$1"; echo "${DESKTOP_BINARIES[*]}"' _ "${session}")"; \
    test -n "${desktop_bins}"; \
    for bin in ${desktop_bins}; do \
      command -v "${bin}" >/dev/null || { echo "Missing ${DESKTOP} binary: ${bin}" >&2; exit 1; }; \
    done

# Entrypoint hands over execution to start_systemd.sh for final initialization.
ENTRYPOINT ["/google/scripts/entrypoint.sh"]
