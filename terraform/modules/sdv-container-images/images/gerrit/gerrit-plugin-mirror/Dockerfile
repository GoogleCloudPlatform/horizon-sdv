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
#
# gerrit-plugin-mirror: nginx image with the Gerrit plugins that k8s-gerrit
# does not ship. gerrit-init downloads them by plain HTTP from this image.
#
# The object path below must match gerrit.plugins.mirrored[].object in
# gitops/apps/gerrit/values.yaml. A mismatch is a 404 when Gerrit starts.
# The sha1 must match gerrit.plugins.mirrored[].sha1. The build fails when
# the repacked JAR differs.
#
# NGINX_VERSION is tools.nginx.tag from versions.yaml, passed as a build-arg
# (same value as config.nginx.tag). There is no default: a build without it
# is not the image GitOps runs.
#
# Classic builder only: multi-stage COPY --from, no BuildKit RUN mounts.
# A first build takes about 4 minutes (Bazel).

ARG NGINX_VERSION

FROM --platform=linux/amd64 eclipse-temurin:21-jdk@sha256:8ad118b146aa92da815b576441acd6b42b38236797ad0b6edc8c200b85bb0734 AS builder

ARG BAZELISK_URL=https://github.com/bazelbuild/bazelisk/releases/download/v1.25.0/bazelisk-linux-amd64
ARG BAZELISK_SHA256=fd8fdff418a1758887520fa42da7e6ae39aefc788cf5e7f7bb8db6934d279fc4

RUN apt-get update -qq \
 && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends \
      git python3 python-is-python3 zip unzip curl ca-certificates build-essential \
 && rm -rf /var/lib/apt/lists/* \
 && curl -fsSL -o /usr/local/bin/bazelisk "${BAZELISK_URL}" \
 && echo "${BAZELISK_SHA256}  /usr/local/bin/bazelisk" | sha256sum -c --quiet \
 && chmod 755 /usr/local/bin/bazelisk

COPY repack.py /src/repack.py

# Pinned Apache 2.0 sources. zookeeper-refdb has no Apache branch newer than stable-3.12.
ARG GERRIT_COMMIT=c1761b65b6665460487eee7378c21bd3d325d68a
ARG ZOOKEEPER_REFDB_COMMIT=04b3cb44776593a54a504da59e6e5c63592a2b81
ARG GLOBAL_REFDB_COMMIT=dfca5ff2654b5fbcba7e670a91f6580049442765
ARG ZOOKEEPER_REFDB_SHA1=eea1b3fc362cc8cdeddc006601ec868d0d48be22

# The build runs as a non-root user. Bazel's sandbox refuses to run as root
# inside an unprivileged build, and the known-good sha1 was produced this way.
RUN set -eu \
 && groupadd -g 10001 builder \
 && useradd -u 10001 -g 10001 -m -d /home/builder builder \
 && chown -R builder:builder /src \
 && su builder -c "set -eu; \
      export HOME=/home/builder USER=builder PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin; \
      cd /src; \
      git clone -q --filter=blob:none --no-checkout https://gerrit.googlesource.com/gerrit; \
      git -C gerrit checkout -q ${GERRIT_COMMIT}; \
      git -C gerrit submodule update -q --init --recursive --filter=blob:none; \
      git clone -q --filter=blob:none --no-checkout https://gerrit.googlesource.com/plugins/zookeeper-refdb gerrit/plugins/zookeeper-refdb; \
      git -C gerrit/plugins/zookeeper-refdb checkout -q ${ZOOKEEPER_REFDB_COMMIT}; \
      git clone -q --filter=blob:none --no-checkout https://gerrit.googlesource.com/modules/global-refdb gerrit/plugins/global-refdb; \
      git -C gerrit/plugins/global-refdb checkout -q ${GLOBAL_REFDB_COMMIT}; \
      ln -sf zookeeper-refdb/external_plugin_deps.bzl gerrit/plugins/external_plugin_deps.bzl; \
      cd gerrit; \
      bazelisk build plugins/zookeeper-refdb; \
      python3 /src/repack.py bazel-bin/plugins/zookeeper-refdb/zookeeper-refdb.jar /src/zookeeper-refdb.jar; \
      unzip -p /src/zookeeper-refdb.jar META-INF/MANIFEST.MF | grep -E 'Implementation-Version|Gerrit-ApiVersion'; \
      echo \"${ZOOKEEPER_REFDB_SHA1}  /src/zookeeper-refdb.jar\" | sha1sum -c --quiet; \
      chmod 644 /src/zookeeper-refdb.jar"

ARG NGINX_VERSION
FROM --platform=linux/amd64 nginx:${NGINX_VERSION}

# Owned by root and readable by nginx (UID 101). The image user matches the
# Deployment, which runs as that UID with a read-only root filesystem, so this
# path must stay on the image and must not be hidden by a volume.
COPY --from=builder /src/zookeeper-refdb.jar /srv/plugins/zookeeper-refdb/v3.3.0-44-g04b3cb4/zookeeper-refdb.jar
RUN chown root:root /srv/plugins/zookeeper-refdb/v3.3.0-44-g04b3cb4/zookeeper-refdb.jar \
 && chmod 644 /srv/plugins/zookeeper-refdb/v3.3.0-44-g04b3cb4/zookeeper-refdb.jar \
 && chmod 755 /srv /srv/plugins /srv/plugins/zookeeper-refdb /srv/plugins/zookeeper-refdb/v3.3.0-44-g04b3cb4

USER nginx
EXPOSE 8080
