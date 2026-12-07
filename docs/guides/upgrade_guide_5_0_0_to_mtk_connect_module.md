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

# Upgrade Guide: 5.0.0 to the release with the MTK Connect module

This guide explains how to upgrade an existing Horizon SDV 5.0.0 environment to the release that moves MTK Connect out of the platform chart and into the `mtk-connect` module, and how to keep the MTK Connect data.

The number of that release is not assigned yet. When it is, rename this file to `upgrade_guide_5_0_0_to_<release>.md` and update the title and the row in [README.md](README.md#upgrade-guides).

This is a brownfield cutover. It is not a greenfield install ([deployment_guide.md](../deployment_guide.md)). The steps come from the change itself (`gitops/templates/mtk-connect-migration.yaml` and `gitops/modules/mtk-connect-module`). A run on an existing environment is still to be done: record its result here before the release.

## Table of Contents

- [Overview](#overview)
- [Prerequisites](#prerequisites)
- [Configuration Placeholders](#configuration-placeholders)
- [Section #1 - Back up MongoDB](#section-1---back-up-mongodb)
- [Section #2 - Update the Repository and Run the Deployment Script](#section-2---update-the-repository-and-run-the-deployment-script)
- [Section #3 - Check the Platform Sync](#section-3---check-the-platform-sync)
- [Section #4 - Enable the mtk-connect Module](#section-4---enable-the-mtk-connect-module)
- [Section #5 - Restart the Developer Portal](#section-5---restart-the-developer-portal)
- [Section #6 - Verification](#section-6---verification)
- [Related documentation](#related-documentation)

---

## Overview

Up to 5.0.0 the platform chart installs MTK Connect: the Application `<PREFIX>mtk-connect`, its PVCs, the gateway route and the post Jobs. From this release the `mtk-connect` module installs it, and the platform chart keeps only the namespace and its baseline NetworkPolicies.

The order matters: **platform sync first, then enable the module.** Between the two steps the MTK Connect server keeps running with the same data, route and keys, and nothing manages it or renews its API key. Enable the module in the same maintenance window.

| Change | Action required |
| --- | --- |
| The platform chart no longer has `mtk-connect.yaml`, `mtk-connect-init.yaml`, `mtk-connect-post.yaml` and `gateway-mtk-connect.yaml`. A PreSync hook (`gitops/templates/mtk-connect-migration.yaml`) runs before every platform sync. On an environment with the old install it sets the two PersistentVolumes to `Retain`, removes the cascade finalizer from `<PREFIX>mtk-connect` and stops the platform Application tracking the PVCs, the route, the gateway policies and the MongoDB NetworkPolicies. | [Section #3](#section-3---check-the-platform-sync). If the hook fails, the sync fails before anything is pruned. |
| New optional module `mtk-connect` with six child Applications (`mod-mtk-connect-storage`, `-operator`, `-server`, `-gateway`, `-integration`, `-workflows`). | [Section #4](#section-4---enable-the-mtk-connect-module). The module adopts the running objects by name. |
| The MTK Connect admin key (`mtk-connect-apikey`, `workflow-mtk-connect-apikey`, Jenkins credential `jenkins-mtk-connect-apikey`) is created and renewed by the module's controller. The API-key CronJob of the platform chart is pruned. | [Section #4](#section-4---enable-the-mtk-connect-module). OpenBSW and Remotive jobs use that key, so they need the module enabled. |
| `workloads-android` has a soft dependency on `mtk-connect`. Android CVD Launcher, CTS Execution and the dev-instance jobs create an `MTKConnectTestbench` and no longer use the admin key. | With the module disabled, CVD Launcher fails at its first MTK step and CTS runs without MTK. See the [module README](../../gitops/modules/mtk-connect-module/README.md#android-workflows-and-jenkins). |
| The Android Jenkins job `Delete MTK Connect Testbench` is removed. The module's controller deletes an agent it created (registration `hz-*`) that has no testbench. | None. The OpenBSW job of the same name is unchanged. |
| Image changes: new image `mtk-connect-module-app`; `module-manager-app` `0.3.8` to `0.3.9`; `horizon-api-app` rebuild; the Developer Portal image is rebuilt. The platform images `mtk-connect-post`, `mtk-connect-post-key` and `keycloak-post-mtk-connect` are no longer built. | [Section #2](#section-2---update-the-repository-and-run-the-deployment-script) and [Section #5](#section-5---restart-the-developer-portal). The versions are in `terraform/modules/base/locals.tf`. |
| There are no new `terraform.tfvars` keys. | None. |

---

## Prerequisites

Before starting the upgrade:

- The **5.0.0 environment is fully deployed and healthy**. Argo CD applications should be `Synced` and `Healthy`.
- You can run the deployment workflow (`container-deploy.sh` or `deploy.sh`).
- You have Argo CD admin access and `kubectl` access to the cluster.
- No Android or OpenBSW job that uses MTK Connect is running. Testbenches that `mtk_connect.sh` created stay in MTK Connect; the module leaves agents alone whose registration does not start with `hz-`.
- Inventory before apply (record the values; do not change the objects):

```bash
kubectl -n <PREFIX>argocd get application <PREFIX>mtk-connect
kubectl -n <PREFIX>mtk-connect get deployments,persistentvolumeclaims
kubectl get persistentvolumes \
  -o custom-columns=NAME:.metadata.name,CLAIM:.spec.claimRef.name,POLICY:.spec.persistentVolumeReclaimPolicy \
  | grep -E 'NAME|mtk-connect-(mongodb|artifacts)'
kubectl get storageclass <PREFIX>mtk-connect-rwo -o jsonpath='{.reclaimPolicy}{"\n"}'
```

Record the two PersistentVolume names. Before the upgrade their policy and the StorageClass policy are `Delete`.

---

## Configuration Placeholders

| Placeholder | Description | Example |
| --- | --- | --- |
| `SUB_DOMAIN` | Environment subdomain (`sdv_env_name` in tfvars) | `upgrade` |
| `HORIZON_DOMAIN` | Root domain (`sdv_root_domain` in tfvars) | `example.com` |
| `PREFIX` | Namespace prefix (empty on the main environment, `<name>-` on sub-environments) | `sub-` |
| `BRANCH_NAME` | Git branch this environment deploys. It must contain the `mtk-connect` module | `main` |

---

## Section #1 - Back up MongoDB

The migration does not delete MongoDB. Take a backup anyway when the environment matters:

```bash
kubectl -n <PREFIX>mtk-connect exec deploy/mtk-connect-mongodb -- mongodump --archive --gzip > mtk-connect.archive.gz
```

Check that the file is not empty and keep it until [Section #6](#section-6---verification) has passed.

---

## Section #2 - Update the Repository and Run the Deployment Script

Update the branch this environment deploys so that it contains the release, as in [Upgrade Guide 4.3.0 to 5.0.0 - Section #1](upgrade_guide_4_3_0_to_5_0_0.md#section-1---update-the-repository). `terraform.tfvars` needs no change.

From `tools/scripts/deployment`, run a plan first. `--apply` does not ask for confirmation.

```bash
./container-deploy.sh --plan   # or ./deploy.sh --plan
```

Expected in the plan: the new image `mtk-connect-module-app`, `module-manager-app` `0.3.9`, `horizon-api-app` at its new tag, and a rebuild of `horizon-dev-portal`. Compare the image versions with `terraform/modules/base/locals.tf` on `<BRANCH_NAME>`. Stop if the plan replaces the cluster.

Apply with the same mode you used for the plan:

```bash
./container-deploy.sh --apply   # or ./deploy.sh --apply
```

---

## Section #3 - Check the Platform Sync

After apply, Argo CD syncs `horizon-sdv` on `<BRANCH_NAME>`. The PreSync Job `mtk-connect-migration` in `<PREFIX>argocd` runs first and is deleted when it succeeds. If it fails, the sync stops before anything is pruned: read the Job log, correct the cause and sync `horizon-sdv` again.

```bash
kubectl -n <PREFIX>argocd logs job/mtk-connect-migration   # only while the Job exists
```

Pass conditions, once `horizon-sdv` is `Synced`:

1. The Application `<PREFIX>mtk-connect` is gone.
2. The Deployments, Services and both PVCs in `<PREFIX>mtk-connect` still exist, and the pods are `Running`.
3. The two PersistentVolumes you recorded have the policy `Retain`.
4. `https://<SUB_DOMAIN>.<HORIZON_DOMAIN>/mtk-connect` still loads.
5. The StorageClass `<PREFIX>mtk-connect-rwo` is gone (the platform sync prunes it; the module creates it again with `Retain`).

```bash
kubectl -n <PREFIX>argocd get application <PREFIX>mtk-connect
kubectl -n <PREFIX>mtk-connect get deployments,pods,persistentvolumeclaims
kubectl get persistentvolumes \
  -o custom-columns=NAME:.metadata.name,CLAIM:.spec.claimRef.name,POLICY:.spec.persistentVolumeReclaimPolicy \
  | grep -E 'NAME|mtk-connect-(mongodb|artifacts)'
kubectl get storageclass <PREFIX>mtk-connect-rwo
```

If the StorageClass still exists with the policy `Delete`, delete it before you enable the module. Kubernetes does not allow that field to change, so the storage child would fail to sync. Bound volumes keep working without the class.

```bash
kubectl delete storageclass <PREFIX>mtk-connect-rwo
```

Do not continue while a PersistentVolume still has the policy `Delete`.

---

## Section #4 - Enable the mtk-connect Module

The `MTKConnectInstance`, `MTKConnectTestbench` and `MTKConnectDevice` CRDs are cluster-wide and are installed by the main environment only. **Enable the module in the main environment first.** A sub-environment applies the integration Application without installing the CRDs; enable it there only after the main environment has synced them.

In the Developer Portal open **Administration → Modules** and enable **mtk-connect**.

The children adopt the running objects by name: storage the PVCs (and it creates the StorageClass with `Retain`), server the Deployments, ConfigMap and Services, gateway the route, the policies and the NetworkPolicies. The controller keeps the existing `mtk-connect-apikey` while MTK Connect accepts it, so the admin key, users, agents and testbenches in MongoDB are kept.

Wait until the module is `READY`. `workloads-android` picks up the soft dependency after that; its Jenkins jobs read the ConfigMap `horizon-sdv-soft-features-workloads-android` in `<PREFIX>jenkins`.

---

## Section #5 - Restart the Developer Portal

The Developer Portal image tag is `components.horizoncore` from `versions.yaml`. When that value is the same as before the upgrade, the image is rebuilt under the same tag and the running pod keeps the old image. Restart it so that the landing page shows the MTK Connect card from the module:

```bash
kubectl -n <PREFIX>horizon-dev-portal rollout restart deployment/<PREFIX>horizon-dev-portal
kubectl -n <PREFIX>horizon-dev-portal rollout status deployment/<PREFIX>horizon-dev-portal
```

Skip this section when `components.horizoncore` changed: the new tag rolls the pod.

---

## Section #6 - Verification

1. Argo CD: `horizon-sdv` and the six `mod-mtk-connect-*` Applications are `Synced` / `Healthy`.
2. `MTKConnectInstance` `default` in `<PREFIX>mtk-connect` is `Ready`.
3. `https://<SUB_DOMAIN>.<HORIZON_DOMAIN>/mtk-connect` loads, existing users can sign in, and the agents and testbenches from before the upgrade are listed.
4. The two PVCs are bound to the PersistentVolumes you recorded in [Prerequisites](#prerequisites).
5. The Developer Portal landing page shows the MTK Connect card, and the `module-manager` pod runs the image `module-manager-app:0.3.9`.
6. An Android CVD Launcher run with MTK Connect creates a testbench, the devices are reachable in MTK Connect, and the testbench is gone when the run ends.

```bash
kubectl -n <PREFIX>argocd get applications | grep -E 'NAME|mod-mtk-connect'
kubectl -n <PREFIX>mtk-connect get mtkconnectinstances
kubectl -n <PREFIX>mtk-connect get persistentvolumeclaims
kubectl get storageclass <PREFIX>mtk-connect-rwo -o jsonpath='{.reclaimPolicy}{"\n"}'
```

If a step fails mid-way: re-run the deploy script from the same checkout, then Refresh and Sync `horizon-sdv`. The migration hook runs again on every platform sync and does nothing once the environment is moved. This guide does not define a rollback to 5.0.0. If MongoDB data is lost, restore the archive from [Section #1](#section-1---back-up-mongodb) with `mongorestore --archive --gzip`.

---

## Related documentation

| Area | Documentation |
| --- | --- |
| The module, its children, testbenches and cleanup | [MTK Connect module README](../../gitops/modules/mtk-connect-module/README.md) |
| What the migration hook does | [Moving an existing environment onto the module](../../gitops/modules/mtk-connect-module/README.md#moving-an-existing-environment-onto-the-module) |
| Deployment workflow (greenfield) | [deployment_guide.md](../deployment_guide.md) |
| Other upgrade paths | [guides/README.md](README.md#upgrade-guides) |
| Previous upgrade (4.3.0 to 5.0.0) | [upgrade_guide_4_3_0_to_5_0_0.md](upgrade_guide_4_3_0_to_5_0_0.md) |
