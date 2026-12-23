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

# Storage Mirror Module

---

## Module Metadata

| Metadata Field | Value |
| :--- | :--- |
| **STATUS** | experimental |
| **OWNER** | Accenture |
| **CONTACT** | [horizon-sdv@accenture.com](mailto:horizon-sdv@accenture.com) |
| **CHART VERSION** | 0.1.0 |
| **CONTAINS_COMMERCIAL** | no |

---

## Overview

Helm chart: `gitops/modules/storage-mirror-module`. Argo CD parent Application `mod-storage-mirror`, catalog name
`storage-mirror`. Design: [docs/design/TAA-1593-storage-mirror-design.md](../../../docs/design/TAA-1593-storage-mirror-design.md).

The module keeps AOSP `repo` manifest mirrors (`repo init --mirror` + `repo sync`) and single-repository mirrors
(`git clone --mirror` + `git remote update`) on one shared Filestore volume. It replaces the Jenkins jobs under
`Android/Environment/Mirror` and keeps their on-disk layout: `/mnt/mirror-filestore-pvc/horizon-mirrors/<dir>` and the
`horizon-mirrors/metadata.yaml` catalog.

## What it deploys

| Component | Where | Notes |
|---|---|---|
| CRDs `StorageMirrorConfig`, `StorageMirror` (`storagemirror.horizon-sdv.io/v1alpha1`) | cluster | `Delete=false,Prune=false`: disabling the module keeps them |
| `StorageMirrorConfig/default` | `{prefix}horizon` | Rendered from `values.yaml` `mirror.*`; Git is its only writer |
| Controller `storage-mirror-module` | `{prefix}horizon` | Reconciles the volume, keeps mirror status, REST API on `:8443` (TLS), probes on `:8080` |
| `FilestoreInstance storage-mirror` (Config Connector) | `{prefix}horizon` | Created by the controller, `deletion-policy: abandon`, not tracked by Argo CD |
| Static PVs and claims `storage-mirror-rw`, `storage-mirror-ro` (`{prefix}workflows`), `sdv-mirror-filestore-pvc` (`{prefix}jenkins`, read-only) | cluster / namespaces | Created by the controller, `Retain`, not tracked by Argo CD |
| WorkflowTemplates `storage-mirror-create`, `-sync`, `-delete` and `-volume-init` (none exposed to the Horizon API catalog) with Sensors `webhook-storage-mirror-*` | `{prefix}workflows`, `{prefix}argo-events` | Child Application `mod-storage-mirror-argo-workflows` |
| Overview | `storage-mirror-overview` | nginx, Module Manager overview |

## Prerequisites

- Main environment only (`config.isSubEnvironment` false).
- Terraform from this branch: Workload Identity of `{prefix}workflows/storage-mirror-sync` on `gke-argo-workflows-sa`
  (log archiving), images `storage-mirror-module-app` and `storage-mirror-sync`, MODULE_CONFIG `storageMirror.network`
  and `containerImages.storageMirror*`.
- Config Connector (cluster mode, `roles/editor`): it creates and resizes the Filestore instance. No IAM rights are
  needed or granted.
- `file.googleapis.com` and the Filestore CSI driver (already enabled by Terraform).
- Schedules (`mirror.schedules[].cron` and per-mirror `schedule`) must fire: an expression that never matches (for
  example `0 0 30 2 *`) is rejected by the API and reported as `SchedulesValid=False` on `StorageMirrorConfig/default`.

## Scheduled sync of all mirrors

`mirror.scheduleAll` replaces the cron of the Jenkins Sync Mirror job with `SYNC_ALL_EXISTING_MIRRORS`. It is off by default.

```yaml
mirror:
  scheduleAll:
    enabled: true
    cron: "0 2 * * 6"     # five fields, UTC
    kinds: [repo]         # repo, git
    gc: None              # these runs only; empty = mirror.retention.gc
    syncTimeout: 20h      # these runs only; empty = the setting of the mirror or its kind
```

- Each tick starts one batch over all mirrors of these kinds that are not suspended. A failed mirror does not stop the others.
- It works next to `mirror.schedules` and the `schedule` of a mirror. If both fire at the same time, the mirror runs once and the
  batch follows that run. `schedule: None` does not keep a mirror out of `scheduleAll`; suspend it instead.
