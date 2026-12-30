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

This version registers the module and prepares its namespace. It does not create or control VMs or images yet, and it has no controller, custom resources or workflow templates.

## Prerequisites

None. The module has no dependencies on other modules and needs no extra Google Cloud permissions.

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
| ConfigMap, Deployment and Service `mod-vm-manager-overview` | `<prefix>vm-manager-overview` | Serve `portal/overview.html` to the Developer Portal on Service port 80 (`nginx` runs non-root with a read-only root filesystem on container port 8080) |

A workload added to `<prefix>vm-manager` needs its own NetworkPolicy for any traffic other than DNS.

## Configuration

Module Manager sets these values when the module is enabled. Do not set them in `values.yaml`.

| Value | Content |
|-------|---------|
| `moduleName` | `vm-manager`, from the catalog |
| `overviewNamespace` | `overviewServiceNamespace` from the catalog |
| `repo.url`, `repo.revision` | Git source of the module |
| `config` | Platform configuration. The chart reads `namespacePrefix`, `isSubEnvironment`, `enableNetworkPolicies`, `probeSourceCIDRs`, `nginx.image` and `nginx.tag` |

## Enable and disable

Use **Administration → Modules** in the Developer Portal. To check the result on the main environment:

```bash
kubectl get application mod-vm-manager -n argocd
kubectl get networkpolicy -n vm-manager
kubectl get deployment,service -n vm-manager-overview
```

Disabling the module deletes `mod-vm-manager`, and Argo CD then deletes both namespaces and everything in them.

## Check the chart locally

```bash
python3 gitops/modules/vm-manager-module/tests/smoke_test.py
```

The smoke test needs `helm` and PyYAML, but no cluster. It lints the chart, checks the resources rendered for the main environment, checks that a sub-environment renders none, and compares the overview Service with the catalog entry. It is not part of CI.

To see the rendered manifests:

```bash
helm lint gitops/modules/vm-manager-module \
  -f .agents/plugins/horizon-dev/skills/horizon-create-module/scripts/lint-values.yaml
helm template mod-vm-manager gitops/modules/vm-manager-module \
  -f .agents/plugins/horizon-dev/skills/horizon-create-module/scripts/lint-values.yaml \
  --set moduleName=vm-manager
```
