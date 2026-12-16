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
# (COPY --from=preflight-provider /export/ /). The desktop is XFCE4.
# Upstream reference: sce-taid/cloud-workstations-custom-image-examples examples/images/gnome

ARG GCP_REGION=us-central1
ARG CWS_BASE_IMAGE_TAG=latest

ARG ALPINE_VERSION=3.24

# tools.go.version from versions.yaml, passed as build-arg GO_VERSION.
ARG GO_VERSION

# Published horizon-preflight image URI (Alpine /export/ provider).
ARG BASE_IMAGE

###############################################################
# Stage: horizon-cli (tools/horizon; not Developer Portal /api/cli)
###############################################################
FROM golang:${GO_VERSION}-alpine AS horizon-cli
WORKDIR /src
COPY ./tools/horizon ./
# Same source as the Developer Portal image tag: versions.yaml components.horizoncore.
COPY versions.yaml /tmp/versions.yaml
RUN ver="$(awk '/^[[:space:]]*horizoncore:/ { gsub(/["[:space:]]/, "", $2); print $2; exit }' /tmp/versions.yaml)" && \
    test -n "${ver}" && \
    built="$(date -u +%Y-%m-%dT%H:%M:%SZ)" && \
    CGO_ENABLED=0 go build -trimpath \
      -ldflags="-s -w -X github.com/horizon-sdv/horizon/internal.version=${ver} -X github.com/horizon-sdv/horizon/internal.buildDate=${built}" \
      -o /horizon .