- Jenkins hashed values such as `H H * * *` are refused by the CRD: the Argo CD sync of the module fails with `Jenkins hashed cron (H)
  is not supported; use explicit minutes and hours (UTC)`. Other invalid values are reported as `ScheduleAllValid=False` on
  `StorageMirrorConfig/default`, and nothing is started.
- After a restart, a tick missed in the last hour is made up for; a tick that was served is not repeated.

## Required values and linting

Module Manager passes the platform `config` (MODULE_CONFIG, `gitops/templates/module-manager.yaml`). The chart does not
guess these values; a render without them stops with the message shown:

| Value | Set by | Error when missing |
|---|---|---|
| `config.zone` (or `mirror.volume.zone`) | Terraform `gcp_cloud_zone` | `mirror.volume.zone or config.zone is required` |
| `config.storageMirror.network` | Terraform `sdv_network` | `config.storageMirror.network is required (MODULE_CONFIG)` |
| `config.containerImages.storageMirrorModule`, `.storageMirrorSync` | Terraform image versions | `config.containerImages.<name> is required (MODULE_CONFIG)` |
| `config.nginx.image`, `.tag` | Terraform `versions.yaml` | `config.nginx.<key> is required (MODULE_CONFIG)` |
| `config.alpine.image`, `.tag` (volume-init permissions step) | Terraform `versions.yaml` | `config.alpine.<key> is required (MODULE_CONFIG)` |

Lint and render outside the cluster with the placeholder values in `ci/` (the child chart has its own):

```bash
helm lint gitops/modules/storage-mirror-module -f gitops/modules/storage-mirror-module/ci/lint-values.yaml
helm template t gitops/modules/storage-mirror-module -f gitops/modules/storage-mirror-module/ci/lint-values.yaml
helm lint gitops/modules/storage-mirror-module/argo-workflows -f gitops/modules/storage-mirror-module/argo-workflows/ci/lint-values.yaml
```

## How runs start

Every run enters through the shared Argo Events webhook (`/events/workflow`), like every other Horizon module:

- API, CLI and schedules: the controller posts the `workflow-dispatch` body; Sensor `webhook-storage-mirror-<purpose>`
  submits the Workflow.
- The templates carry `horizon-sdv.io/expose: "false"`, so the Developer Portal and `horizon workflow submit` do not
  list them; mirror changes go through `/v1/storage-mirror/*`, where Horizon API enforces the admin role.

The controller watches every Workflow labelled `horizon-sdv.io/module: storage-mirror` and keeps the CR status in step.
Workflows of a mirror without a `StorageMirror` (for example posted straight to the webhook) are not adopted; their
catalog entry can be brought under management with `POST /api/v1/import`. Argo enforces concurrency: semaphore
`storage-mirror-semaphores/sync` (value `mirror.concurrency.maxParallelSyncs`) and a mutex per mirror directory.

The sync workflows are the only writers of `metadata.yaml` (under `flock`), exactly like the Jenkins scripts were. Each
run reports the catalog and the volume usage back to the controller, which keeps the last snapshot in ConfigMap
`storage-mirror-catalog`.

## Security and trust assumptions

**Direct webhook posts (accepted risk).** The four Sensors listen on the shared, unauthenticated webhook EventSource.
With NetworkPolicies on, the platform policy `allow-webhook-ingress` (`gitops/templates/argo-events.yaml`) admits any
pod in `{prefix}argo-events` and `{prefix}horizon-api`, and the `storage-mirror-module` controller pods in
`{prefix}horizon`; with `config.enableNetworkPolicies: false` any pod in the cluster can post. Such a caller can start
`storage-mirror-create`, `-sync`, `-delete` (purge of a mirror directory; the template only checks that `confirm`
repeats the directory) or `-volume-init` without the `mirrors.admin` capability and without a `StorageMirror`.
The controller does not adopt those runs. What a direct post cannot do: mount the read-write claim from another
identity, or mount a Secret other than `storage-mirror-git-*` and `storage-mirror-module-api-tls` (both enforced by
ValidatingAdmissionPolicies). The follow-up is to have the controller create the Workflows itself and drop the Sensors.

**Admission.** In `{prefix}workflows`, only pods of service account `storage-mirror-sync` may mount
`storage-mirror-rw`, and those pods may mount only Secrets named `storage-mirror-git-*` or `storage-mirror-module-api-tls`.
The controller selects the credentials template with the parameter `useGitCredentials`; the Secret name is used only as
the volume source.

