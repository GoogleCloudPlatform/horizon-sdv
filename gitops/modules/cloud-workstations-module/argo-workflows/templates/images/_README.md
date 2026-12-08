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

# Workstation images

`cws-image-build` builds the container images used by workstation configurations. Run it from the Developer Portal. Only one image build runs at a time.

`true` and `false` must be those words.

## What each image is

Images are built in this order. An image that is turned off is skipped.

1. **Environment** (`buildEnvironmentImage`). The image every other Cloud Workstations workflow runs on. It is not a workstation image. Enable submits this build when the image is missing. Run it by hand, on its own, with `imageTag` `latest` and every other `build...` field `false`, if the enable-time build fails or to update the image. Until it exists, those workflows stay Pending with `ImagePullBackOff`. Leave this `false` unless you are building or updating it.
2. **Preflight** (`buildPreflight`). The base image.
3. **Desktop** (`buildDesktop`). Built on preflight.
4. **Code OSS** (`buildCodeOss`). Built on its own, not on the desktop image.
5. **Android Studio** (`buildAndroidStudio`) and **ASfP** (`buildAsfp`). Built on the desktop image. They can run in the same build.

When the run pushes images, the log ends with an `image@sha256:...` digest for each image that was built. To use a build in [create or update configuration](../config/_README.md), choose `C-OSS`, `AS`, or `ASfP` and set `containerImageTag` to the tag that was built. These choices point at the Code OSS, Android Studio, and ASfP images in this environment's Artifact Registry. A digest or full address is not accepted.

## Parameters

| Parameter | Starts as | What it does |
|-----------|-----------|----------------|
| `imageTag` | Empty, required | Tag applied to every image built in this run. `-` is not accepted as empty. |
| `dryRun` | `false` | `true` builds without pushing. See the limits below. |
| `buildEnvironmentImage` | `false` | `true` builds the image the other workflows run on. Use `imageTag` `latest`. |
| `buildPreflight` | `true` | `true` builds preflight. `false` reuses `preflightImage`. |
| `preflightImage` | `-` | Existing preflight address when `buildPreflight` is `false`. `-` or blank means unused. |
| `buildDesktop` | `true` | `true` builds the desktop image on preflight. `false` reuses `desktopImage`. |
| `desktopImage` | `-` | Existing desktop image address when `buildDesktop` is `false`. `-` or blank means unused. |
| `buildCodeOss` | `true` | `true` builds Code OSS. |
| `buildAndroidStudio` | `true` | `true` builds Android Studio on the desktop image. |
| `buildAsfp` | `true` | `true` builds ASfP on the desktop image. |
| `installAntigravityAgent` | `false` | `true` installs Antigravity into the desktop image. Used only when the desktop image is built in this run. |

At least one `build...` field must be `true`.

A run ends as Failed when any step fails, including `validate`. The `fail-on-task-failure` step appears only after a failure and exists to fail the run.

## When a base image must be named

- Building the desktop image without building preflight in the same run requires `preflightImage`.
- Building Android Studio or ASfP without building the desktop image in the same run requires `desktopImage`.

A set `preflightImage` or `desktopImage` must start with this environment's Artifact Registry, `<region>-docker.pkg.dev/<projectID>/`. Any other address fails validation before a build starts, even when the run builds that base itself.

## Dry run

`dryRun` `true` does not push, so a later image in the same run cannot pull what this run just built.

- Do not build preflight and the desktop image together.
- Do not build the desktop image together with Android Studio or ASfP.

Build those as separate runs, or set `dryRun` to `false`.
