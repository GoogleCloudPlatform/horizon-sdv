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

# VM Manager

## Module Metadata

| Metadata Field | Value |
| :--- | :--- |
| **STATUS** | experimental |
| **OWNER** | Accenture |
| **CONTACT** | [horizon-sdv@accenture.com](mailto:horizon-sdv@accenture.com) |
| **CHART VERSION** | 0.1.0 |
| **CONTAINS_COMMERCIAL** | yes |

`CONTAINS_COMMERCIAL` is `yes` because the module is designed to build images with Packer (BUSL-1.1) and Ansible (GPL-3.0). This version contains neither.

## Purpose

VM Manager is the Horizon module for Compute Engine VMs and images used by workflow templates.

This version installs the controller, its identities and permissions, and the `VMManagerConfig` custom resource with the settings of the module. It does not create or control VMs or images yet, and it has no workflow templates.

## Prerequisites

The module has no dependencies on other modules.

Run `terraform apply` before you enable the module. It builds the controller image, sets `config.modules.vm-manager.containerImage`, and creates the service accounts, roles and firewall rule in [Google Cloud identities](#google-cloud-identities). Without the image key, `mod-vm-manager-operator` fails to render.

The module runs on the main environment only. On a sub-environment (`config.isSubEnvironment` is `true`) the chart renders no resources, so enabling the module there deploys nothing and the overview page is not available.

## Catalog

| Setting | Value |
|---------|-------|
| Module name | `vm-manager` |
| Chart path | `gitops/modules/vm-manager-module` |
| Parent Application | `mod-vm-manager` |
| Hard and soft dependencies | none |
| `autoDisableWhenUnused` | `false` (the module stays enabled until an admin disables it) |
| Overview Service | `mod-vm-manager-overview` in namespace `<prefix>vm-manager-overview` |

The catalog entry is in `gitops/apps/module-manager/templates/module-catalog.yaml`. `<prefix>` is `config.namespacePrefix`, which is empty on the main environment.

## What this chart deploys

| Resource | Namespace | Purpose |
|----------|-----------|---------|
| Namespace `<prefix>vm-manager` | - | Module-owned namespace |
| NetworkPolicies `default-deny-all`, `allow-dns` | `<prefix>vm-manager` | Block all traffic to and from pods except DNS lookups. Created when `config.enableNetworkPolicies` is true, which is the platform default |
| Namespace `<prefix>vm-manager-overview` | - | Namespace of the overview page |
| NetworkPolicies `default-deny-all`, `allow-overview-from-module-manager` | `<prefix>vm-manager-overview` | Block all egress and restrict ingress to Module Manager and kubelet probes on port 8080 when `config.enableNetworkPolicies` is true |
| Applications `mod-vm-manager-operator`, `mod-vm-manager-config` | `argocd` | Child Applications for the charts in `operator/` and `config/` |
| ConfigMap, Deployment and Service `mod-vm-manager-overview` | `<prefix>vm-manager-overview` | Serve `portal/overview.html` to the Developer Portal on Service port 80 (`nginx` runs non-root with a read-only root filesystem on container port 8080) |

A workload added to `<prefix>vm-manager` needs its own NetworkPolicy for any traffic other than DNS.

`mod-vm-manager-operator` deploys, in `<prefix>vm-manager`:

| Resource | Purpose |
|----------|---------|
| CRD `vmmanagerconfigs.vmmanager.horizon-sdv.io` (cluster-wide) | API of the module settings, with OpenAPI and CEL validation rules. Argo CD applies it server-side and never deletes it |
| Deployment `vm-manager-module` | The controller: one replica with leader election, non-root, read-only root filesystem, `/healthz` and `/readyz` on port 8080 |
| ServiceAccounts `vm-manager-controller`, `vm-manager-builder`, `vm-manager-exec` | Identities of the controller, image build Jobs and command Jobs. This version has no Jobs yet |
| Role and RoleBinding `vm-manager-controller` | The controller's permissions, in this namespace only. No ClusterRole and no access to Secrets |
| NetworkPolicies `allow-vm-manager-module-egress`, `allow-vm-manager-module-ingress` | HTTPS and Workload Identity out, kubelet probes in |

`mod-vm-manager-config` deploys the `VMManagerConfig` named `default`. Argo CD can sync it before the CRD exists. That sync fails and is retried until the operator Application has installed the CRD.

## Module settings

The `VMManagerConfig` named `default` holds the settings. The controller ignores any other name. Change the settings under `settings` in `values.yaml`, because Argo CD reverts edits made in the cluster.

| Field | Default | Meaning |
|-------|---------|---------|
| `limits.maxVMs` | `20` | VMs that exist at the same time, in any state |
| `limits.maxConcurrentImageBuilds` | `1` | Image builds that run at the same time |
| `limits.maxConcurrentCommands` | `10` | Commands that run at the same time |
| `defaults.maxLifetime` | `24h` | A VM is deleted after this time. From `5m` to `72h` |
| `defaults.maxRunDuration` | `12h` | A running VM is stopped after this time. From `5m` to `24h` |
| `defaults.idleTimeout` | `0s` | Time without a command or heartbeat before `idleAction` applies. `0s` turns the rule off |
| `defaults.idleAction` | `Stop` | `Stop` or `Delete` |
| `defaults.commandTimeout` | `10m` | A command is ended after this time |
| `garbageCollection.interval` | `15m` | Time between two searches for orphaned VMs and disks |
| `garbageCollection.orphanGrace` | `30m` | Age an orphan must reach before it is deleted |

The ranges of `maxLifetime` and `maxRunDuration` (and `maxRunDuration <= maxLifetime`) are enforced by the CRD's CEL validation rules and re-checked by the controller.

**This version only checks the settings.** No limit is enforced yet, because there are no VMs, images or commands to apply it to.

`status.phase` is `Ready` when the settings are valid and `Degraded` when they are not. The `Ready` condition has the reason. The status describes the current settings only when `status.observedGeneration` equals `metadata.generation`:

```bash
kubectl get vmmanagerconfig default -n vm-manager -o yaml
```

## Google Cloud identities

Terraform creates these service accounts (`terraform/env/main.tf`) and their roles (`terraform/modules/base/main.tf`). None has a basic role or project-wide `roles/iam.serviceAccountUser`.

| Google service account | Used by | Roles |
|------------------------|---------|-------|
| `gke-vm-manager-module-sa` | ServiceAccount `vm-manager-controller` | `horizonVmManagerController`, only on VMs, disks and images named `hz-*`; `horizonVmManagerControllerUnconditioned` for lists and operations |
| `gke-vm-manager-build-sa` | ServiceAccount `vm-manager-builder` | `horizonVmManagerBuilder`, `roles/iap.tunnelResourceAccessor`, and `roles/compute.osAdminLogin` conditioned on `hz-bld-*` VMs |
| `gke-vm-manager-exec-sa` | ServiceAccount `vm-manager-exec` | `horizonVmManagerExecUnconditioned` for zones, `roles/iap.tunnelResourceAccessor`, and `roles/compute.osLogin` conditioned on `hz-vm-*` VMs |
| `gke-vm-manager-vm-sa` | Attached to VMs | `roles/logging.logWriter`, `roles/monitoring.metricWriter`, and `roles/artifactregistry.reader` on the platform repository |

- Commands run without `sudo`, because `gke-vm-manager-exec-sa` has `roles/compute.osLogin` and not `roles/compute.osAdminLogin`.
- Config Connector, the builder and the command runner may act as `gke-vm-manager-vm-sa`, and as no other account.
- Firewall rule `vm-manager-allow-iap-ssh` allows SSH to VMs that run as `gke-vm-manager-vm-sa`, from Identity-Aware Proxy only.

## Configuration

Module Manager sets these values when the module is enabled. Do not set them in `values.yaml`.

| Value | Content |
|-------|---------|
| `moduleName` | `vm-manager`, from the catalog |
| `overviewNamespace` | `overviewServiceNamespace` from the catalog |
| `repo.url`, `repo.revision` | Git source of the module |
| `config` | Platform configuration. The chart reads `projectID`, `namespacePrefix`, `isSubEnvironment`, `enableNetworkPolicies`, `probeSourceCIDRs`, `nginx.image`, `nginx.tag` and `modules.vm-manager.containerImage` |

## Enable and disable

Use **Administration → Modules** in the Developer Portal. To check the result on the main environment:

```bash
kubectl get application -n argocd -l horizon-sdv.io/module=vm-manager
kubectl get deployment,vmmanagerconfig -n vm-manager
kubectl get networkpolicy -n vm-manager
kubectl get deployment,service -n vm-manager-overview
```

Disabling the module deletes `mod-vm-manager`, and Argo CD then deletes both namespaces and everything in them. The CRD stays in the cluster without any objects. To remove it as well, after the module is disabled:

```bash
kubectl delete crd vmmanagerconfigs.vmmanager.horizon-sdv.io
```

## Controller development

The Go sources are in `terraform/modules/sdv-container-images/images/vm-manager-module/vm-manager-module-app`. Terraform builds the image from the standard `sdv-container-images` directory. Its tag is `images.vm-manager-module-app` in `versions.yaml`: raise it for each change that must roll out.

```bash
cd terraform/modules/sdv-container-images/images/vm-manager-module/vm-manager-module-app
go generate ./...   # after a change in api/v1alpha1: updates the CRD in gitops/modules/vm-manager-module/operator/files/crds
go test ./...
```

## Check the chart locally

```bash
python3 gitops/modules/vm-manager-module/tests/smoke_test.py
```

The smoke test needs `helm` and PyYAML, but no cluster. It lints the three charts, checks the resources rendered for the main environment and the hardening and permissions of the controller, checks that a sub-environment renders none, and compares the overview Service with the catalog entry. It is not part of CI.

To see the rendered manifests:

```bash
helm lint gitops/modules/vm-manager-module \
  -f .agents/plugins/horizon-dev/skills/horizon-create-module/scripts/lint-values.yaml
helm template mod-vm-manager gitops/modules/vm-manager-module \
  -f .agents/plugins/horizon-dev/skills/horizon-create-module/scripts/lint-values.yaml \
  --set moduleName=vm-manager
```