**Sync pods.** The agent passes neither the controller token nor its URL or CA path to `repo` / `git`
(`SM_CONTROLLER_*` is removed from their environment), limits them to `https` (`GIT_ALLOW_PROTOCOL`; repo mirrors also
allow `file`, which the `repo` launcher needs for its local `clone.bundle`), and talks to the
controller only with the module CA: if the CA file cannot be read it logs a warning and sends no reports for that run.

## REST API (in-cluster)

Base URL `https://storage-mirror-module.{prefix}horizon.svc.cluster.local:8443`. All routes need
`Authorization: Bearer <token>` from Secret `storage-mirror-module-api-token` (callers `default`, `horizon-api`,
`storage-mirror-agent`). End users go through Horizon API `/v1/storage-mirror/*` instead.

The controller creates the token Secret and the TLS Secret `storage-mirror-module-api-tls` (own CA) on its first start,
with copies holding only the agent token and `ca.crt` in `{prefix}workflows` and only the `horizon-api` token and
`ca.crt` in `{prefix}horizon-api`. They are not chart resources: renders never regenerate them and disabling the
module keeps them, like the mirror data. To rotate a token, set `previous` and a new `current` for the caller in
`tokens.json` and restart the controller; it rewrites the per-caller keys and the copies.

Horizon API checks access with the shared Horizon roles. Reads need `viewer` (`platform.view`). Every mutating call
(create, update, sync, cancel, delete, import, volume destroy, volume recreate) needs `admin`: the `mirrors.admin` capability, listed by
`GET /v1/me`. Members of the Keycloak `administrators` group are admins; a service account such as
`service-account-horizon-api-ci` needs the `admin` client role of `horizon-api`. With `config.roleChecks: false` every
signed-in user may make every call, as on the other Horizon API routes. Each mutating call is audited with the action
`mirrors.<verb>` (`create`, `update`, `delete`, `sync`, `cancel`, `import`, `volume.destroy`, `volume.recreate`).

| Method and path | Purpose |
|---|---|
| `GET /api/v1/mirrors` | List managed and unmanaged (catalog-only) mirrors |
| `POST /api/v1/mirrors` | Create (`{"name","kind":"repo|git","repo":{...}|"git":{"url",...},"lfs","schedule","syncTimeout"}`; for the first run only: `"gc"`, `"firstRunSyncTimeout"`) |
| `GET/PATCH/DELETE /api/v1/mirrors/{name}` | Get, update mutable fields, unregister (`?purge=true&confirm=<name>` deletes data; `uid=<uid>` refuses a newer mirror with the name) |
| `POST /api/v1/mirrors/{name}/sync`, `POST /api/v1/syncs` | Sync one, or `{"all":true}` (optionally with `"kinds":["repo"]`) / `{"mirrors":[..]}`; for these runs only: `"gc"`, `"syncTimeout"` |
| `GET /api/v1/syncs/{batchId}` | State of a sync of several mirrors |
| `GET /api/v1/mirrors/{name}/status`, `/runs` | Live progress, pending request id and run history |
| `POST /api/v1/mirrors/{name}/sync/cancel` | Stop the active run |
| `POST /api/v1/import` | Create Retain CRs for catalog entries without one: `{"mirrors":["<directory>",..]}` or `{"all":true}`; both or neither gets `400`, and an empty list counts as not given |
| `GET/DELETE /api/v1/volume`, `GET /api/v1/config` | Volume state, two-key destroy, effective config |
| `POST /api/v1/volume/recreate?confirm=<instance>` | Create a new, empty volume after a destroy |

Create and sync return a `requestId`. It shows up in `GET .../status` as `pendingRequestId` at once, then as
`currentRun.requestId`, then as `lastRun.requestId`. A sync requested while another request is pending or a run is active
starts no second run and returns the id of the first one; scheduled syncs behave the same. If the Argo Events webhook
cannot be reached, the request stays pending (condition `Dispatched=False/DispatchFailed`) and is sent again after 15 s,
doubling up to 5 min.

