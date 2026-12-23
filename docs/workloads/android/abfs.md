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

# Android Build Filesystem (ABFS) Integration in Horizon SDV Platform

## Table of contents
- [Introduction](#overview)
- [Architecture](#architecture)
  - [ABFS components](#components)
  - [Horizon modules](#modules)
  - [How the modules interact](#interaction)
- [Prerequisites](#prerequisites)
- [Procedures](#procedures)
  - [Enable the ABFS feature](#enable)
  - [Import the ABFS license](#license)
  - [Seed Spanner with a new AAOS revision](#seed)
  - [Prepare the Docker image template](#image)
  - [Perform an AAOS build with ABFS](#build)
  - [Migrate an existing Spanner database to the new ABFS](#migrate)
- [Day-2 operations](#day2)
  - [Spanner backup schedules](#backup)
  - [Disable ABFS](#disable)
  - [Update the ABFS version](#update)
- [Known issues](#knownissues)
- [References](#references)

## Introduction <a name="overview"></a>

This document describes the integration of Google's Android Build Filesystem (ABFS) **0.1.14** into the Horizon SDV platform. ABFS serves the Android source tree and build caches from a central server, so build pods mount the sources instead of running `repo sync`, and reuse cached build outputs (Soong/ninja) across builds.

> [!IMPORTANT]
> **Early Access Program (EAP)**: ABFS is available under Google's Early Access Program and is subject to its restrictions and requirements.
>
> **Licensed feature**: the ABFS server and uploaders only start with a Google-issued license. The license is bound to one GCP service account (its numeric UniqueID) and to the GCP project number.
>
> **Contact Google**: for ABFS itself (features, limitations, versions, licenses) contact your Google representative.

Since ABFS 0.1.14 the whole ABFS infrastructure is reconciled by Argo CD through three Horizon **modules**, enabled from the Developer Portal. The Jenkins jobs that previously created the ABFS Server and Uploader VMs with Terraform (ABFS 0.0.33) have been removed. Jenkins keeps only two optional roles: building the ABFS-enabled builder image and running ABFS builds; both are also available as Argo Workflows from the portal.

## Architecture <a name="architecture"></a>

### ABFS components <a name="components"></a>

| Component | Where it runs | Role |
|-----------|---------------|------|
| **ABFS server** (`abfs-server`, gRPC `:50051`) | Deployment in namespace `abfs`, node pool `abfs-data-server-node-pool` | Serves tree objects and blobs to clients, stores metadata in Spanner and blobs in GCS. Reads the license from GCE instance metadata key `abfs-license`. |
| **Uploaders / git-pushers** (`abfs-gerrit-uploader-0..2`) | StatefulSet in `abfs`, node pool `abfs-data-uploader-node-pool`, 1 Ti PVC each | Fetch the repositories listed by an Android manifest from `android.googlesource.com` and push them into ABFS ("seeding"). Same license check as the server. |
| **Pusher config** (`abfs-pusher-config` Job, ABFS ref `config` in project `abfs-meta`) | Job in `abfs` | Publishes which manifest URL, branch and file the uploaders seed. Derived from the active row of ConfigMap `horizon/abfs-uploader-config`. |
| **Cloud Spanner** (instance `abfs`, database `abfs`, `regional-<region>`) | GCP | ABFS metadata (tables Objects, Links, Chunks, ChunkTouches, Maps, Projects, Refs). |
| **GCS bucket** `<projectID>-abfs` | GCP | ABFS blob storage. |
| **casfs kernel module** | Every node of the ABFS pools (installer DaemonSets) | Content-addressed filesystem used by `abfs mount` and by `abfs cacheman`. Built per node for the running kernel, which is why the pools are Ubuntu with Secure Boot off. |
| **ABFS client** (`abfs` CLI, `cacheman`) | Inside each build pod, node pool `abfs-build-node-pool-ubuntu` | `abfs init / config / cacheman run / mount -b <revision>`; the build runs on the mount, ninja asks `cacheman` for cache hits. |

### Horizon modules <a name="modules"></a>

ABFS is split into three modules plus the Android workloads. Each module is an Argo CD app-of-apps created by Module Manager; the catalog entry is `gitops/apps/module-manager/templates/module-catalog.yaml`.

| Module (catalog name) | Chart | Owns | Child Argo CD Applications | Dependencies |
|-----------------------|-------|------|----------------------------|--------------|
| **abfs-data** | `gitops/modules/abfs-data-module` | Everything persistent: license service account `abfs-license@<project>.iam.gserviceaccount.com`, Secret `horizon/abfs-license`, Spanner instance and database `abfs`, GCS bucket `<projectID>-abfs`, uploader manifest table `horizon/abfs-uploader-config`, license / uploader-config / Spanner-backup workflows | `mod-abfs-data-sa`, `mod-abfs-data-license-workflows`, `mod-abfs-data-uploader-config`, `mod-abfs-data-spanner-workflows` | none; `autoDisableWhenUnused: false` |
| **abfs-service-module** | `gitops/modules/abfs-service-module` | The runtime data plane: server and uploader node pools (KCC `ContainerNodePool`), license GCE metadata, `abfs-server`, uploaders, pusher-config Job, casfs installer for those pools, IAM project roles for the license SA, NetworkPolicies, PDBs, VPAs, `abfs-smoke-test` workflow | `mod-abfs-service-module-node-pool`, `mod-abfs-service-module-data-plane`, `mod-abfs-service-module-argo-workflows` | needs **abfs-data** enabled and the license imported (PreSync validator); not a catalog dependency |
| **abfs-client-ubuntu** | `gitops/modules/abfs-client-module-ubuntu` | Build node pool `abfs-build-node-pool-ubuntu` (c2d-highcpu-112, 0–20 nodes) and the casfs installer DaemonSet for it | `mod-abfs-client-ubuntu-node-pool` | hard: **workloads-android**, **abfs-service-module** |
| **workloads-android** (with **workloads-common**) | `gitops/modules/workloads-android` | Argo WorkflowTemplates `aaos-builder-abfs` (the ABFS build) and `abfs-builder-runtime-image` (the ABFS builder image), their webhook Sensors, pipeline scripts | `workloads-android-aaos-builder-abfs`, `workloads-android-abfs-builder-runtime-image` sources | hard: workloads-common |

`abfs-client-module-cos` (COS nodes with casfs shipped in the image) exists in the repository but is not registered in the catalog: it needs GKE ≥ 1.36 with COS 129 LTS carrying casfs 0.1.14 and was not tested.

The casfs installer (DaemonSet and script) is implemented once, in the library chart `gitops/modules/abfs-common/casfs-installer`, and used by `abfs-service-module` and `abfs-client-ubuntu`. It installs the module on Ubuntu pools (prebuilt package or source build). `abfs-client-module-cos` has no installer, because COS ships casfs in the node image. See its [README](../../../gitops/modules/abfs-common/casfs-installer/README.md).

Module READMEs: [abfs-data](../../../gitops/modules/abfs-data-module/README.md), [abfs-service-module](../../../gitops/modules/abfs-service-module/README.md), [abfs-client-ubuntu](../../../gitops/modules/abfs-client-module-ubuntu/README.md).

### How the modules interact <a name="interaction"></a>

```
abfs-data ──Secret horizon/abfs-license──────────────▶ abfs-service-module (PreSync validator; GCE metadata on both data pools)
abfs-data ──SA abfs-license (UniqueID = license)─────▶ abfs-service-module (node SA of the data pools, IAM roles)
abfs-data ──ConfigMap horizon/abfs-uploader-config──▶ abfs-service-module (pusher-config Job, uploader init container)
abfs-data ──Spanner abfs / GCS <project>-abfs───────▶ abfs-service-module (server connection settings only)
abfs-service-module ──Service abfs-server.abfs.svc.cluster.local:50051──▶ build pods (abfs-build-node-pool-ubuntu pool)
workloads-android ──WorkflowTemplate aaos-builder-abfs──▶ pod on abfs-build-node-pool-ubuntu (taint/label android-abfs-build)
```

- **License**: `abfs-data` stores the license in the Secret; nothing is committed to Git. `abfs-service-module` refuses to sync its data plane while the Secret is missing or empty (`abfs-license-validate` PreSync hook), and stamps the license into GCE instance metadata `abfs-license` of the server and uploader pools (a PostSync Job in `mod-abfs-service-module-node-pool`; status in ConfigMap `abfs/abfs-license-metadata-status`). ABFS 0.1.14 reads the license from GCE metadata and requires a Compute Engine identity, so both data pools run with the license SA as node service account (`GCE_METADATA`), not Workload Identity.
- **Seeding configuration**: the uploader manifest table lives in `abfs-data` so it survives a disable of the service. Uploader pod `-0` reads the active row at start-up, re-runs a copy of the pusher-config Job which writes the ABFS ref `config` only when the row changed, and every uploader waits until the ref matches before it starts.
- **Builds**: the builder image is pulled from Artifact Registry `horizon-sdv/aaos-abfs-builder`, installs `abfs-client_<ABFS_VERSION>` from Google's apt repository `abfs-apt-alpha-public`, waits for casfs on the node (installed by the DaemonSet of `abfs-client-ubuntu`), then mounts the requested Android revision from `abfs-server`.
- **Argo CD vs. Developer Portal**: the pipeline scripts run by `aaos-builder-abfs` are cloned from the platform branch (`config.workloads.android.branch` from Terraform), not from the module's **Custom Git ref** in the portal. The Custom Git ref only changes the module's charts.

## Prerequisites <a name="prerequisites"></a>

1. **Horizon SDV deployed** with Module Manager and the Developer Portal; `workloads-common` and `workloads-android` enabled (see [Developer Portal guide, Administration](../../architecture/02_horizon-portal.md#administration)).
2. **GCP quotas** in the cluster region for the node pools: `n2-highmem-64` (server, max 2), `n2-standard-32` (uploaders, max 5), `c2d-highcpu-112` (builds, max 20, 112 vCPU each), Persistent Disk for 1 Ti per uploader plus build caches, one regional Spanner node.
3. **Config Connector** (KCC) in cluster mode, as deployed by the Horizon Terraform. The ABFS node pools, Spanner, GCS bucket and IAM are KCC resources.
4. **Google allow-listing** of the license service account for Artifact Registry projects `abfs-binaries` (images and apt packages). The account is created by `abfs-data` (see [Import the ABFS license](#license)); the former Jenkins-era account `abfs-server` is no longer used.
5. **ABFS license** from Google, bound to that service account and to the GCP project number. Request it through the EAP form linked by your Google representative.

## Procedures <a name="procedures"></a>

All portal paths below start at `https://<horizon-domain>/developer-portal/`. Module enable/disable is under **Administration → Modules**; a module's workflows are under the module's own page → **Workflow Templates** → **Configure & submit**; runs appear under **Running Workflows** / **History** and in Argo Workflows UI.

### Enable the ABFS feature <a name="enable"></a>

Before you attempt to enable the ABFS modules, ensure `workloads-common` and `workloads-android` are already enabled (the client module declares them as hard dependencies). For ABFS itself, enable order matters: `abfs-data` → license import → `abfs-service-module` → `abfs-client-ubuntu`.

1. **Enable `abfs-data`.** Wait until the module state in the portal changes from "NOT INSTALLED" to "READY". Then wait a few minutes for the underlying resources to come up, or open Argo CD and wait until `mod-abfs-data`, `mod-abfs-data-sa`, `mod-abfs-data-license-workflows`, `mod-abfs-data-uploader-config` and `mod-abfs-data-spanner-workflows` are Synced/Healthy. Command-line equivalent:
   ```bash
   kubectl get application -n argocd | grep abfs-data
   kubectl get secret abfs-license -n horizon                      # exists, data.license empty
   kubectl get spannerinstance,spannerdatabase,storagebucket -n horizon -l horizon-sdv.io/module=abfs-data
   kubectl get configmap abfs-uploader-config -n horizon -o jsonpath='{.data.table}'
   ```
2. **Import the license** (next section). Without it `abfs-service-module` cannot sync.
3. **Enable `abfs-service-module`.** The node-pool child Application syncs first (wave -1) and creates the two data pools with the license in their GCE metadata; the data-plane Application then starts `abfs-server`, the pusher-config Job and the three uploaders. First enable takes 10–20 minutes (node pool creation, casfs build on each node, pusher bootstrap).
   ```bash
   kubectl get application -n argocd | grep abfs-service-module
   kubectl get containernodepool -n abfs
   kubectl get configmap abfs-license-metadata-status -n abfs -o jsonpath='{.data.status}'   # applied
   kubectl get pods -n abfs
   kubectl logs -n abfs job/abfs-pusher-config
   ```
   The module overview page in the portal shows the same status (server, uploaders, casfs DaemonSet, pusher Job, GCE metadata).
4. **Enable `abfs-client-ubuntu`.** Creates `abfs-build-node-pool-ubuntu` (scaled to zero until a build runs) and its casfs installer DaemonSet.
   ```bash
   kubectl get application -n argocd | grep abfs-client-ubuntu
   kubectl get containernodepool abfs-build-node-pool-ubuntu -n abfs-client-module-ubuntu-overview
   ```
5. **Check the ABFS workflows are visible**: `abfs-license-import`, `abfs-license-clear`, `abfs-uploader-config-select`, `abfs-spanner-backup-schedule`, `abfs-spanner-backup-schedule-manage` on the `abfs-data` page, `aaos-builder-abfs` and `abfs-builder-runtime-image` on `workloads-android`.

Seeding starts as soon as the uploaders are Ready, for the row that is active in the uploader table (default `Android17_r1`, see [Seed Spanner](#seed)). Seeding time depends on what was seeded before (see [Seed Spanner](#seed)); builds for that revision work only after seeding completed.

### Import the ABFS license <a name="license"></a>

**Request the license.** After `abfs-data` is enabled, read the identity the license must be issued for and send it to Google with the EAP form:

```bash
PROJECT=<gcp-project-id>
gcloud iam service-accounts describe abfs-license@${PROJECT}.iam.gserviceaccount.com --format='value(email,uniqueId)'
gcloud projects describe ${PROJECT} --format='value(projectNumber)'
```

The UniqueID is persisted in ConfigMap `horizon/abfs-license-sa-identity` (not Helm-owned, survives disable). On re-enable a PreSync Job undeletes the soft-deleted account so the UniqueID, and therefore the license, is kept. If the account cannot be undeleted (after ~30 days) the sync fails on purpose; clearing `uniqueId` in that ConfigMap lets KCC create a new account, which needs a new license.

**Import.** Portal → `abfs-data` → Workflow Templates → `abfs-license-import`, paste the license into `licensePayload`, submit. The workflow verifies the payload before storing it and fails with one of: `license type unknown`, `license service account incorrect`, `license not applicable to this project`, `license already expired`. On success it writes Secret `horizon/abfs-license` key `license`. A later import replaces the license.

```bash
# CLI alternative and check
argo submit -n workflows --from workflowtemplate/abfs-license-import -p licensePayload="$(cat license.json)" --watch
kubectl get secret abfs-license -n horizon -o jsonpath='{.data.license}' | base64 -d | head -c 80; echo
```

**Changing a license while the service is enabled.** KCC treats `nodeConfig.metadata` as immutable and `gcloud container node-pools update` has no `--metadata` flag, so the import and clear workflows delete the KCC `ContainerNodePool` of the server and uploader pools when they exist; Argo recreates them with the new metadata. This drains the ABFS server and uploaders for the duration of the pool recreation. Import the license **before** enabling `abfs-service-module` whenever possible. `abfs-license-clear` (`confirm=yes`) empties the key but keeps the Secret.

### Seed Spanner with a new AAOS revision <a name="seed"></a>

Seeding is driven by the uploader table, ConfigMap `horizon/abfs-uploader-config`, owned by `abfs-data`. Exactly one row is `active`; the uploaders seed that row's manifest. Rows shipped by default (`gitops/modules/abfs-data-module/uploader-config/values.yaml`):

| Row | Manifest branch | Note |
|-----|-----------------|------|
| `Android14_r30` | `android-14.0.0_r30` | |
| `Android15_r36` | `android-15.0.0_r36` | |
| `Android16_r3` | `android-16.0.0_r3` | |
| `Android17_r1` | `android-17.0.0_r1` | active by default |
| `AndroidLatest` | `android-latest-release` | moving branch |
| `AndroidCustom` | editable | any manifest `url`, `branch`, `file`, `fetch-ref-spec` |

Manifest URL `https://android.googlesource.com/platform/manifest`, file `default.xml`. The build parameter `UPLOADER_MANIFEST_SERVER` / `uploaderManifestServer` (`android.googlesource.com`) must stay the host the uploaders seed from.

Predefined rows seed with Gerrit change refs skipped. Their `fetch-ref-spec` is `refs/*:refs/*`, `^refs/changes/*`, `^refs/cache-automerge/*`. A leading `^` excludes that ref. Change refs dominate seed time, so `enableGerritSupport` defaults to `false`. Set it to `true` on the selected predefined row to fetch Gerrit changes and skip only `^refs/changes/*/meta` and `^refs/changes/*/robot-comments` (plus `^refs/cache-automerge/*`). The flag is stored on that row and shown again the next time the form opens. `AndroidCustom` has no flag; its `fetch-ref-spec` is the one in `Configuration`.

**Switch or add a revision.**

1. Portal → `abfs-data` → Workflow Templates → `abfs-uploader-config-select`. The form opens on the Android version saved by the previous submit and, for a predefined row, on that row's `enableGerritSupport` value.
2. `Android_Versions`: pick a predefined row, or `AndroidCustom` and edit `Configuration` (a YAML block with `name: AndroidCustom` and `repo: {url, branch, file, fetch-ref-spec}`). For predefined rows `Configuration` is read-only and follows `enableGerritSupport` (`false` or `true`). `AndroidCustom` hides that dropdown. With no saved custom repo the box shows the Android15 predefined config with Gerrit changes skipped, and a note under the box lists the refspecs that fetch or skip Gerrit changes. The custom block is saved and shown again the next time the form is opened.
3. Submit. The workflow patches the ConfigMap. When `abfs-service-module` is enabled, it deletes uploader pod `-0` and restarts the StatefulSet if the selection changes the active row, the predefined `fetch-ref-spec` (`enableGerritSupport`), or the `AndroidCustom` repo. Pod `-0` then publishes the new ABFS ref through a fresh `abfs-pusher-config-sync` Job, every uploader waits until the ref matches the active row, and seeding of the new manifest starts. The workflow waits up to 90 minutes for the ref and the rollout, then waits until the uploaders have pushed every project of the new row (up to 3 hours) and marks the row `synced`. **A Succeeded workflow means the seed has finished**: about one hour for a release that is new to the uploaders, a few minutes for one already on their disks. A workflow that fails on the time limit leaves the row `synced: false`. Submitting the row that is already active, with the same `enableGerritSupport` and the same `AndroidCustom` repo, leaves the uploaders running and only checks the seed.
4. Monitor:
   ```bash
   kubectl logs -n abfs job/abfs-pusher-config-sync
   kubectl rollout status statefulset/abfs-gerrit-uploader -n abfs
   kubectl logs -n abfs abfs-gerrit-uploader-0 -c abfs-uploader --tail=100
   kubectl get configmap abfs-uploader-config -n horizon -o jsonpath='{.data.seed-status}'
   ```
   Seed progress is in the workflow log (one line per minute, `seed <row>: <done>/<total> projects`), in key `seed-status` of the ConfigMap, and on the `abfs-data` overview page under **Status → Seed** (`In progress (870/1329 projects)`, `Finished (…)`, `Not confirmed …`, `Not finished …`). The row is marked `synced` only by this workflow, after it has seen the full project list of the row.

   The current implementation seeds a single branch/revision at a time. If the `AndroidLatest` row is seeded first, later seeds are faster because most of the sources of the new branch already reside on the ABFS server. Previously seeded revisions stay in Spanner/GCS and remain buildable. Selecting the row that is already active restarts the uploaders when `enableGerritSupport` changes that row's `fetch-ref-spec`, or when the `AndroidCustom` repo in `Configuration` changes. The same row with those settings unchanged does not restart the uploaders: the workflow only checks the seed again (about 4 minutes when everything is pushed) and refreshes the `Seed` line. That check can confirm a row only if an earlier run of the workflow has seeded it; a row that was never confirmed (for example the active row after an upgrade from a release without this signal, shown as `Not confirmed`) needs one restart by the workflow: select another row and then this row again.

   The seed is followed only by this workflow. Right after `abfs-data` is enabled no row is `synced`, and the uploaders start seeding the active row when `abfs-service-module` is enabled: submit the workflow with the active row within about 15 minutes after the uploaders have started to see when that first seed has finished (later the uploader logs no longer show the full project list and the result is `Not confirmed`). A later restart of the uploaders that the workflow did not start (module re-enable, node replacement, scale down and up) is not followed either; the overview then keeps the last result. The uploaders catch up by themselves, within minutes when their disks still hold the release. To confirm it, submit the workflow with the active row and leave `enableGerritSupport` and `Configuration` unchanged, so the uploaders are not restarted.

The predefined rows are fixed when `abfs-data` is installed: the parent Application ignores `data` of the ConfigMap and the WorkflowTemplate values of `Android_Versions`, `enableGerritSupport`, and `Configuration` (so a choice made from the portal is not reverted by a sync), which also means a row added to `uploaderConfig.entries` later never reaches a running installation. For a manifest that is not in the list, select the `AndroidCustom` row and edit its `Configuration`. If the ConfigMap is absent (abfs-data disabled) the uploaders fall back to `pusher.fallbackRepo` in `abfs-service-module/abfs/values.yaml` (the same refspec as Gerrit support off) and log a WARNING.

### Prepare the Docker image template <a name="image"></a>

The ABFS build pod uses image `horizon-sdv/aaos-abfs-builder` from the project's Artifact Registry: the shared Android builder Dockerfile built with `ABFS=true` (adds Google's apt transport, the ABFS apt source and `kmod`). Build it once per project, and again when the Dockerfile or the ABFS apt channel changes.

- **Argo (portal)**: `workloads-android` → Workflow Templates → `abfs-builder-runtime-image` → `NO_PUSH=false`, `templateFlavor=ubuntu` (tag `argowf-latest`). `aaos-builder-abfs` calls this template automatically when its image is missing, but with the template defaults (`noPush=true`) the image is **not** pushed, so run it once by hand.
- **Jenkins**: `Android Workflows → Environment → ABFS → Docker Image Template`, deselect `NO_PUSH` (tag `latest`). Review `ABFS_REPOSITORY` in **Seed Workloads** first.

Details: [ABFS Docker Image Template](environment/abfs/docker_image_template.md).

### Perform an AAOS build with ABFS <a name="build"></a>

Prerequisites: all three ABFS modules enabled, the builder image pushed, and the requested `AAOS_REVISION` seeded (its row was active long enough to complete).

**Argo (portal)**: `workloads-android` → Workflow Templates → `aaos-builder-abfs` → Configure & submit. Main parameters (defaults from `workloads/android/pipelines/builds/aaos_builder/helm/values-abfs.yaml`):

| Parameter | Default | Notes |
|-----------|---------|-------|
| `androidRevision` | `android-17.0.0_r1` | Tag or branch to mount (`abfs mount -b`). Must be seeded. |
| `lunchTarget` | `aosp_cf_x86_64_auto-cp2a-userdebug` | Any AOSP target; `sdk_car_*`, `aosp_cf_*`, `aosp_tangorpro_car`. |
| `postRepoCommand` | empty | Extra commands after mount. The build/soong sandbox fix is applied automatically per revision (table below). |
| `aaosParallelBuildJobs` | `16` | Lower it if cacheman reports `resource temporarily unavailable`. Clear it to let the build system use as many jobs as it wants (limited by the number of available cores). |
| `abfsServer` | `abfs-server.abfs.svc.cluster.local:50051` | In-cluster Service of the server. |
| `spec.abfs.clientFlags` (Helm only) | `--disable-tls=true --auth-type gcpsa --auth-audience abfs-user` | Must match how the server listens: no TLS, client authentication on (`auth.enabled` in `abfs-service-module`, see the module README). With `auth.enabled: false` use `--disable-tls=true --auth-type none`. |
| `abfsVersion` / `abfsCasfsVersion` / `abfsRepository` | `0.1.14` / `0.1.14` / `abfs-apt-alpha-public` | Client package to install. Expected CASFS version on the build node. Apt repository to fetch these packages from. |
| `abfsCachedBuild`, `abfsCleanCache`, `abfsCachemanTimeout` | `false`, `false`, `180` | Keep the cacheman cache on the per-workflow PVC (size `spec.aaosCacheStorageSize`, class `reclaimable-storage-class-android-abfs`). |
| `spec.aaosCacheStorageSize` (Helm only) | `375Gi` | Size of the per-workflow cache PVC. ABFS streams the sources, so the cache holds only the build output. A full build uses about 175 GiB, so the default can hold the cache of two full builds. The class keeps its disks (`Retain`) and a new PVC first binds a free disk of this size. With `abfsCachedBuild`, a reused disk may still hold the cache of previous Android builds. The cache retains as long as it does not reach 85% of the `spec.aaosCacheStorageSize`, otherwise the whole cache from the PVC gets wiped out to prevent failure of current build. Cache removal is the same watermark as applied on each AAOS Build in aaos_environment.sh. To keep more revisions cached, raise `spec.aaosCacheStorageSize` in `values-abfs.yaml`. |

Soong runs `soong_build` in an nsjail sandbox where the ABFS mount is read-only and `out` is writable only at `/src/out`; `aaos_environment.sh` fixes `build/soong` per `AAOS_REVISION`:

| `AAOS_REVISION` | Applied automatically |
|-----------------|-----------------------|
| `android-14*`, `android-15.0.0_r4` | nothing |
| `android-15*` (tested `android-15.0.0_r36`) | build/soong cherry-picks 3619490–3619492 plus the `ui/build/soong.go` sed |
| `android-16*` (tested `android-16.0.0_r3`) | `ui/build/soong.go` sed (`TOP`, `LOG_DIR` through `config.sandboxPath`). Also, only when they are missing: the release flag declaration `build/release/flag_declarations/RELEASE_ANOMALY_DETECTOR.textproto` (value `false`) and `prebuilts/build-tools/linux-x86/bin/ckati-wrap`; without the declaration Soong stops with `release_flag("RELEASE_ANOMALY_DETECTOR") had value undefined` |
| `android-17*` (tested `android-17.0.0_r1`) | `ui/build/soong.go` and `ui/build/ninja.go` sed (ABFS only): `LOG_DIR` and each siso `--log_dir` are made relative to the source root. Android 17 has no `sandboxPath`. `soong_build` rebases the relative `LOG_DIR` onto `--top` (`/src` inside nsjail), and siso resolves a relative `--log_dir` against that working directory, so the crash log is created under `/src/out`. On every Android 17 build, `external/pogreb/db.go` `MaxValueLength` is raised from 512 MiB to 2 GiB when that file exists |
| branch names (`android-latest-release`, `main`, custom) | nothing; add the fix via `postRepoCommand` if the build needs it |

Each workflow runs as one pod on `abfs-build-node-pool-ubuntu` (one pod per node, pool autoscaling 0–20, so up to 20 builds in parallel). Artifacts go to `gs://<project>-aaos/Android/Builds/AAOS_Builder_ABFS/<date>_<workflow>/`; logs are in the portal/Argo UI and archived to the Argo workflows bucket. A build that is fully served from the ninjago cache finishes in 10–15 minutes; a cold arm64 build takes about 3 hours.

**Jenkins**: `Android Workflows → Builds → AAOS Builder ABFS`, same parameters in upper case (`AAOS_REVISION`, `AAOS_LUNCH_TARGET`, `POST_REPO_COMMAND`, `ABFS_*`), defaults from the job definition and **Seed Workloads** (`ABFS_CACHED_BUILD` defaults to `true` in Jenkins).

Details: [ABFS Builder](builds/aaos_abfs_builder.md).

### Migrate an existing Spanner database to the new ABFS <a name="migrate"></a>

Applies to projects that ran ABFS 0.0.33 from the former Jenkins jobs (`Android Workflows → Environment → ABFS → Server/Uploader Administration`, Terraform-managed VMs, service account `abfs-server`, Spanner instance and bucket named by the job parameters `ABFS_DB_NAME` / `ABFS_DB_BUCKET_NAME`).

What the modules expect:

| Resource | Module name | Behaviour on enable |
|----------|-------------|---------------------|
| Spanner instance / database | `abfs` / `abfs` in `regional-<region>` | KCC acquires an existing instance and database with these ids (`deletion-policy: abandon`, so a later disable never deletes them). The database CR carries the ABFS DDL; it must not be changed after the first apply. |
| GCS bucket | `<projectID>-abfs` | Acquired when it exists. |
| License service account | `abfs-license@<project>.iam.gserviceaccount.com` | Created by KCC, or acquired/undeleted when an account with that name exists. The license is bound to the UniqueID, so the Jenkins-era account `abfs-server` is **not** reused: a new license from Google is required for `abfs-license`. |

Procedure:

1. Stop the old uploaders and server (destroy the Terraform-managed VMs with the old Jenkins jobs if they still exist, or delete the instances), so nothing writes to Spanner during the migration.
2. Back up the old database: `gcloud spanner backups create ... --instance=<old> --database=<old>` (or let the old destroy job's backup logic run).
3. Bring the data to the module names **before** enabling `abfs-data`. If the old resources already use `abfs` / `abfs` / `<projectID>-abfs`, nothing to do. Otherwise create instance `abfs` (`regional-<region>`, 1 node), copy the backup to it (`gcloud spanner backups copy`) and restore it as database `abfs` (`gcloud spanner databases restore`), then copy the blobs with `gcloud storage cp -r gs://<old-bucket>/ gs://<projectID>-abfs/`. The order matters: if `abfs-data` is enabled first, KCC creates an empty database `abfs` with the ABFS DDL, and a Spanner restore cannot target an existing database.
4. Enable `abfs-data` and check KCC reports the existing resources as Ready without altering them:
   ```bash
   kubectl get spannerinstance,spannerdatabase,storagebucket -n horizon -o wide
   gcloud spanner databases ddl describe abfs --instance=abfs --project=${PROJECT}
   ```
5. Request and import the new license for `abfs-license`, enable `abfs-service-module`, and confirm the server serves the existing refs before re-seeding anything (`abfs test-client get-ref` from an uploader pod, or submit a build for an already seeded revision).
6. Clean up the Jenkins-era leftovers (the `abfs-server` service account, old firewall rules, the old Spanner instance once the restore is verified). The `abfs-data` README has the `abfs-server` clean-up command.

> [!NOTE]
> The Spanner schema shipped with the modules is the one ABFS has used since 0.0.31, and KCC acquisition of a database that already holds that schema has not been exercised in Horizon test environments. Validate the procedure on a copy of the database first and confirm the 0.0.33 → 0.1.14 data compatibility with Google. Re-seeding from scratch is the fallback when the data cannot be carried over.

## Day-2 operations <a name="day2"></a>

### Spanner backup schedules <a name="backup"></a>

Portal → `abfs-data` → `abfs-spanner-backup-schedule` lists schedules (`backupScheduleId` empty lists every schedule). `abfs-spanner-backup-schedule-manage` creates or updates one (`backupScheduleAction` `CREATE` / `UPDATE`, `backupScheduleId`, `cron` default `0 23 * * *`, `retentionDuration` default 604800 s) or deletes one (`DELETE`, `confirm=yes`). Schedules are created against database `abfs` on instance `abfs`.

### Disable ABFS <a name="disable"></a>

Disable in reverse order: `abfs-client-ubuntu` → `abfs-service-module` → `abfs-data`. The portal refuses to disable a module that is still a hard dependency of an enabled one.

> [!IMPORTANT]
> Leave `abfs-data` enabled unless ABFS is retired for good. Disabling it soft-deletes the license service account; if it stays disabled for 30 days the account is permanently deleted and the license bound to it becomes invalid (see [Import the ABFS license](#license)).

What remains after each disable:

- **abfs-client-ubuntu**: nothing in the cluster; the GKE node pool is deleted by KCC.
- **abfs-service-module**: pods, Jobs and the two data node pools are removed; uploader PVCs are deleted (`uploader.dataDisk.deletePvcWhenDisabled: true`, the default), so the next enable seeds again (about an hour per release). With `false` in the module values the three 1 Ti SSD disks stay and keep billing, and the next enable reuses them. Spanner/GCS content is untouched.
- **abfs-data**: Secret, workflows, uploader table and the KCC CRs are pruned. The Spanner instance and database and the GCS bucket are **abandoned** in GCP (data kept, still billed); delete them with `gcloud` when ABFS is retired for good. The license service account is soft-deleted (recoverable ~30 days, see [Import the ABFS license](#license)).

Config Connector (KCC) deletes a GKE node pool together with its `ContainerNodePool`. In earlier releases the ABFS `ContainerNodePool` objects carried the full cluster path (`projects/.../clusters/<name>`) in `clusterRef.external`. KCC then looked up a wrong pool: some minutes after create the object reported `UpdateFailed ... already exists` although the pool worked, and on disable KCC removed the object but left the GKE pool. The objects now carry the cluster name only. Hook Jobs (namespace `workflows`) handle the upgrade and remove a pool that is still left behind:

| When | Hook | What it does |
|------|------|--------------|
| First sync of the node-pool Applications after an upgrade from such a release | PreSync | `clusterRef` cannot be changed on an existing `ContainerNodePool`. An object that still has the full cluster path is deleted together with its GKE pool, once, and the sync creates both again. `abfs-server`, the uploaders and running ABFS builds restart, so upgrade outside build hours. Going back to the earlier chart needs the modules disabled first. |
| Disable of `abfs-client-ubuntu` or `abfs-service-module` | PostDelete | Deletes with `gcloud` the GKE pool(s) of the module that are still there once their `ContainerNodePool` is gone. It never fails, so it cannot block the disable; when the delete takes longer than its wait (15–20 minutes) it logs a warning and the delete finishes in the background. |
| Enable of `abfs-client-ubuntu` | PreSync | A build pool that exists without a `ContainerNodePool` is deleted first, so the sync creates a fresh one. A pool whose `ContainerNodePool` carries the cluster name is never touched. |
| Every sync of the service node pools | PreSync / PostSync licence Job | Removes a data pool that exists without its `ContainerNodePool`. A pool whose GKE metadata already carries the licence of the Secret is kept, also when its `ContainerNodePool` shows `UpdateFailed`. |

Safety rules of the hooks:

- A pool is deleted only when every check worked. When `gcloud` or `kubectl` fails (anything other than "not found"), the PreSync hook stops with `ERROR: cannot read ...` and deletes nothing; the sync fails and is retried with the next sync. Look at the Job log (`kubectl logs -n workflows job/<name>`; the Jobs are `abfs-license-metadata-presync`, `abfs-license-metadata-postsync`, `<pool>-orphan-presync`), fix the cause (usually a short API outage or missing rights of the workflow service account) and sync the node-pool Application again.
- A build pool is deleted only if it carries the node label `workloadLabel` of the module (`android-abfs-build`). A pool with the same name but without that label is left alone: the enable then stops with `does not carry workloadLabel`, and the pool has to be renamed or deleted by hand.
- The licence Secret: "no licence in the Secret" and "the Secret could not be read" are different. Only the first one removes the licence from the pools.

After a disable, `gcloud container node-pools list --cluster <cluster> --region <region>` shows whether the pools are gone. If a PostDelete hook logged a warning and a pool is still there later, the next enable removes it; `gcloud container node-pools delete <pool>` does the same by hand.

### Update the ABFS version <a name="update"></a>

ABFS versions are pinned in Git; a new release from Google means a change in:

| Setting | File |
|---------|------|
| Server/uploader image tag | `gitops/modules/abfs-service-module/abfs/values.yaml` `image.tag` |
| casfs source for the data pools | same file, `casfs.daemonset.version` and `casfs.daemonset.sourceUrl` (tarball `<sourceUrl>/casfs-<version>.tar.gz`) |
| casfs version / apt repository for the build pool | `gitops/modules/abfs-client-module-ubuntu/values.yaml` `casfs.daemonset.version`, `aptRepository`, `image.tag` |
| Client package for Argo builds | `workloads/android/pipelines/builds/aaos_builder/helm/values-abfs.yaml` `abfs.version`, `abfs.casfsVersion`, `abfs.repository` |
| Client package for Jenkins builds | **Seed Workloads** `ABFS_VERSION`, `ABFS_CASFS_VERSION`, `ABFS_REPOSITORY`; re-run the seed |

Every ABFS build writes `abfs_repository_list.txt` (listing of the apt repository together with the node kernel) to its artifacts; use it to pick versions that exist for the running GKE kernel. casfs must match the node kernel: the installer first looks for a prebuilt `casfs-kmod-<kernel>_<version>` package and otherwise builds from the source tarball, so a GKE node upgrade to a kernel Google has no package for still works as long as the source builds. If it does not, pin the node pool version (`config.abfsBuildNodePool.version` from Terraform for the build pool) until Google publishes a matching release.

## Known issues <a name="knownissues"></a>

- **Resource temporarily unavailable** in ninja right after the modules were (re-)enabled: casfs blob fetches time out while the uploaders re-verify their refs. Resubmit the build with the same parameters, or lower `aaosParallelBuildJobs`.
- **Builds of unseeded revisions** fail at `abfs mount`. Seed the row first (`abfs-data` → `abfs-uploader-config-select`) and wait until that workflow has Succeeded (overview: `Seed: Finished`).
- **Soong sandbox fix is selected from `AAOS_REVISION`** (table under [Perform an AAOS build with ABFS](#build)); branch names get none. If a build panics with `read-only file system` under `out/soong`, pass the fix through `postRepoCommand` / `POST_REPO_COMMAND`.
- **License changes recreate the data node pools** (see [Import the ABFS license](#license)); plan them outside build hours.
- **The ABFS node pools are recreated once by the upgrade** from a release whose `ContainerNodePool` objects have the full cluster path in `clusterRef.external` (those objects show `UpdateFailed ... already exists` while the GKE pools work). The first sync of the node-pool Applications replaces the objects and the pools; see [Disable ABFS](#disable).
- **Portal Custom Git ref does not switch pipeline scripts**: `aaos-builder-abfs` clones `aaos_environment.sh` and friends from the platform branch set in Terraform. Test script changes by merging to that branch or by passing the commands through `postRepoCommand`.
- **AI review on ABFS builds is not validated on the ABFS mount**: the review of `aaos-builder-abfs` and of the Jenkins `AAOS Builder ABFS` job runs on the Antigravity SDK by default (`aiReviewRuntime` / `AI_REVIEW_RUNTIME` = `agy`; `gemini-cli` stays selectable), like the other workflows. Its findings for ABFS-specific failures (mount, cacheman, casfs) have not been validated; check them against the raw build log.
- **ABFS UI** (`abfs-ui`) is disabled in the chart (`ui.enabled: false`) until it is functional.
- **Uploader capacity is not elastic**: uploader replicas are addressed by name in the pusher config, so there is no HPA. Changing the count is a chart change (`uploader.count`), see the service module README.

For ABFS itself, reach out to Google: [horizon-sdv@google.com](mailto:horizon-sdv@google.com).

## References <a name="references"></a>

- [abfs-data module README](../../../gitops/modules/abfs-data-module/README.md)
- [abfs-service-module README](../../../gitops/modules/abfs-service-module/README.md)
- [abfs-client-ubuntu module README](../../../gitops/modules/abfs-client-module-ubuntu/README.md)
- [ABFS Builder (Argo and Jenkins parameters)](builds/aaos_abfs_builder.md)
- [ABFS Docker Image Template](environment/abfs/docker_image_template.md)
- [Developer Portal guide](../../architecture/02_horizon-portal.md)
- Google's standalone ABFS guides (reference only, not the Horizon deployment): `experimental/kcc-google-abfs/docs/`
