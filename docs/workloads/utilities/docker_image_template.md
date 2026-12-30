<!-- Copyright (c) 2026 Accenture, All Rights Reserved.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

        http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License. -->

# Docker Image Template

## Table of contents
- [Introduction](#introduction)
- [Prerequisites](#prerequisites)
- [Environment Variables/Parameters](#environment-variables)
- [System Variables](#system-variables)

## Introduction <a name="introduction"></a>

This pipeline builds the container image used on Kubernetes by the Utilities jobs (GCS storage utilities, Gemini AI Assistant).

This need only be run once, or when Dockerfile is updated. There is an option not to push the resulting image to the registry, so that devs can test their changes before committing the image.

### References
- [buildkit](https://hub.docker.com/r/moby/buildkit)

## Prerequisites<a name="prerequisites"></a>

This depends only on [`buildkit`](https://hub.docker.com/r/moby/buildkit) which should be installed by default.

## Environment Variables/Parameters <a name="environment-variables"></a>

**Jenkins Parameters:** Defined in the groovy job definition `groovy/job.groovy`.

### `IMAGE_TAG`

This is the tag that will be applied when the container image is pushed to the registry. For the current release we
simply use `latest` because all pipelines that depend on this container image are using `latest`.

The tag may contain letters, digits, `.`, `_`, and `-`. A space or shell character is refused before the build starts.

### `LINUX_DISTRIBUTION`

Define the Linux Distribution to create the Docker image from. Values must be supported by the Dockerfile `FROM` instruction, for example `debian:12`, `ubuntu:22.04`, or `ubuntu:jammy-20251203`. The value must be one image name, a colon, and a tag. A space or shell character is refused before the build starts.

### `NO_PUSH`

Build the container image but don't push to the registry.

### `BUILDKIT_RELEASE_TAG`

The version of Buildkit to use to build the container image, for example `v0.24.0`. Letters, digits, `.`, `_`, and `-` only.

### Docker credentials helper

Not a job parameter. `defaults.dockerCredentialsUrl` and `defaults.dockerCredentialsSha256` in `workloads/common/common_docker_image/helm/values.yaml` pin the `docker-credential-gcr` archive. The Jenkinsfile reads `defaults.dockerCredentialsUrl` from that file and installs the archive. `common-docker-image-build` checks the archive against `defaults.dockerCredentialsSha256`. Change the URL and the hash together.

### `GCLOUD_CLI_VERSION`

Version of [Google Cloud CLI](https://docs.cloud.google.com/sdk/docs/release-notes) to install, for example `591.0.0-0`.
Define `latest` if wishing to use the latest available version. A space or shell character is refused before the build starts.

### `KUBECTL_VERSION`

Version of `kubectl` to install, for example `1:591.0.0-0`. The version is typically `1:${GCLOUD_CLI_VERSION}`.
Define `latest` if wishing to use the latest available version. A space or shell character is refused before the build starts.

### `ANTIGRAVITY_SDK_VERSION`

The version of antigravity SDK to be installed, for example `0.1.16`.
Run `pip index versions google-antigravity` for a full list of valid versions. A space or shell character is refused before the build starts.

## SYSTEM VARIABLES <a name="system-variables"></a>

There are a number of system environment variables that are unique to each platform but required by Jenkins build, test and environment pipelines.

These are defined in Jenkins CasC `values-jenkins.yaml` and can be viewed in Jenkins UI under `Manage Jenkins` -> `System` -> `Global Properties` -> `Environment variables`.

These are as follows:

-   `UTILITIES_DOCKER_ARTIFACT_PATH_NAME`
    - Defines the registry path of the Utilities Docker image used by the Utilities pipeline jobs (GCS storage jobs, Gemini AI Assistant).

-   `CLOUD_PROJECT`
    - The GCP project, unique to each project. Important for bucket, registry paths used in pipelines.

-   `CLOUD_REGION`
    - The GCP project region. Important for bucket, registry paths used in pipelines.

-   `HORIZON_SCM_URL`
    - The URL to the Horizon SDV git repository.

-   `HORIZON_SCM_BRANCH`
    - The branch name the job will be configured for from `HORIZON_SCM_URL`.

-   `JENKINS_SERVICE_ACCOUNT`
    - Service account to use for pipelines. Required to ensure correct roles and permissions for GCP resources.
