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

# Upgrade Guide: 5.0.0 to 5.1.0

This guide explains how to upgrade an existing Horizon SDV 5.0.0 environment to 5.1.0. The release moves Gerrit from 3.11.1 to 3.14.2, moves MTK Connect into the `mtk-connect` module when the platform chart still owns it, and rolls the platform images in `versions.yaml`.

This is a brownfield cutover. It is not a greenfield install ([deployment_guide.md](../deployment_guide.md)). The steps come from the 5.1.0 tree (Gerrit operator walk in `tools/scripts/gerrit/migrate-gerrit-operator-api.sh`, `gerrit-post` 1.0.5, and the MTK Connect cutover from [5.0.0 to 5.0.1](upgrade_guide_5_0_0_to_5_0_1.md)) and from one brownfield run of 5.0.0 to that tree. Review the Terraform plan for **your** state before you apply.

If this environment is already on 5.0.1, skip [Section #1](#section-1---back-up-mongodb) and [Section #5](#section-5---enable-the-mtk-connect-module). The Gerrit walk still runs.

## Table of Contents

- [Overview](#overview)
- [Prerequisites](#prerequisites)
- [Configuration Placeholders](#configuration-placeholders)
- [Section #1 - Back up MongoDB](#section-1---back-up-mongodb)
- [Section #2 - Update the Repository](#section-2---update-the-repository)
- [Section #3 - Align terraform.tfvars](#section-3---align-terraformtfvars)
- [Section #4 - Run the Deployment Script](#section-4---run-the-deployment-script)
  - [Section #4a - Gerrit operator walk](#section-4a---gerrit-operator-walk)
  - [Section #4b - Gerrit 3.14.2 pod and account sequence](#section-4b---gerrit-3142-pod-and-account-sequence)
- [Section #5 - Enable the mtk-connect Module](#section-5---enable-the-mtk-connect-module)
- [Section #6 - Developer Portal and role checks](#section-6---developer-portal-and-role-checks)
- [Section #7 - Verification](#section-7---verification)
- [Related documentation](#related-documentation)

---

## Overview

**Keep enabled modules as-is.** Do not disable them before the upgrade.

`./deploy.sh --apply` and `./container-deploy.sh --apply` run the Gerrit operator walk before Terraform when the cluster already exists. The walk pauses auto-sync on the Gerrit applications, installs each operator step, rewrites stored objects to `v1beta18`, points owner references at `v1beta18`, marks indexes not ready on a 3.11.1 pod, and turns auto-sync back on. A dropped connection during that walk is recovered by running the same apply again. Do not turn Gerrit auto-sync back on by hand while the walk is unfinished.

| Change | Action required |
| --- | --- |
| Gerrit 3.11.1 to 3.14.2. Operator storage moves `v1beta15` to `v1beta18`. `gerrit-post` moves to `1.0.5` and repairs `refs/sequences/accounts` so the first Keycloak sign-in is not HTTP 403. | [Section #4](#section-4---run-the-deployment-script). Details of the image and the index rebuild are in [Gerrit 3.11.1 to 3.14.2](gerrit_3_11_1_to_3_14_2_migration.md). |
| An apply can stop after a Connect Gateway reset, or with `Gerrit definitions do not share one storage version`, and leave `gerrit` and `gerrit-operator` paused. | Re-run the same apply. The script resumes from the stored version, deletes empty definitions the chart no longer ships, and restores auto-sync when the walk finishes. |
| `gerrit-0` can stay on the 3.11.1 image in `CrashLoopBackOff` (`No index versions for index 'changes' ready`) after the walk marks indexes not ready. The StatefulSet will not replace a pod that is not Ready. | [Section #4b](#section-4b---gerrit-3142-pod-and-account-sequence). Delete the pod only. Do not delete the PVCs. |
| `sdv_cluster_version` in the sample can already be retired on the release channel. The tested run replaced `1.34.9-gke.1322001` with `1.34.12-gke.1776001` on `STABLE` in `europe-west1` (2026-12-16). | [Section #3](#section-3---align-terraformtfvars). |
| MTK Connect leaves the platform chart and becomes the `mtk-connect` module, when this environment has not already done the 5.0.1 cutover. | [Section #1](#section-1---back-up-mongodb) and [Section #5](#section-5---enable-the-mtk-connect-module). |
| `components.horizoncore` and the platform image tags in `versions.yaml` change. On the tested tree: `horizoncore` `5.0.13`, `horizon-api-app` `1.1.4`, `module-manager-app` `0.3.11`, `gerrit-post` `1.0.5`. Role checks ship with this release. | [Section #6](#section-6---developer-portal-and-role-checks) and [RBAC upgrade guide](rbac_upgrade_guide.md). |
| There are no new `terraform.tfvars` keys for this cutover. | [Section #3](#section-3---align-terraformtfvars). |

---

## Prerequisites

Before starting the upgrade:

- The **5.0.0 environment is fully deployed and healthy**. Argo CD applications should be `Synced` and `Healthy`.
- You can run the deployment workflow (`container-deploy.sh` or `deploy.sh`).
- You have Argo CD admin access and `kubectl` access to the cluster.
- **Keep enabled modules as-is during the upgrade.**
- No Android or OpenBSW job that uses MTK Connect is running, if the platform chart still installs MTK Connect.
- Inventory before apply (record the values; do not change the objects):

```bash
kubectl get nodes
kubectl -n <PREFIX>argocd get applications
kubectl get crd -o custom-columns=NAME:.metadata.name,STORAGE:.spec.versions[?(@.storage==true)].name,STORED:.status.storedVersions \
  | grep -E 'NAME|gerritoperator'
kubectl -n <PREFIX>gerrit get pod gerrit-0 \
  -o jsonpath='{.spec.containers[0].image}{"\n"}'
kubectl -n <PREFIX>argocd get application <PREFIX>mtk-connect
kubectl -n <PREFIX>mtk-connect get deployments,persistentvolumeclaims
```

Gerrit custom resource definitions on 5.0.0 store `v1beta15`. `gerrit-0` runs a `3.11.1` image. If `<PREFIX>mtk-connect` is already absent and `mod-mtk-connect` exists, this environment has done the 5.0.1 cutover.

---

## Configuration Placeholders

| Placeholder | Description | Example |
| --- | --- | --- |
| `SUB_DOMAIN` | Environment subdomain (`sdv_env_name` in tfvars) | `upgrade` |
| `HORIZON_DOMAIN` | Root domain (`sdv_root_domain` in tfvars) | `example.com` |
| `GCP_PROJECT_ID` | GCP project ID | `my-cloud-project-abc-123` |
| `REGION` | Cluster region (`sdv_gcp_region` in tfvars) | `europe-west1` |
| `CHANNEL` | GKE release channel (`sdv_cluster_release_channel` in tfvars) | `STABLE` |
| `PREFIX` | Namespace prefix (empty on the main environment, `<name>-` on sub-environments) | `sub-` |
| `BRANCH_NAME` | Git branch this environment deploys. It must contain the 5.1.0 tree | `main` |

---

## Section #1 - Back up MongoDB

Skip this section when [Prerequisites](#prerequisites) showed that MTK Connect is already the module.

The platform sync does not delete MongoDB. Take a backup anyway when the environment matters:

```bash
kubectl -n <PREFIX>mtk-connect exec deploy/mtk-connect-mongodb -- mongodump --archive --gzip > mtk-connect.archive.gz
```

Check that the file is not empty and keep it until [Section #7](#section-7---verification) has passed.

Record the PersistentVolume names and confirm their reclaim policy is `Delete` before the cutover. The commands and the pass conditions are in [Upgrade Guide 5.0.0 to 5.0.1 - Prerequisites](upgrade_guide_5_0_0_to_5_0_1.md#prerequisites) and [Section #3](upgrade_guide_5_0_0_to_5_0_1.md#section-3---check-the-platform-sync).

---

## Section #2 - Update the Repository

If this environment already deploys `main` on your fork, update that branch so it contains the 5.1.0 tree, then pull and deploy. Leave `scm_repo_branch` as `main`.

```bash
git fetch origin
git checkout main
git pull --rebase
test -f versions.yaml
test -f tools/scripts/gerrit/migrate-gerrit-operator-api.sh
```

`deploy.sh` applies this checkout. `container-deploy.sh` clones `scm_repo_branch`. Both must be the same 5.1.0 tree.

If you deploy another branch, check that branch out instead and set `scm_repo_branch` to it in [Section #3](#section-3---align-terraformtfvars).

Read `components.horizoncore` in `versions.yaml` on `<BRANCH_NAME>`. The Developer Portal image tag follows that value. On the tested tree it is `5.0.13`.

---

## Section #3 - Align terraform.tfvars

Leave `scm_repo_branch` unchanged when it is already the branch you updated in [Section #2](#section-2---update-the-repository). Otherwise set it to that branch. `scm_repo_url` must be the remote that has it.

5.1.0 does not add or rename operator keys in `terraform/env/terraform.tfvars`.

`sdv_cluster_version` is a floor (`min_master_version`), not a pin that GKE will keep serving. Before the plan, confirm the value in tfvars is still valid for `<CHANNEL>` in `<REGION>`:

```bash
gcloud container get-server-config --location=<REGION> \
  --flatten='channels' --filter='channels.channel=<CHANNEL>' \
  --format='yaml(channels.defaultVersion,channels.validVersions)'
```

If the current value is missing from `validVersions`, set `sdv_cluster_version` to a version on that same channel. Stay on the same minor when one is listed. Raising the floor can upgrade the control plane. That is expected. Do not change `sdv_cluster_release_channel` only to keep an old version string.

On the tested run, `STABLE` in `europe-west1` no longer accepted the sample value `1.34.9-gke.1322001`. Apply failed with `Master version "1.34.9-gke.1322001" is unsupported`. The replacement used there was `1.34.12-gke.1776001`. Use a version from the command above. That patch will itself be retired.

Role-check keys are covered in [RBAC upgrade guide - Section #3](rbac_upgrade_guide.md#section-3---align-terraformtfvars).

---

## Section #4 - Run the Deployment Script

From `tools/scripts/deployment`, run a plan first. `--apply` does not ask for confirmation.

```bash
./container-deploy.sh --plan   # or ./deploy.sh --plan
```

Stop if the plan replaces the cluster. Image updates should follow `versions.yaml` on `<BRANCH_NAME>`, including `gerrit-post` `1.0.5`, `horizon-api-app`, `module-manager-app`, and `horizon-dev-portal` equal to `components.horizoncore`.

Apply with the same mode you used for the plan:

```bash
./container-deploy.sh --apply   # or ./deploy.sh --apply
```

### Section #4a - Gerrit operator walk

The apply prints one line per Gerrit custom resource definition, then `Preparing this cluster for the Gerrit operator pins in gitops/values.yaml`. It pauses auto-sync on `<PREFIX>argocd/gerrit` and `<PREFIX>argocd/gerrit-operator`, then walks `v1beta15` to `v1beta16` to `v1beta17` to `v1beta18`.

If the apply stops during the walk (a `connection reset by peer`, or `Gerrit definitions do not share one storage version` on the next run), run the same apply again. Do not restore auto-sync yourself. The script marks paused applications with `horizon-sdv/gerrit-migration-paused=true` and clears that annotation when the walk finishes. An empty definition the newer chart no longer ships, such as `incomingreplicationtasks.gerritoperator.google.com`, is deleted. If that definition still has objects, the script stops and names it.

Pass condition for the walk:

```bash
kubectl get crd -o custom-columns=NAME:.metadata.name,STORED:.status.storedVersions \
  | grep gerritoperator
```

Every listed definition has `storedVersions` of `[v1beta18]`. `incomingreplicationtasks.gerritoperator.google.com` is gone.

### Section #4b - Gerrit 3.14.2 pod and account sequence

After the walk, Argo CD syncs `<PREFIX>gerrit` to the 3.14.2 image in `gitops/values.yaml` (`v0.1-838-gfcfe8f33e2-3.14.2-867-ge39fb28ce8` on the tested tree).

```bash
kubectl -n <PREFIX>gerrit get statefulset gerrit \
  -o jsonpath='{.spec.template.spec.containers[0].image}{"\n"}'
kubectl -n <PREFIX>gerrit get pod gerrit-0 \
  -o jsonpath='{.spec.containers[0].image}{" ready="}{.status.containerStatuses[0].ready}{"\n"}'
```

If the StatefulSet template is the 3.14.2 image and `gerrit-0` is still the 3.11.1 image in `CrashLoopBackOff`, the running pod is holding the old revision. The log shows `No index versions for index 'changes' ready`. Delete the pod so the StatefulSet creates it from the 3.14.2 template. The init container rebuilds the indexes. That can take a while. Do not delete `gerrit-shared-git` or `gerrit-site-gerrit-0`.

```bash
kubectl -n <PREFIX>gerrit delete pod gerrit-0
kubectl -n <PREFIX>gerrit wait --for=condition=Ready pod/gerrit-0 --timeout=30m
```

`gerrit-post` `1.0.5` runs as an Argo CD Sync hook on `<PREFIX>horizon-sdv`. It creates or advances `refs/sequences/accounts` in `All-Users.git` so the value is above the highest account id. Hook changes do not mark the application `OutOfSync`. If the apply changed nothing else in `<PREFIX>horizon-sdv`, sync that application once in Argo CD so the hook runs. Then sign in to Gerrit through Keycloak with a user that has no Gerrit account yet. The sign-in must succeed. HTTP 403 on that first sign-in means the sequence was not updated: sync `<PREFIX>horizon-sdv` again and read the `gerrit-post` Job log.

---

## Section #5 - Enable the mtk-connect Module

Skip this section when the platform Application `<PREFIX>mtk-connect` was already gone before the upgrade.

After apply, Argo CD syncs `<PREFIX>horizon-sdv`. The PreSync Job `<PREFIX>mtk-connect-migration` runs first. If it fails, the sync stops before anything is pruned. The checks, the `Retain` policy, and the StorageClass deletion are in [Upgrade Guide 5.0.0 to 5.0.1 - Section #3](upgrade_guide_5_0_0_to_5_0_1.md#section-3---check-the-platform-sync). Do not continue while a PersistentVolume still has the policy `Delete`.

Do not sync `<PREFIX>horizon-sdv` with prune turned off. The cutover prunes the platform Application and the objects the module will adopt.

When `<PREFIX>horizon-sdv` is `Synced`, enable the module in the same maintenance window. In the Developer Portal open **Administration → Modules** and enable **mtk-connect**. Enable it in the main environment first. The CRDs are cluster-wide and are installed there. Wait until the module is `READY` and the six `mod-mtk-connect-*` applications are `Synced` / `Healthy`.

---

## Section #6 - Developer Portal and role checks

`components.horizoncore` changes between 5.0.0 (`5.0.0`) and the tested 5.1.0 tree (`5.0.13`), so the Developer Portal pod rolls with the new tag. If the running image is still the old tag after `<PREFIX>horizon-sdv` is `Synced`, restart it:

```bash
kubectl -n <PREFIX>horizon-dev-portal rollout restart deployment/<PREFIX>horizon-dev-portal
kubectl -n <PREFIX>horizon-dev-portal rollout status deployment/<PREFIX>horizon-dev-portal
```

`<PREFIX>horizon-api` must run `horizon-api-app` at the tag in `versions.yaml` (`1.1.4` on the tested tree). A pod that crash-loops with `flag provided but not defined: -role-order` is still on an older image. Wait for the rollout, or sync `<PREFIX>horizon-api` again.

Prepare groups and tfvars as in the [RBAC upgrade guide](rbac_upgrade_guide.md) before you rely on the portal. Users sign in again after the upgrade.

---

## Section #7 - Verification

1. Argo CD: `<PREFIX>horizon-sdv`, `<PREFIX>gerrit`, `<PREFIX>gerrit-operator`, `<PREFIX>horizon-api`, and `<PREFIX>module-manager` are `Synced` / `Healthy`. Auto-sync is on for the Gerrit applications, and they have no `horizon-sdv/gerrit-migration-paused` annotation.
2. Every `*gerritoperator.google.com` custom resource definition stores only `v1beta18`.
3. `gerrit-0` is Ready on the 3.14.2 image. The StatefulSet owner reference is `gerritoperator.google.com/v1beta18`.
4. A Keycloak user with no Gerrit account can open Gerrit. The first sign-in is not HTTP 403.
5. If MTK Connect was cut over in this upgrade: the six `mod-mtk-connect-*` applications are `Synced` / `Healthy`, the two PVCs are bound to the PersistentVolumes recorded in [Section #1](#section-1---back-up-mongodb), and `https://<SUB_DOMAIN>.<HORIZON_DOMAIN>/mtk-connect` still lists the users, agents and testbenches from before the upgrade.
6. Modules that were enabled before the upgrade are still `Synced` / `Healthy`.
7. `<PREFIX>horizon-api` runs the `horizon-api-app` tag from `versions.yaml` and is Ready.

```bash
kubectl -n <PREFIX>argocd get applications
kubectl get crd -o custom-columns=NAME:.metadata.name,STORED:.status.storedVersions | grep gerritoperator
kubectl -n <PREFIX>gerrit get pod gerrit-0
kubectl -n <PREFIX>gerrit get statefulset gerrit \
  -o jsonpath='{.metadata.ownerReferences[0].apiVersion}{"\n"}'
kubectl -n <PREFIX>horizon-api get pods \
  -o custom-columns=NAME:.metadata.name,READY:.status.containerStatuses[0].ready,IMAGE:.spec.containers[0].image
```

This guide does not define a rollback to 5.0.0. The Gerrit site cannot return to 3.11.1 after `gerrit init` has run on 3.14.2. If MongoDB data is lost, restore the archive from [Section #1](#section-1---back-up-mongodb) with `mongorestore --archive --gzip`.

---

## Related documentation

| Area | Documentation |
| --- | --- |
| Gerrit image, index rebuild, and operator steps | [gerrit_3_11_1_to_3_14_2_migration.md](gerrit_3_11_1_to_3_14_2_migration.md) |
| MTK Connect cutover in full | [upgrade_guide_5_0_0_to_5_0_1.md](upgrade_guide_5_0_0_to_5_0_1.md) |
| Role checks | [rbac_upgrade_guide.md](rbac_upgrade_guide.md) |
| Terraform provider pins | [upgrade_guide_terraform_provider_pins.md](upgrade_guide_terraform_provider_pins.md) |
| The module | [MTK Connect module README](../../gitops/modules/mtk-connect-module/README.md) |
| Other upgrade paths | [guides/README.md](README.md#upgrade-guides) |
| Previous platform upgrade (4.3.0 to 5.0.0) | [upgrade_guide_4_3_0_to_5_0_0.md](upgrade_guide_4_3_0_to_5_0_0.md) |
