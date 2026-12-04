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

# Horizon Cloud Workstations resources

The custom resource definitions are in `crds/`. Each instance is namespaced and lives in `cloud-workstations`, with the controller. The definitions themselves are cluster-scoped.

Config Connector is the GitOps pin `1.156.0` (`gitops/apps/configconnector-operator`). The controller creates a same-named Config Connector object for each Horizon resource and copies only the fields in the Config Connector column. It never writes the Workstations API column onto that object.

Do not set `cnrm.cloud.google.com/reconcile-interval-in-seconds: "0"` to keep Config Connector away from the API-owned fields. A value of `0` stops Config Connector from reconciling that object, including the fields it does own. The split below is how those fields stay with the Workstations API. Cutover and rollback for the operator pin are in the [Config Connector operator README](../../../apps/configconnector-operator/README.md).

Start and stop are not fields. The `cws-user-start-workstation` and `cws-user-stop-workstation` workflows call Google Cloud directly.

## WorkstationCluster

| Horizon field | Writer |
|---------------|--------|
| `project`, `location`, `network`, `subnetwork` | Config Connector, as `projectRef`, `location`, `networkRef`, and `subnetworkRef` |
| `displayName`, `resourceID`, `privateClusterConfig`, `labels`, `annotations` | Config Connector, when set |

`project`, `location`, `network`, `subnetwork`, and `resourceID` cannot be changed after they are set.

## WorkstationConfig

| Horizon field | Writer |
|---------------|--------|
| `clusterRef` | Config Connector `parentRef`. The parent name is the Horizon cluster name. |
| `displayName`, `idleTimeout`, `runningTimeout`, `replicaZones`, `resourceID` | Config Connector, when set |
| `container` | Config Connector. Copied fields: `image`, `command`, `args`, `env`, `runAsUser`, `workingDir`. |
| `host.gceInstance` | Config Connector. Copied fields: `machineType`, `bootDiskSizeGB`, `serviceAccountScopes`, `disablePublicIPAddresses`, `enableNestedVirtualization`, `poolSize`, `tags`, `shieldedInstanceConfig`, `confidentialInstanceConfig`. |
| Host VM service account | Config Connector `serviceAccountRef`. The controller always sets `gke-cws-host-vm-sa`. It is not a Horizon spec field. `poolSize` is `0` when unset. |
| `persistentDirectories` | Config Connector. Copied fields: `mountPath`, and on `gcePD`: `diskType`, `fsType`, `reclaimPolicy`, `sizeGB`, `sourceSnapshot`. |
| `readinessChecks`, `encryptionKey`, `labels`, `annotations` | Config Connector, when set |
| `disableSsh`, `allowedPorts`, `ephemeralDirectories`, `host.gceInstance.accelerators` | Workstations API. Config Connector has no accelerators field. The controller sends only `host.gce_instance.disable_ssh`, `allowed_ports`, `ephemeral_directories`, and `host.gce_instance.accelerators`. The last read, including the live accelerators, is `status.posture`. While Config Connector reports `UpdateFailed`, the controller sends only the accelerators mask, to release a GPU the spec no longer asks for. `accelerators` accepts at most one `nvidia-tesla-t4` with `count: 1`. A GPU added to the config outside Horizon is removed on the next reconcile, because the spec is the source of truth. |
| `admins` | Workstations API `setIamPolicy` for `roles/workstations.admin`. Required, with at least one entry: the API server rejects an omitted or empty list. Members not on the list lose the role, including unconditional members granted outside Horizon. Other roles and conditional bindings stay. |

`clusterRef` and `resourceID` cannot be changed after they are set. `replicaZones` is create-only in the Portal workflow.

`admins` accepts only `user:`, `group:` and `serviceAccount:` members. The API server rejects `domain:`, `principal://` and `principalSet://`.
`container.image` must start with this environment's Artifact Registry, `<region>-docker.pkg.dev/<projectID>/`. A `ValidatingAdmissionPolicy` in this chart enforces it on create and update. An update that leaves an existing image unchanged is still allowed, so configurations created before the policy can be edited and deleted.

## Workstation

| Horizon field | Writer |
|---------------|--------|
| `configRef` | Config Connector `parentRef`. The parent name is the Horizon configuration name. |
| `displayName`, `resourceID`, `labels`, `annotations` | Config Connector, when set |
| `users` | Workstations API `setIamPolicy` for `roles/workstations.user`. An empty list removes every unconditional member of that role, including members granted outside Horizon. Other roles and conditional bindings stay. |

`configRef` and `resourceID` cannot be changed after they are set.

`users` accepts only `user:`, `group:` and `serviceAccount:` members. The API server rejects `domain:`, `principal://` and `principalSet://`.

`status` on all three kinds is written by the controller. It includes `phase`, conditions, and, when Config Connector has reported them, the external name and observed state.
