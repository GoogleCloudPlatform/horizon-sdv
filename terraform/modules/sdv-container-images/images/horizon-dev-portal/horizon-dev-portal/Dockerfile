# Copyright (c) 2024-2026 Accenture, All Rights Reserved.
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

# SPDX-License-Identifier: Apache-2.0

# Built with images/ as the context, so paths are relative to it.
# CLI sources are staged into ./cli (terraform local_file, or copy tools/horizon/*.{go,mod,sum}).
ARG GO_VERSION
FROM golang:${GO_VERSION}-alpine AS cli
WORKDIR /src
COPY horizon-dev-portal/horizon-dev-portal/cli/ ./
ARG HORIZON_CLI_VERSION=dev
ARG HORIZON_CLI_COMMIT=unknown
ENV HORIZON_CLI_COMMIT=$HORIZON_CLI_COMMIT
# RUN_TESTS=false skips every suite in this image. -p 2 caps package parallelism under build load.
ARG RUN_TESTS=true
RUN if [ "$RUN_TESTS" = "true" ]; then CGO_ENABLED=0 go test -p 2 ./...; fi
RUN go run mkdist.go /out "$HORIZON_CLI_VERSION"

FROM node:22-alpine AS frontend
ENV HUSKY=0
WORKDIR /app
COPY horizon-dev-portal/horizon-dev-portal/package.json horizon-dev-portal/horizon-dev-portal/package-lock.json* horizon-dev-portal/horizon-dev-portal/.npmrc* ./
RUN npm ci
# bundle-docs.mjs copies horizon-sdv/docs and release-notes.md into the SPA.
# The image context has no repo checkout; Terraform stages that tree at doc-src/.
COPY horizon-dev-portal/horizon-dev-portal/ ./
# RUN_TESTS=false skips the suite: docker build --build-arg RUN_TESTS=false .
# VITEST_MAX_WORKERS caps the pool. Uncapped workers time out under build load.
ARG RUN_TESTS=true
ARG VITEST_MAX_WORKERS=2
RUN if [ "$RUN_TESTS" = "true" ]; then npm run test -- --maxWorkers="${VITEST_MAX_WORKERS}"; fi
RUN npm run build

FROM golang:${GO_VERSION}-alpine AS backend
# The working directory mirrors the repo layout so go.mod's replace ../../../shared/horizonauth resolves.
WORKDIR /src/horizon-dev-portal/horizon-dev-portal/proxy
COPY shared/horizonauth/ /src/shared/horizonauth/
COPY horizon-dev-portal/horizon-dev-portal/proxy/go.mod horizon-dev-portal/horizon-dev-portal/proxy/go.sum* ./
RUN go mod download
COPY horizon-dev-portal/horizon-dev-portal/proxy/ ./
# Test against the committed spa fixture.
ARG RUN_TESTS=true
RUN if [ "$RUN_TESTS" = "true" ]; then CGO_ENABLED=0 go test -p 2 ./...; fi
# The proxy embeds spa. COPY merges into an existing folder, so drop the fixture before adding the Vite build.
RUN rm -rf ./spa
COPY --from=frontend /app/dist ./spa
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /horizon-dev-portal .

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=backend /horizon-dev-portal /horizon-dev-portal
COPY --from=cli /out /cli-dist
USER nonroot:nonroot
EXPOSE 8080
ENTRYPOINT ["/horizon-dev-portal"]