**Options of one run.** `gc` (`None`, `Auto`, `Aggressive`) and the timeout (`6h`, `90m`; greater than zero) in a request win
over the mirror (`syncTimeout`) and the module (`mirror.retention.gc`, `mirror.defaults.*.syncTimeout`), for that run only.
A field that is absent changes nothing; `"gc":"None"` switches gc off whatever the module says. Bad values get 422. In a
create body the option is called `firstRunSyncTimeout`, because `syncTimeout` is the lasting setting of the mirror. A
request that joins a pending request or an active run does not change that run: `detail` in the answer then ends with, for
example, `; not applied: gc, syncTimeout`. CLI: `horizon mirror sync NAME --gc Aggressive --timeout 6h`. A timeout above the pod
deadline (`workflows.activeDeadlineSeconds`: 26 h for repo, 8 h for git) has no effect: the deadline ends the run first.

**Batches.** `POST /api/v1/syncs` returns `{"batchId", "items":[{"name","requestId"}], "results":[{"mirror","requestId","runId","detail"}]}`.
`GET /api/v1/syncs/{batchId}` returns `aggregate` with `state` (`running` until every mirror is done, then `failed` if at least one
failed, else `succeeded`) and the counts, and `mirrors` with the phase and result of each. A mirror that is suspended, unknown or gets no
run within 2 hours counts as failed; one that joined an earlier run gets the result of that run. A mirror keeps its latest 100 batches;
an older or unknown batch gives 404. CLI: `horizon mirror sync --all --kind repo`, then `horizon mirror batch BATCH_ID`. JSON examples:
section 9.1 of the [as-built LLD](../../../docs/design/TAA-1593-storage-mirror-LLD-as-built.md).

**Import.** The answer is `{"imported":["<mirror>"], "skipped":[{"directory","name","reason"}], "catalogReportedAt"}`; `reason` is
`AlreadyManaged`, `Deleting` (try again), `NotInCatalog`, `NoRepositoryURL` or `Invalid`. An empty body or list gets 400. Mirror names are
derived from the directory (`My_Mirror` becomes `my-mirror`); when several directories lead to one name, the answer is 409 with
`"conflicts":[{"crName","directories"}]` and nothing is imported. Only one directory of a conflict can be managed: import it by name. CLI:
`horizon mirror import DIRECTORY...` or `--all`.

**Cancel.** The pod of a stopped run gets 120 s (`workflows.terminationGracePeriodSeconds`) to stop the fetch or gc, set `status: error` in
`metadata.yaml` and report. A new sync can be requested at once.

`git gc` after a sync is off by default (`mirror.retention.gc: None`), because an aggressive gc is slow on large mirrors.

Private git upstreams take `"git":{"credentialsSecretName":"storage-mirror-git-<name>"}`: a Secret in the `workflows`
namespace with `username` and `password` keys. Names without the `storage-mirror-git-` prefix are rejected (API, CRD
and agent), so a mirror cannot send other Secrets of that namespace to its upstream host.

## Data safety

| Action | Effect |
|---|---|
| Disable the module | Controller and templates go. CRDs, mirrors, API Secrets, Filestore instance, PVs, claims and data stay. |
| Delete a mirror (default) | The CR goes; the directory and its catalog entry stay (shown as unmanaged, can be imported). The directory is listed in `status.unregisteredDirectories` of the `StorageMirrorConfig`, so `mirror.adoptExisting` does not bring the mirror back; an import or a new mirror with the directory takes it off the list. This also holds for `kubectl delete` and removal from Git. The list survives a disable of the module: the ConfigMap `storage-mirror-catalog` has a copy. |
| Delete with `purge=true&confirm=<name>` | `storage-mirror-delete` removes the directory and the catalog entry, then the CR goes. |
| Destroy the volume | Needs `mirror.volume.allowDestroy: true` in Git **and** `DELETE /api/v1/volume?confirm=<instance>`. Deletes the data of all mirrors, also when the instance was adopted (`mirror.volume.existingInstance`). See below. |
| Recreate the volume | `POST /api/v1/volume/recreate?confirm=<instance>` or `horizon mirror volume recreate --confirm <instance>`: a new, empty volume. Only after a destroy has finished, when no old run is active and no mirror exists. |

**Volume destroy.** Refused with 409 and a `reason`, before anything is changed: `RunsActive` while a run is active or requested (`runs` names
them; `force=true` stops them), `InstanceInUse` while PVs that do not belong to the module use the instance (by its name or IP address), `OtherInstance`
when the `FilestoreInstance` object stands for another instance. `force` overrides only `RunsActive`. Mirrors without a run need no `force`.

