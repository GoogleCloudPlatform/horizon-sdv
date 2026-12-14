<!-- Copyright (c) 2026 The Qt Company Ltd., All Rights Reserved.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

        http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License. -->

# Squish Cloud Workstation Module

Helm chart path: `gitops/modules/squish-workstation`

Self-service [Google Cloud Workstations](https://cloud.google.com/workstations/docs/overview) with
[Squish](https://www.qt.io/quality-assurance/squish), the GUI test automation tool from The Qt Company,
preinstalled on the Horizon GNOME desktop. The Artifact Registry repository, workstation VM service account,
cluster, and configuration are provisioned declaratively with Kubernetes Config Connector (KCC) when the module
is enabled in the Developer Portal. **No Terraform change is required**: IAM bindings are pre-provisioned by an
administrator (see [Prerequisites](#prerequisites)) unless KCC IAM management is explicitly opted in.

The module is supported in the main environment only; rendering fails when `config.isSubEnvironment` is true
because its GCP resource IDs (cluster, configuration, VM service account, image repository) are project-global.

## Table of contents

- [Components](#components)
- [Architecture](#architecture)
- [Prerequisites](#prerequisites)
- [Enabling the Module](#enabling-the-module)
- [Building the Squish Image](#building-the-squish-image)
- [Creating a Workstation](#creating-a-workstation)
- [Smoke Test](#smoke-test)
- [Configuration](#configuration)
- [Security Model](#security-model)
- [Disabling the Module](#disabling-the-module)
- [Licensing](#licensing)

## Components

| Component | Name | Path |
| :--- | :--- | :--- |
| Child Application (KCC) | `mod-squish-workstation-squish-workstation-app` | `squish-workstation-app/` |
| Child Application (pipelines) | `mod-squish-workstation-argo-workflows` | `argo-workflows/` |
| Developer Portal overview | `mod-squish-workstation-overview` | `portal/overview.html` |
| Image build context | `squish` image | `image/` |

Config Connector resources (namespace `squish-workstation-app`, created and owned by the KCC child Application; it
holds no pods), in Argo CD sync-wave order. Every resource except the `squish.creators` bindings carries
`cnrm.cloud.google.com/deletion-policy: <squish.deletionPolicy>`. The overview Deployment and Service run in the
`module-manager` namespace.

| Wave | Kind | Purpose |
| :--- | :--- | :--- |
| 1 | `ArtifactRegistryRepository` `squish-workstation` | Docker repository for the Squish image. |
| 1 | `IAMServiceAccount` `squish-workstation-vm` | Service account of the workstation VMs. |
| 2 | `IAMPolicyMember` (resource level, opt-in) | Only with `squish.kcc.resourceIamBindings.enabled: true`. VM SA: `secretmanager.secretAccessor` on the license secret, `artifactregistry.reader` on the `squish-workstation` repository. |
| 2 | `IAMPolicyMember` (project level, opt-in) | Only with `squish.kcc.projectIamBindings.enabled: true`. VM SA: `logging.logWriter`. Each entry of `squish.creators`: `workstations.workstationCreator` and `workstations.operationViewer`. |
| 3 | `WorkstationCluster` `squish-workstation-cluster` | Only with `squish.createCluster: true` (default). Cluster on the platform VPC (`sdv-network` / `sdv-subnet`). |
| 4 | `WorkstationConfig` `squish-workstation-config` | Machine type, pool size, persistent home disk, Squish image. |

Argo Workflows (namespace `{namespacePrefix}workflows`, exposed in the Developer Portal and Horizon CLI):

| WorkflowTemplate | Sensor | Purpose |
| :--- | :--- | :--- |
| `squish-workstation-init` | `webhook-squish-workstation-init` | Checks prerequisites, then builds and pushes the Squish image with `common-docker-image-build`. |
| `squish-workstation-execute` | `webhook-squish-workstation-execute` | Smoke test (`admin` role): starts a `squish-smoke-*` test workstation and verifies the Squish license and installation. |

**Hard dependency:** `workloads-common` (provides the `common-docker-image-build` and
`prepare-pipeline-git-creds` ClusterWorkflowTemplates). It is enabled automatically.

There is no Gateway HTTPRoute: workstations are opened through their Cloud Workstations URL.

## Architecture

```text
horizon-preflight  →  horizon-gnome  →  squish            (image layers, Artifact Registry)
                       (Jenkins jobs)    (squish-workstation-init)

Module Manager → mod-squish-workstation
                 ├── mod-squish-workstation-squish-workstation-app  → KCC → GCP (AR, IAM, cluster, config)
                 ├── mod-squish-workstation-argo-workflows          → WorkflowTemplates + Sensors
                 └── mod-squish-workstation-overview                → Developer Portal overview
```

The Squish layer (`image/`) follows the Horizon GNOME hook model
(see [Workstation Images](../../../docs/workloads/cloud-workstations/workstation_images.md)):

- `post-install-hooks.d/01_install_squish.sh` (image build): downloads the Squish installer, verifies its
  SHA-256 checksum, reads the license key from Secret Manager, runs the unattended install into
  `/opt/qt/squish` from a private temporary directory (with a temporary `HOME`) and removes that directory on
  exit, so neither the license key nor the installer's `~/.squish-license` ends up in the image layer. Only the
  secret *name* is stored in the image (`/opt/qt/.squish-gcp-license-secret`).
- `Dockerfile`: `configure_workstation.sh` only logs a warning when a hook fails, so the build asserts afterwards
  that `/opt/qt/squish/bin` and the secret reference exist and that no `/root/.squish-license`, `/root/.squish`
  or `/tmp/squish-license-key` is left. Build settings (`GCP_PROJECT`, `SQUISH_*`, `EXTRA_PKGS`, `CURL_OPTS`)
  are build arguments only and are not exported into the runtime image.
- `etc/workstation-startup.d/200_setting-squish.sh` (each workstation start, before systemd): links `~/squish` to
  `/opt/qt/squish`. It runs while the base image's boot firewall (`traffic_control.sh block`) still drops all
  non-loopback input, so it does nothing that needs the network.
- `etc/systemd/system/squish-license.service` → `/usr/local/sbin/fetch-squish-license.sh` (each workstation start,
  after `permit-traffic.service` and `user-setup.service`): reads the license key from Secret Manager (project from
  `GOOGLE_CLOUD_PROJECT` or the metadata server, with retries) into `~/.squish-license` (owned by the workstation
  user, mode 600). The key is passed to `jq` on stdin, never on the command line.

## Prerequisites

1. **Squish license key in Secret Manager.** Request a license (or a free trial) from The Qt Group on the
   [Squish product page](https://www.qt.io/quality-assurance/squish), then store the key in the platform
   project. The default secret name is `squish-license-key` (`squish.licenseSecretName`):

   ```bash
   printf '%s' "${SQUISH_LICENSE_KEY}" | \
     gcloud secrets create squish-license-key \
       --project="${PROJECT_ID}" --replication-policy=automatic --data-file=-
   ```

   Never commit license keys to the repository. The `workflow-executor` service account (image build) already
   has project-level Secret Manager access; the workstation VM service account is granted
   `roles/secretmanager.secretAccessor` on this secret only, through the module.

2. **Horizon GNOME base image.** The Squish image is layered on
   `<region>-docker.pkg.dev/<project>/horizon-sdv/cloud-ws-images/horizon-gnome:latest`. Publish it with the
   Jenkins job *Cloud Workstations > Workstation Images > Horizon GNOME* (or *Workstation Image Chain*), or
   pass another image as the `baseImage` workflow parameter.

3. **IAM bindings (administrator).** By default the module creates no IAM bindings: Horizon's cluster-mode
   Config Connector service account `gke-config-connector-sa` (`roles/editor`) has no `*.setIamPolicy`
   permission, and granting it IAM administration would let any chart create arbitrary bindings. An administrator
   pre-provisions them once, after enabling the module (wave 1 creates the VM service account and the repository):

   | Member | Role | Resource |
   | :--- | :--- | :--- |
   | `serviceAccount:squish-workstation-vm@<project>.iam.gserviceaccount.com` | `roles/secretmanager.secretAccessor` | secret `squish-license-key` |
   | `serviceAccount:squish-workstation-vm@<project>.iam.gserviceaccount.com` | `roles/artifactregistry.reader` | repository `squish-workstation` |
   | `serviceAccount:squish-workstation-vm@<project>.iam.gserviceaccount.com` | `roles/logging.logWriter` | project |
   | each workstation creator (user or group) | `roles/workstations.workstationCreator` | project |
   | each workstation creator (user or group) | `roles/workstations.operationViewer` | project |

   ```bash
   VM_SA="serviceAccount:squish-workstation-vm@${PROJECT_ID}.iam.gserviceaccount.com"
   gcloud secrets add-iam-policy-binding squish-license-key \
     --project="${PROJECT_ID}" --member="${VM_SA}" --role=roles/secretmanager.secretAccessor
   gcloud artifacts repositories add-iam-policy-binding squish-workstation \
     --project="${PROJECT_ID}" --location="${REGION}" --member="${VM_SA}" --role=roles/artifactregistry.reader
   gcloud projects add-iam-policy-binding "${PROJECT_ID}" --member="${VM_SA}" --role=roles/logging.logWriter
   for role in roles/workstations.workstationCreator roles/workstations.operationViewer; do
     gcloud projects add-iam-policy-binding "${PROJECT_ID}" --member="group:qa-team@example.com" --role="${role}"
   done
   ```

   Without the secret binding the workstation starts but has no `~/.squish-license`; without the repository
   binding it cannot pull the Squish image; without `roles/logging.logWriter` it does not ship its logs to Cloud
   Logging.

   To let Config Connector manage the bindings instead, opt in explicitly:
   - `squish.kcc.resourceIamBindings.enabled: true` (secret and repository bindings) requires that
     `gke-config-connector-sa` holds `roles/secretmanager.admin` on the secret and `roles/artifactregistry.admin`
     on the repository (on those single resources, not on the project).
   - `squish.kcc.projectIamBindings.enabled: true` (`logging.logWriter`, `squish.creators`) requires
     `resourcemanager.projects.setIamPolicy`; enable it only if your environment deliberately allows Config
     Connector to manage project IAM. `squish.creators` is then reconciled by the module.

## Enabling the Module

1. Open the Developer Portal → **Administration** → **Modules**.
2. Enable **squish-workstation** (`workloads-common` is enabled automatically).
3. Wait for the Argo CD applications and KCC resources to become ready. Creating the workstation cluster
   takes about 20 minutes (skipped with `squish.createCluster: false`):

   ```bash
   kubectl get applications -n argocd | grep mod-squish-workstation
   kubectl get artifactregistryrepositories,iamserviceaccounts,iampolicymembers,workstationclusters,workstationconfigs \
     -n squish-workstation-app
   ```

## Building the Squish Image

Submit `squish-workstation-init` from the Developer Portal (module tab → **Workflow Templates**) or with the
Horizon CLI:

```bash
horizon workflow submit --module squish-workstation --template squish-workstation-init --output json
```

| Parameter | Default | Description |
| :--- | :--- | :--- |
| `baseImage` | `<region>-docker.pkg.dev/<project>/horizon-sdv/cloud-ws-images/horizon-gnome:latest` | Base image for the Squish layer. Must be an Artifact Registry image in the platform project with a tag or `@sha256:` digest; anything else is rejected. |
| `imageTag` | `latest` | Tag to push (`[A-Za-z0-9_][A-Za-z0-9._-]{0,127}`). The WorkstationConfig uses `squish.imageTag`. |
| `dryRun` | `false` | Build without pushing. |

Re-run the workflow to update Squish (change `SQUISH_DOWNLOAD_URL` and `SQUISH_SHA256` in `image/Dockerfile`)
or to pick up a new base image. Running workstations use the new image after their next start.

## Creating a Workstation

Users listed in `squish.creators` (or granted the creator roles by an administrator, see
[Prerequisites](#prerequisites)) can create their own workstation:

1. Open **Cloud Workstations** → **Workstations** in the Google Cloud console and click **Create workstation**.
2. Select the configuration **Squish** (`squish-workstation-config`), then **Start** and **Launch**.

Or with gcloud (use the existing cluster's name with `squish.createCluster: false`):

```bash
gcloud workstations create my-squish \
  --config=squish-workstation-config --cluster=squish-workstation-cluster --region="${REGION}"
gcloud workstations start my-squish \
  --config=squish-workstation-config --cluster=squish-workstation-cluster --region="${REGION}"
```

Squish is installed in `/opt/qt/squish` (linked as `~/squish`); the license file is `~/.squish-license`.
See the [Squish documentation](https://doc.qt.io/squish/) to get started.

## Smoke Test

`squish-workstation-execute` creates the workstation `squish-smoke-test` (if missing), starts it and checks over
SSH that `~/.squish-license` and `~/squish` exist. It runs as `workflow-executor-elevated`
(`roles/workstations.admin`), so:

- Submitting it requires the `admin` role (`horizon-sdv.io/required-role: admin`, enforced by the Horizon API when
  role checks are on).
- `workstationId` must start with `squish-smoke-`, so the workflow can never stop or delete a user's workstation.
- The workstation is stopped (and deleted with `deleteWorkstation=true`) by the Argo `onExit` handler, which also
  runs when the workflow is aborted, times out (`activeDeadlineSeconds: 1800`) or its pod is evicted.

| Parameter | Default | Description |
| :--- | :--- | :--- |
| `workstationId` | `squish-smoke-test` | Test workstation ID (`squish-smoke-[a-z0-9-]{0,49}[a-z0-9]`). |
| `verifySquish` | `true` | Check the Squish license and installation over SSH. |
| `deleteWorkstation` | `false` | Delete the workstation afterwards. Its home disk is retained (`reclaimPolicy: RETAIN`) and must be deleted manually. |

## Configuration

Edit the `squish` block in [`values.yaml`](./values.yaml):

| Value | Default | Description |
| :--- | :--- | :--- |
| `region` | `config.region` | Region of the cluster, config and image repository. |
| `network` / `subnetwork` | `sdv-network` / `sdv-subnet` | Platform VPC (`config.network` / `config.subnetwork` take precedence if injected). |
| `licenseSecretName` | `squish-license-key` | Secret Manager secret with the Squish license key. |
| `createCluster` | `true` | Create the dedicated `WorkstationCluster` `clusterName`. Set `false` to attach the configuration to `existingClusterExternal`. |
| `existingClusterExternal` | `""` | Existing cluster in the same region, `projects/<id>/locations/<region>/workstationClusters/<cluster>` (e.g. `sdv-cloud-ws-cluster`). Required when `createCluster` is `false`; the workflows then use its name. |
| `artifactRepository` | `squish-workstation` | Artifact Registry repository for the Squish image; the VM SA needs `artifactregistry.reader` on it. |
| `creators` | `[]` | Principals allowed to create workstations, e.g. `group:qa@example.com`. Only applied when `kcc.projectIamBindings.enabled` is true. |
| `workstation.machineType` | `e2-standard-8` | Workstation machine type. |
| `workstation.poolSize` | `0` | Pre-started VMs for fast startup (billed while idle). |
| `workstation.disablePublicIPAddresses` | `true` | No external IPs on workstation VMs (`sdv-subnet` has Cloud NAT and Private Google Access). |
| `workstation.persistentDisk.sizeGB` | `500` | Home disk size. |
| `workstation.persistentDisk.diskType` | `pd-balanced` | Home disk type. |
| `workstation.idleTimeout` / `runningTimeout` | `1200s` / `43200s` | Automatic shutdown timers. |
| `deletionPolicy` | `abandon` | KCC deletion policy for the repository, VM service account and its bindings, cluster and config (see below). |
| `kcc.resourceIamBindings.enabled` | `false` | Let Config Connector create the VM bindings on the license secret and the repository. See [Prerequisites](#prerequisites). |
| `kcc.projectIamBindings.enabled` | `false` | Let Config Connector create the project-level bindings (`logging.logWriter`, `creators`). See [Prerequisites](#prerequisites). |

The `creators` grants are project-wide because Config Connector cannot bind IAM on `WorkstationConfig`
resources; creators can therefore create workstations from any configuration in the project.

## Security Model

- **No IAM administration by Config Connector by default.** Config Connector runs in cluster mode, so granting
  its service account IAM administration would let any chart grant arbitrary roles. All IAM bindings are
  therefore opt-in (`squish.kcc.resourceIamBindings.enabled`, `squish.kcc.projectIamBindings.enabled`, both
  `false`) and otherwise pre-provisioned by an administrator.
- **Least privilege for the workstation VM.** The VM service account is meant to read only the license secret and
  pull only from the `squish-workstation` repository (resource-level bindings). Workstation VMs have no external
  IP addresses by default.
- **No license in the image.** The license key is read at build time into a private temporary directory that is
  removed on exit, and the build fails if license files remain. At runtime the key is fetched again into the
  user's `~/.squish-license` (mode 600) by a systemd unit, without exposing it on a command line.
- **Validated workflow input.** `squish-workstation-init` accepts only base images from the platform project's
  Artifact Registry and validates `imageTag` before anything is passed to the BuildKit build;
  `squish-workstation-execute` accepts only `squish-smoke-*` workstation IDs.
- **Elevated smoke test for admins only.** `squish-workstation-execute` runs as `workflow-executor-elevated` and
  requires the `admin` role; its `onExit` handler always stops the test workstation, and both workflows have
  `activeDeadlineSeconds` and container resource limits.
- **Explicit workflow service accounts.** The Sensors set `serviceAccountName` on submitted Workflows
  (`workflow-executor` for init, `workflow-executor-elevated` for execute), so the controller default cannot
  replace them.
- **Pruning.** Both child Applications use `automated.prune: true`, so removing an entry from `creators`
  removes its binding.

## Disabling the Module

With the default `deletionPolicy: abandon`, disabling the module removes the Kubernetes resources but keeps the
workstation cluster, configuration, users' workstations and home disks, and the image repository in GCP, so no
data is lost and re-enabling adopts them again. The VM service account and its bindings are kept as well, so
abandoned workstations keep working; `creators` bindings are always deleted. Bindings pre-provisioned by an
administrator are not touched. To remove everything, delete the workstations, the configuration and the cluster
with `gcloud workstations`, then the Artifact Registry repository `squish-workstation`, the service account
`squish-workstation-vm` and the administrator-provisioned bindings.

## Licensing

The module (charts, manifests, scripts and documentation) is licensed under the Apache License 2.0.
**Squish is proprietary software of The Qt Company** and requires a valid license. It is not part of this
repository: the installer is downloaded from The Qt Company at image build time, so nothing is placed in
`third_party/`.
