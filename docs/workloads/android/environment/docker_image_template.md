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

This pipeline builds the container image used on Kubernetes for building Android targets and miscellaneous environment pipelines.

This need only be run once, or when Dockerfile is updated. There is an option not to push the resulting image to the registry, so that devs can test their changes before committing the image.

### Git LFS

The image includes `git-lfs` and enables its filters for all users (`git lfs install --system`).

- `git clone` checks out files stored as LFS objects with their real content.
- `repo` downloads LFS objects only when the client is initialised with `--git-lfs`. Without it the files are checked out as small pointer files. In `AAOS Build`, set `POST_REPO_INITIALISE_COMMAND` to:

  ```
  repo init --git-lfs -u "${AAOS_GERRIT_MANIFEST_URL}" -b "${AAOS_REVISION}" -m "${manifest_name}"
  ```

- Also set `AAOS_CLEAN` to `CLEAN_ALL`, unless this is the first run of the job. Projects synced by an earlier run without `--git-lfs` keep `git-lfs smudge --skip` in their configuration and stay on pointer files.
- To skip the download of LFS objects, for example to diagnose a sync problem, leave that command out or set `GIT_LFS_SKIP_SMUDGE=1` in the environment.
- Repositories without LFS objects are not affected.

### References
- [buildkit](https://hub.docker.com/r/moby/buildkit)

## Prerequisites<a name="prerequisites"></a>

This depends only on [`buildkit`](https://hub.docker.com/r/moby/buildkit) which should be installed by default.

## Environment Variables/Parameters <a name="environment-variables"></a>

**Jenkins Parameters:** Defined in the groovy job definition `groovy/job.groovy`.

### `NO_PUSH`

Build the container image but don't push to the registry.

### `IMAGE_TAG`

This is the tag that will be applied when the container image is pushed to the registry. For the current release we
simply use `latest` because all pipelines that depend on this container image are using `latest`.

### `LINUX_DISTRIBUTION`

Define the Linux Distribution to create the Docker image from. Values must be supported by the Dockerfile `FROM` instruction.

### `NODEJS_VERSION`

The version of NodeJS to install which is required by MTK Connect.

### `BUILDKIT_RELEASE_TAG`

The version of Buildkit to use to build the container image.

### Docker credentials helper

Not a job parameter. `defaults.dockerCredentialsUrl` and `defaults.dockerCredentialsSha256` in `workloads/common/common_docker_image/helm/values.yaml` pin the `docker-credential-gcr` archive. The Jenkinsfile reads `defaults.dockerCredentialsUrl` from that file and installs the archive. `common-docker-image-build` checks the archive against `defaults.dockerCredentialsSha256`. Change the URL and the hash together.

### `GCLOUD_CLI_VERSION`

Version of [Google Cloud CLI](https://docs.cloud.google.com/sdk/docs/release-notes) to install.
Define `latest` if wishing to use the latest available version.

### `KUBECTL_VERSION`

Version of `kubectl` to install. The version is typically `1:${GCLOUD_CLI_VERSION}`.
Define `latest` if wishing to use the latest available version.

### `PACKER_VERSION`

Version of `packer` to install in the builder image.
Set this to a pinned supported release (recommended), or `latest` if you want the newest available package.

### `ENABLE_GEMINI_AI_ASSISTANT`

Enable Gemini AI to support in diagnosis of build and test failures.

### `GEMINI_CLI_VERSION`

The version of gemini-cli to be installed.
Run `npm view @google/gemini-cli versions` for a full list of valid versions.

### `ANTIGRAVITY_SDK_VERSION`

The version of antigravity SDK to be installed.
Run `pip index versions google-antigravity` for a full list of valid versions.

## SYSTEM VARIABLES <a name="system-variables"></a>

There are a number of system environment variables that are unique to each platform but required by Jenkins build, test and environment pipelines.

These are defined in Jenkins CasC `values-jenkins.yaml` and can be viewed in Jenkins UI under `Manage Jenkins` -> `System` -> `Global Properties` -> `Environment variables`.

These are as follows:

-   `ANDROID_BUILD_DOCKER_ARTIFACT_PATH_NAME`
    - Defines the registry path where the Docker image used by builds, tests and environments is stored.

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