The controller then stops the runs, deletes the claims, deletes the PVs, releases the mirrors and the catalog, sets the deletion policy of the
`FilestoreInstance` to `delete` and deletes it. The call answers 202 with the `step` it waits for, and the controller goes on by itself, also after a
restart. `GET /api/v1/volume` shows the phase `Destroying`, the condition `VolumeDestroying` with the step as reason, and `VolumeDestroyFailed`
while the last attempt has failed (the cause is in the events of the `StorageMirrorConfig`). A failed step is tried again every 30 s; another
`DELETE` tries at once. Through Horizon API a failed step is a 502; read the step from the conditions.

- `DeletingClaims` can take hours: a claim stays while a pod uses it, also a build pod with the read-only claim. The controller does not stop
  such pods. Find them with `kubectl describe pvc -n workflows storage-mirror-ro` ("Used By").
- Until the volume is recreated, create, sync, import and purge get 409 and schedules rest. Delete without purge works.
- The checks run again right before the instance is deleted. A paused destroy deletes nothing more, and the deletion policy goes back to `abandon`. The reason
  of `VolumeDestroyFailed` tells what to do:

  | Reason | What to do |
  |---|---|
  | `DestroyNotAllowed` | `allowDestroy` was set back to `false`. Set it to `true` to finish. |
  | `InstanceInUse` | Remove the PVs named in the event. The destroy goes on by itself within 30 s. |
  | `OtherInstance` | Correct `mirror.volume` in Git. The destroy was confirmed for the old name, so it then pauses with `DestroyNotConfirmed`: send the `DELETE` with the name of the corrected instance. |
  | `DestroyNotConfirmed` | The destroy was not confirmed for the instance configured now: `mirror.volume` was changed, or the annotation was set by hand. Send the `DELETE` with the name of the instance, or undo the change in Git. |

- PVs that use the share by host name, and pods that mount it without a PV, are not found. As long as the IP address of the instance is unknown, only
  its name is checked. Make sure that nobody else uses the share.
- **Way back from a paused destroy:** set `allowDestroy` to `false`, then disable and enable the module. It provisions the missing PVs and claims again and
  keeps the data. This works until the step `DeletingInstance` has deleted the `FilestoreInstance`; after that the volume is new and empty. Mirrors that
  the destroy has already removed come back with an import (`POST /api/v1/import`). A claim that a pod still uses is replaced some minutes after the
  pod has ended.
- After switching the Jenkins consumer off, keep `mirror.consumers.jenkins.claimName` until the volume is destroyed: the chart grants the delete of the
  old claim by that name.

**Capacity.** `GET /api/v1/volume` returns `requestedCapacityGb` (the value in Git; `capacityGb` is the same) and `actualCapacityGb`, the
last size Config Connector has confirmed. It keeps the old value while a resize runs or fails, and is `null` until the instance was ready
once and after a destroy. A smaller value in Git is refused (`ResizeAccepted=False/ResizeRejected`).

## git-lfs

Off by default (`mirror.defaults.lfs: Disabled`). Per mirror: `Enabled` fetches LFS objects for the mirrored branch
tips; `Auto` does so only when a `.gitattributes` at a branch tip uses `filter=lfs`. `repo init --reference` and
`git clone --reference` share git objects, not LFS objects; a consumer that wants the mirrored LFS objects sets
`git config lfs.url file:///mnt/mirror-filestore-pvc/horizon-mirrors/<dir>` (git kind) or the project path inside the
repo mirror.

## Debugging

Namespaces carry the environment prefix (`<prefix>horizon`, `<prefix>workflows`); it is empty in the main environment.
Conditions of the volume hold a fixed message per reason. The cause (for example Config Connector's reason and message when the
volume stays in `Provisioning`) is in the Events of the `StorageMirrorConfig` and in the controller log; the
`FilestoreInstance` itself has the full error. After the Filestore instance is `Ready=True` in GCP but the condition
still says it is waiting for an IP, check `status.observedState.networks` and `status.networks` for `ipAddresses` on
`filestoreinstance/storage-mirror`. The controller sets `cnrm.cloud.google.com/state-into-spec: merge` on that object
(cluster default is `Absent` in `config-connector-init`) so Config Connector can publish the NFS IP.

```bash
kubectl get storagemirrorconfig default -n horizon -o yaml
kubectl describe storagemirrorconfig default -n horizon   # with its Events
kubectl get storagemirrors -n horizon
kubectl get workflows -n workflows -l horizon-sdv.io/module=storage-mirror
kubectl describe filestoreinstance storage-mirror -n horizon
```