###############################################################
# Stage: asset-prep (Normalise asset modes)
###############################################################
FROM alpine:${ALPINE_VERSION} AS asset-prep
COPY assets/ /assets/
# Build contexts can carry 0770/0660 modes (umask 007 checkouts), and the
# desktop services read these files as the workstation user.
RUN set -eu; \
    find /assets -type d -exec chmod 755 {} +; \
    find /assets -type f -exec chmod 644 {} +; \
    find /assets -type f -name '*.sh' -exec chmod 755 {} +; \
    chmod 755 /assets/usr/local/bin/*

###############################################################
# Stage: preflight-provider (Transferred from preflight)
###############################################################
FROM ${BASE_IMAGE} AS preflight-provider

###############################################################
# Stage: pixelflux-builder (GPL-free pixelflux wheel)
###############################################################
# The published pixelflux wheels always bundle GPL-2.0-or-later libx264 and
# libx265. Built here with PIXELFLUX_ENABLE_GPL=0, OpenH264 (BSD-2-Clause) and
# kvazaar (BSD-3-Clause) are the software H.264 and H.265 encoders instead.
# Same base as the main stage, so glibc and CPython 3.12 match the runtime.
FROM ${GCP_REGION}-docker.pkg.dev/cloud-workstations-images/predefined/base:${CWS_BASE_IMAGE_TAG} AS pixelflux-builder
ARG DEBIAN_FRONTEND=noninteractive
ARG APT_OPTS="-y --no-install-recommends"
# PyPI has no pixelflux sdist: build the release tag, checked by tarball sha256
# and by the commit the archive records.
ARG PIXELFLUX_VERSION=2.2.3
ARG PIXELFLUX_COMMIT=5c78910e524539a2b801433303ee61dd04f42a51
ARG PIXELFLUX_TARBALL_SHA256=99e615711093dbc6f2744fb9445a7db76f92da37e57371aa6c6f95f14d4c29dc
# Ubuntu Noble does not package kvazaar 2.3.2, the first release pixelflux accepts.
ARG KVAZAAR_VERSION=2.3.2
ARG KVAZAAR_COMMIT=6040962bed5cc68c5ad01234c38c08b8b2822068
# pixelflux needs Rust 1.89 or newer, using recent stable at the time of implementing this file.
# checksum is read from the official manifest available at the url:
# https://static.rust-lang.org/dist/channel-rust-<version>.toml
# by lookup into pkg.rust.target.x86_64-unknown-linux-gnu hash
ARG RUST_VERSION=1.89.0
ARG RUST_TARBALL_SHA256=542f517d0624cbee516627221482b166bf0ffe5fd560ec32beb778c01f5c99b6
# No libx264-dev or libx265-dev on purpose.
ARG PIXELFLUX_BUILD_PKGS="binutils build-essential ca-certificates clang cmake curl git libclang-dev libdav1d-dev libde265-dev libdrm-dev libgbm-dev libinput-dev libpixman-1-dev libsvtav1enc-dev libudev-dev libvpx-dev libwayland-dev libx11-dev libxext-dev libxfixes-dev libxkbcommon-dev nasm patchelf pkg-config python3-dev python3-venv"

RUN set -eux; \
    apt-get update; \
    apt-get install ${APT_OPTS} ${PIXELFLUX_BUILD_PKGS}; \
    rm -rf /var/lib/apt/lists/*

# Standalone toolchain, pinned by sha256. rustup-init's URL is unversioned and
# its checksum is published beside it, so a changed installer would still verify.
RUN set -eux; \
    url="https://static.rust-lang.org/dist/rust-${RUST_VERSION}-x86_64-unknown-linux-gnu.tar.gz"; \
    curl --proto '=https' --tlsv1.2 -fsSL -o /tmp/rust.tar.gz "${url}"; \
    echo "${RUST_TARBALL_SHA256}  /tmp/rust.tar.gz" | sha256sum -c -; \
    tar -xzf /tmp/rust.tar.gz -C /tmp; \
    "/tmp/rust-${RUST_VERSION}-x86_64-unknown-linux-gnu/install.sh" \
      --prefix=/usr/local \
      --components=rustc,cargo,rust-std-x86_64-unknown-linux-gnu; \
    rm -rf /tmp/rust.tar.gz "/tmp/rust-${RUST_VERSION}-x86_64-unknown-linux-gnu"

RUN set -eux; \
    git init -q /tmp/kvazaar; \
    cd /tmp/kvazaar; \
    git fetch -q --depth 1 https://github.com/ultravideo/kvazaar.git "refs/tags/v${KVAZAAR_VERSION}:refs/tags/v${KVAZAAR_VERSION}"; \
    test "$(git rev-parse 'FETCH_HEAD^{commit}')" = "${KVAZAAR_COMMIT}"; \
    git checkout -q "${KVAZAAR_COMMIT}"; \
    cmake -B build -DCMAKE_BUILD_TYPE=Release -DCMAKE_INSTALL_PREFIX=/usr/local -DCMAKE_INSTALL_LIBDIR=lib -DBUILD_SHARED_LIBS=ON; \
    cmake --build build -j"$(nproc)"; \
    cmake --install build; \
    ldconfig; \
    rm -rf /tmp/kvazaar

COPY pixelflux-build-requirements.txt /tmp/pixelflux-build-requirements.txt

ENV PIXELFLUX_ENABLE_GPL=0 \
    PKG_CONFIG_PATH="/usr/local/lib/pkgconfig" \
    LD_LIBRARY_PATH="/usr/local/lib"
RUN set -eux; \
    curl -fsSL -o /tmp/pixelflux.tar.gz "https://github.com/selkies-project/pixelflux/archive/refs/tags/${PIXELFLUX_VERSION}.tar.gz"; \
    echo "${PIXELFLUX_TARBALL_SHA256}  /tmp/pixelflux.tar.gz" | sha256sum -c -; \
    test "$(gzip -dc /tmp/pixelflux.tar.gz | git get-tar-commit-id)" = "${PIXELFLUX_COMMIT}"; \
    mkdir /tmp/pixelflux; \
    tar -xzf /tmp/pixelflux.tar.gz -C /tmp/pixelflux --strip-components=1; \
    python3 -m venv /opt/build-venv; \
    /opt/build-venv/bin/pip install --no-cache-dir --no-deps --require-hashes -r /tmp/pixelflux-build-requirements.txt; \
    cd /tmp/pixelflux; \
    cargo fetch --locked --manifest-path pixelflux/Cargo.toml; \
    /opt/build-venv/bin/pip wheel --no-cache-dir --no-deps --no-build-isolation -w /tmp/wheelhouse .; \
    PATH="/opt/build-venv/bin:${PATH}" auditwheel repair -w /wheels /tmp/wheelhouse/pixelflux-*.whl \
      --exclude libgbm.so.1 --exclude libEGL.so.1 \
      --exclude libgobject-2.0.so.0 --exclude libglib-2.0.so.0 --exclude libgmodule-2.0.so.0 \
      --exclude libffi.so.6 --exclude libffi.so.7 --exclude libffi.so.8 \
      --exclude libxkbcommon.so.0 --exclude libpixman-1.so.0 \
      --exclude libstdc++.so.6 --exclude libgcc_s.so.1 --exclude libz.so.1 --exclude liblzma.so.5 \
      --exclude libX11.so.6 --exclude libXext.so.6 --exclude libXfixes.so.3 --exclude libxcb.so.1 \
      --exclude libxcb-dri3.so.0 --exclude libxcb-shm.so.0 --exclude libxcb-render.so.0

# Fail the build, not a licence review, if any GPL codec made it into the wheel.
RUN set -eux; \
    mkdir /tmp/verify; \
    python3 -m zipfile -e /wheels/pixelflux-*.whl /tmp/verify; \
    if find /tmp/verify \( -name 'libx264*' -o -name 'libx265*' \) | grep -q .; then \
      echo "GPL codec library bundled in the pixelflux wheel" >&2; exit 1; \
    fi; \
    readelf -d /tmp/verify/pixelflux*.so | tee /tmp/needed.txt; \
    if grep -E 'NEEDED.*(libx264|libx265)' /tmp/needed.txt; then \
      echo "pixelflux links a GPL codec library" >&2; exit 1; \
    fi; \
    rm -rf /tmp/verify /tmp/needed.txt

###############################################################
# Stage: gtk3-builder (GTK 3.24.52, X11 + Wayland ABI, runtime X11, prefix /opt/gtk3)
###############################################################
FROM ${GCP_REGION}-docker.pkg.dev/cloud-workstations-images/predefined/base:${CWS_BASE_IMAGE_TAG} AS gtk3-builder
ARG DEBIAN_FRONTEND=noninteractive
ARG APT_OPTS="-y --no-install-recommends"
ARG GTK_VERSION=3.24.52
# https://download.gnome.org/sources/gtk/3.24/gtk-3.24.52.sha256sum
ARG GTK_TARBALL_SHA256=80931fa472a77b9a164f6740e3c0b444fac6770054632d35a7ff9d679e5e7b9f
# libwayland-dev is required so gdk_wayland_display_get_type exists in libgtk-3; Ubuntu
# XFCE links libxfce4ui against that symbol even on pure X11 sessions.
ARG GTK_BUILD_PKGS="binutils build-essential ca-certificates curl gettext libatk-bridge2.0-dev libatk1.0-dev libcairo2-dev libepoxy-dev libfontconfig-dev libfribidi-dev libgdk-pixbuf-2.0-dev libglib2.0-dev libharfbuzz-dev libpango1.0-dev libpixman-1-dev libpng-dev libthai-dev libtiff-dev libwayland-dev wayland-protocols libx11-dev libxcomposite-dev libxcursor-dev libxdamage-dev libxext-dev libxfixes-dev libxi-dev libxinerama-dev libxkbcommon-dev libxrandr-dev libxtst-dev meson ninja-build pkg-config python3-dev"

RUN set -eux; \
    apt-get update; \
    apt-get install ${APT_OPTS} ${GTK_BUILD_PKGS}; \
    rm -rf /var/lib/apt/lists/*

RUN set -eux; \
    url="https://download.gnome.org/sources/gtk/3.24/gtk-${GTK_VERSION}.tar.xz"; \
    curl --proto '=https' --tlsv1.2 -fsSL -o /tmp/gtk.tar.xz "${url}"; \
    echo "${GTK_TARBALL_SHA256}  /tmp/gtk.tar.xz" | sha256sum -c -; \
    mkdir /tmp/gtk-src; \
    tar -xJf /tmp/gtk.tar.xz -C /tmp/gtk-src --strip-components=1; \
    meson setup /tmp/gtk-build /tmp/gtk-src \
      --prefix=/opt/gtk3 \
      --libdir=lib/x86_64-linux-gnu \
      --buildtype=release \
      --strip \
      -Dx11_backend=true \
      -Dwayland_backend=true \
      -Dbroadway_backend=false \
      -Ddemos=false \
      -Dexamples=false \
      -Dtests=false \
      -Dinstalled_tests=false \
      -Dgtk_doc=false \
      -Dintrospection=false \
      -Dman=false; \
    ninja -C /tmp/gtk-build; \
    ninja -C /tmp/gtk-build install; \
    test -f /opt/gtk3/lib/x86_64-linux-gnu/libgtk-3.so.0; \
    rm -rf /opt/gtk3/include /opt/gtk3/lib/x86_64-linux-gnu/pkgconfig /opt/gtk3/share/aclocal; \
    rm -rf /tmp/gtk.tar.xz /tmp/gtk-src /tmp/gtk-build

###############################################################
# Stage: Main System
###############################################################
FROM ${GCP_REGION}-docker.pkg.dev/cloud-workstations-images/predefined/base:${CWS_BASE_IMAGE_TAG}
# Re-declare global ARGs to make them available in this stage
ARG DEBIAN_FRONTEND=noninteractive
ARG GCP_REGION
ARG CWS_BASE_IMAGE_TAG
ARG INSTALL_GEMINI_CLI=true
ARG INSTALL_AGENT_DEVELOPMENT_KIT_PYTHON=true
ARG INSTALL_ANTIGRAVITY_AGENT=true
ARG INSTALL_HORIZON_CLI=true
ARG ANTIGRAVITY_2_VERSION=2.2.1
ARG ANTIGRAVITY_2_INSTALL_MODE=tarball
ARG ANTIGRAVITY_2_TARBALL_URL=https://storage.googleapis.com/antigravity-public/antigravity-hub/2.2.1-5287492581195776/linux-x64/Antigravity.tar.gz
ARG ANTIGRAVITY_2_TARBALL_SHA256=a6ba77046f92aa1ce21d8a0c67495471af4c2be11ba624e5d935821969b20989
# Selkies is pinned to the latest stable 2.x release instead of a pre-release.
# Must match the selkies pin in selkies-requirements.txt.
ARG SELKIES_VERSION=2.2.1

ARG DPKG_OPTS="-o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold"
ARG APT_OPTS="-y --no-install-recommends"

ARG BASE_PKGS="apt-transport-artifact-registry curl dbus-user-session dbus-x11 gettext-base gnome-keyring gnupg libsecret-tools nginx nftables openssh-server systemd unzip"
# X server plus the tools and libraries Selkies and pixelflux use at runtime
# (xrandr, cvt, xdotool, GBM, pixman, xkbcommon).
ARG DISPLAY_PKGS="libegl-mesa0 libegl1 libgbm1 libgl1-mesa-dri libglx-mesa0 libpixman-1-0 libxkbcommon0 python3-venv tigervnc-standalone-server x11-utils x11-xserver-utils xcvt xdotool"
# gnome-terminal is the terminal (06_terminal_profile.sh).
ARG GUI_PKGS="adwaita-icon-theme at-spi2-core dconf-cli fonts-dejavu fonts-liberation fonts-noto-color-emoji fonts-ubuntu gnome-terminal librsvg2-common xdg-utils"
ARG CHROME_PKGS="google-chrome-stable"
# XFCE4 on X11. Avoids the libavcodec60/libx264/libx265 dependency chain.
# Installed without recommends.
ARG DESKTOP_PKGS="xfce4 xfce4-terminal thunar xfce4-goodies greybird-gtk-theme elementary-xfce-icon-theme"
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

# Early copy of APT configuration (keys, sources).
COPY --from=asset-prep /assets/etc/apt/sources.list.d/* /etc/apt/sources.list.d/
COPY --from=asset-prep /assets/etc/apt/keyrings/* /etc/apt/keyrings/

# Install and configure core system components (X server, desktop, Chrome, etc.)
# The base image's own 000_configure-docker.sh startup hook runs a blocking
# "service docker restart" on GPU hosts and deadlocks boot, so it goes with Docker.
RUN INSTALL_PKGS="$BASE_PKGS $DISPLAY_PKGS $GUI_PKGS $CHROME_PKGS $HORIZON_PKGS $DESKTOP_PKGS"; \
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
    apt-get remove -y --purge cloud-init && \
    rm -f /etc/xdg/autostart/update-notifier.desktop && \
    rm -rf /usr/lib/update-notifier/ && \
    apt-get autoremove -y && \
    apt-get clean && \
    rm -rf /var/lib/apt/lists/*

# Source-built GTK 3.24.52 (see gtk3-builder). 00-gtk3.conf sorts before distro multilib paths.
COPY --from=gtk3-builder /opt/gtk3 /opt/gtk3
RUN set -eu; \
    printf '%s\n' /opt/gtk3/lib/x86_64-linux-gnu > /etc/ld.so.conf.d/00-gtk3.conf; \
    ldconfig; \
    for lib in libgtk-3.so.0 libgdk-3.so.0; do \
      resolved="$(ldconfig -p | awk -v lib="${lib}" '$1 == lib {print $NF; exit}')"; \
      case "${resolved}" in /opt/gtk3/*) ;; *) \
        echo "${lib} did not resolve under /opt/gtk3: ${resolved}" >&2; exit 1 ;; \
      esac; \
    done; \
    ldd /usr/bin/xfwm4 | grep -q 'libgtk-3.so.0 => /opt/gtk3/'; \
    ldd /usr/bin/xfwm4 | grep -q 'libgdk-3.so.0 => /opt/gtk3/'

# Selkies in its own venv so its pinned pixelflux/pcmflux never touch system Python.
# Hashed requirements are the full dependency set minus pixelflux, which comes from
# the GPL-free wheel built in the pixelflux-builder stage.
COPY selkies-requirements.txt /tmp/selkies-requirements.txt
COPY --from=pixelflux-builder /wheels/ /tmp/wheels/
RUN set -eu; \
    python3 -m venv /opt/selkies; \
    /opt/selkies/bin/pip install --no-cache-dir --no-deps --require-hashes -r /tmp/selkies-requirements.txt; \
    /opt/selkies/bin/pip install --no-cache-dir --no-deps /tmp/wheels/pixelflux-*.whl; \
    /opt/selkies/bin/pip check; \
    rm -rf /tmp/selkies-requirements.txt /tmp/wheels; \
    installed="$(/opt/selkies/bin/pip show selkies | sed -n 's/^Version: //p')"; \
    if [ "${installed}" != "${SELKIES_VERSION}" ]; then \
      echo "Selkies ${installed} installed, expected ${SELKIES_VERSION}" >&2; exit 1; \
    fi; \
    ln -sfn /opt/selkies/bin/selkies /usr/local/bin/selkies

# Merge remaining assets into the container.
COPY --from=asset-prep /assets/ /

# Pull in modular preflight assets and logic.
RUN rm -rf /var/www/html/*
COPY --from=preflight-provider /export/ /

# Bake build-time defaults into the environment for the hooks and entrypoint.
ARG HORIZON_DOMAIN
ARG GOOGLE_CLOUD_PROJECT
# The GPU driver mount only carries the OpenGL/EGL, display and NVENC libraries
# when these capabilities are requested.
ENV NVIDIA_DRIVER_CAPABILITIES="compute,utility,graphics,display,video"
ENV GCP_REGION="${GCP_REGION}"
ENV CWS_BASE_IMAGE_TAG="${CWS_BASE_IMAGE_TAG}"
ENV INSTALL_GEMINI_CLI="${INSTALL_GEMINI_CLI}"
ENV INSTALL_AGENT_DEVELOPMENT_KIT_PYTHON="${INSTALL_AGENT_DEVELOPMENT_KIT_PYTHON}"
ENV INSTALL_ANTIGRAVITY_AGENT="${INSTALL_ANTIGRAVITY_AGENT}"
ENV INSTALL_HORIZON_CLI="${INSTALL_HORIZON_CLI}"
ENV GOOGLE_CLOUD_PROJECT="${GOOGLE_CLOUD_PROJECT}"
ENV HORIZON_MCP_LIB="/usr/local/lib/horizon-mcp" \
    GEMINI_MCP_AGENT_PATH="/usr/local/bin/gemini-mcp-agent" \
    ANTIGRAVITY_MCP_AGENT_PATH="/usr/local/bin/antigravity-mcp-agent"

# systemd units do not inherit the container ENV; the desktop units read this file.
RUN printf '%s\n' \
      "DISPLAY=:1" \
      "XDG_RUNTIME_DIR=/run/user/1000" \
      "GDK_BACKEND=x11" \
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

# Horizon CLI on default PATH; inherited by the desktop thin-children (Android Studio, ASfP).
COPY --from=horizon-cli /horizon /tmp/horizon-cli-bin
COPY --chmod=755 ./common-utils/horizon-cli/install-horizon-cli.sh /tmp/install-horizon-cli.sh
RUN if [ "$INSTALL_HORIZON_CLI" = "true" ]; then \
      HORIZON_CLI_BIN=/tmp/horizon-cli-bin \
      INSTALL_HORIZON_CLI="${INSTALL_HORIZON_CLI}" \
      /tmp/install-horizon-cli.sh && \
      test -x /usr/local/bin/horizon; \
    fi && \
    rm -f /tmp/install-horizon-cli.sh /tmp/horizon-cli-bin

# Fail the build, not the boot, when the display stack or the desktop is incomplete.
RUN set -eu; \
    for bin in Xtigervnc xdpyinfo xrandr xset xdotool cvt dbus-run-session gnome-keyring-daemon gnome-terminal nginx nft selkies \
      startxfce4 xfce4-session xfwm4 xfdesktop thunar; do \
      command -v "${bin}" >/dev/null || { echo "Missing binary: ${bin}" >&2; exit 1; }; \
    done; \
    for lib in libgtk-3.so.0 libgdk-3.so.0; do \
      resolved="$(ldconfig -p | awk -v lib="${lib}" '$1 == lib {print $NF; exit}')"; \
      case "${resolved}" in /opt/gtk3/*) ;; *) echo "${lib} not from /opt/gtk3" >&2; exit 1 ;; esac; \
    done; \
    if dpkg-query -W -f='${db:Status-Abbrev} ${Package}\n' | grep -qE '^.i +(libavcodec|libx264|libx265)'; then \
      echo "GPL codec package present in runtime image" >&2; exit 1; \
    fi; \
    test -x /usr/local/bin/google-chrome-stable; \
    test -x /usr/bin/google-chrome-stable; \
    test -x /usr/bin/google-chrome-stable.real; \
    /opt/selkies/bin/python -c 'import selkies, pixelflux'; \
    test -r /etc/horizon-desktop.env

# Entrypoint hands over execution to start_systemd.sh for final initialization.
ENTRYPOINT ["/google/scripts/entrypoint.sh"]
